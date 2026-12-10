package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// ProviderSessionConfig configures the outbound Provider identity of an
// external Manager. StateDir is the daemon's private, exclusive state directory.
type ProviderSessionConfig struct {
	GatewayURL       string
	ProviderID       string
	Credential       string
	StateDir         string
	Models           []string
	MaxWorkers       int
	BusyWorkers      func() int
	OccupancyChanged <-chan struct{}
	HTTPClient       *http.Client
}

// ProviderSession advertises an external Manager's catalog and seat occupancy.
// The Manager's hosts perform their own inference during tasks.
type ProviderSession struct {
	endpoint sessionEndpoint
	id       string
	catalog  providerCatalogState
	capacity int
	busy     func() int
	changed  <-chan struct{}
}

type providerCatalogState struct {
	Revision int64    `json:"revision"`
	Models   []string `json:"models"`
}

type providerBeat struct {
	Revision    int64 `json:"revision"`
	MaxWorkers  int   `json:"max_workers"`
	BusyWorkers int   `json:"busy_workers"`
	FreeSlots   int   `json:"free_slots"`
}

type providerOffer struct {
	CallID   string    `json:"call_id"`
	Deadline time.Time `json:"deadline"`
}

// NewProviderSession saves the catalog before it can be advertised to Gateway.
func NewProviderSession(cfg ProviderSessionConfig) (*ProviderSession, error) {
	root, err := url.Parse(strings.TrimRight(cfg.GatewayURL, "/"))
	if err != nil || root.Hostname() == "" || (root.Scheme != "http" && root.Scheme != "https") ||
		root.User != nil || root.ForceQuery || root.RawQuery != "" || root.Fragment != "" ||
		!identifier.MatchString(cfg.ProviderID) || cfg.Credential == "" ||
		strings.ContainsAny(cfg.Credential, " \t\r\n\x00") || cfg.StateDir == "" ||
		len(cfg.Models) == 0 || len(cfg.Models) > 4096 || cfg.MaxWorkers <= 0 || cfg.BusyWorkers == nil {
		return nil, errors.New("invalid Provider session configuration")
	}
	models := slices.Clone(cfg.Models)
	for _, model := range models {
		if !identifier.MatchString(model) {
			return nil, errors.New("invalid Provider catalog model")
		}
	}
	slices.Sort(models)
	models = slices.Compact(models)
	identity := sha256.Sum256([]byte(root.String() + "\x00" + cfg.ProviderID))
	path := filepath.Join(cfg.StateDir, fmt.Sprintf("provider-catalog-%x.json", identity))
	catalog, err := saveProviderCatalog(path, models)
	if err != nil {
		return nil, err
	}
	return &ProviderSession{
		endpoint: sessionEndpoint{root: root.String(), path: "/v1/model-providers/" + url.PathEscape(cfg.ProviderID),
			token: cfg.Credential, client: noRedirectClient(cfg.HTTPClient)},
		id: cfg.ProviderID, catalog: catalog, capacity: cfg.MaxWorkers, busy: cfg.BusyWorkers,
		changed: cfg.OccupancyChanged,
	}, nil
}

func saveProviderCatalog(path string, models []string) (providerCatalogState, error) {
	var state providerCatalogState
	file, err := os.Open(path)
	if err == nil {
		decoder := json.NewDecoder(io.LimitReader(file, 1<<20))
		decoder.DisallowUnknownFields()
		valid := decoder.Decode(&state) == nil && decoder.Decode(new(any)) == io.EOF &&
			state.Revision > 0 && len(state.Models) > 0
		file.Close()
		if !valid {
			return state, errors.New("invalid saved Provider catalog")
		}
		if slices.Equal(state.Models, models) {
			return state, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return state, err
	}
	if state.Revision == math.MaxInt64 {
		return state, errors.New("Provider catalog revision exhausted")
	}
	state.Revision++
	state.Models = models
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return state, err
	}
	defer dir.Close()
	temp, err := os.CreateTemp(dir.Name(), ".provider-catalog-*")
	if err != nil {
		return state, err
	}
	defer os.Remove(temp.Name())
	err = json.NewEncoder(temp).Encode(state)
	if err == nil {
		err = temp.Sync()
	}
	if closeErr := temp.Close(); err != nil || closeErr != nil {
		return state, errors.Join(err, closeErr)
	}
	if err := os.Rename(temp.Name(), path); err != nil {
		return state, err
	}
	return state, dir.Sync()
}

func (s *ProviderSession) heartbeat() providerBeat {
	busy := s.busy()
	return providerBeat{s.catalog.Revision, s.capacity, busy, s.capacity - busy}
}

// Run keeps the Provider available until ctx ends or Gateway rejects this
// identity or catalog. Canceling ctx also closes the session at Gateway.
func (s *ProviderSession) Run(ctx context.Context) error {
	return s.run(ctx, sessionTuning{})
}

func (s *ProviderSession) run(ctx context.Context, tuning sessionTuning) error {
	link := newOutboundLink(s.endpoint, tuning, func(fallbacks int) any {
		return struct {
			sessionOpenFields
			providerCatalogState
			ManagerID   string `json:"manager_id"`
			MaxWorkers  int    `json:"max_workers"`
			BusyWorkers int    `json:"busy_workers"`
		}{sessionOpenFields{1, "worker-mcp", "1", fallbacks}, s.catalog, s.id, s.capacity, s.busy()}
	})
	link.providerBeat = s.heartbeat
	link.start(ctx)
	defer link.stop()

	var calls []providerCall
	changed := s.changed
	retry := time.NewTicker(time.Second)
	defer retry.Stop()
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return nil
		case _, open := <-changed:
			if !open {
				changed = nil
			} else {
				link.signal()
			}
			continue
		case <-retry.C:
		case ev := <-link.events:
			if ev.err != nil {
				return ev.err
			}
			if ev.beatRejected {
				return &APIError{Status: http.StatusBadRequest, Code: "invalid_request"}
			}
			for _, offer := range ev.state.Offers {
				sessionID := ev.state.Session.SessionID
				if !identifier.MatchString(offer.CallID) || slices.ContainsFunc(calls, func(c providerCall) bool {
					return c.CallID == offer.CallID && c.sessionID == sessionID
				}) {
					continue
				}
				calls = append(calls, providerCall{providerOffer: offer, sessionID: sessionID})
			}
		}
		var pending bool
		next := calls[:0]
		for _, call := range calls {
			if !link.currentSession(call.sessionID) || !time.Now().Before(call.Deadline) {
				continue
			}
			done, err := s.refuseCall(ctx, link, &call)
			if err != nil {
				return err
			}
			if !done {
				pending = pending || call.accepted
				next = append(next, call)
			}
		}
		calls = next
		link.accepted.Store(pending)
	}
	return nil
}

type providerCall struct {
	providerOffer
	sessionID string
	accepted  bool
}

func (s *ProviderSession) refuseCall(ctx context.Context, link *sessionLink, call *providerCall) (bool, error) {
	endpoint := s.endpoint.root + s.endpoint.path + "/calls/" + url.PathEscape(call.CallID)
	post := func(action string, body any) (int, error) {
		ctx, cancel := context.WithTimeout(ctx, min(time.Until(call.Deadline), sessionPostTimeout))
		defer cancel()
		status, _, err := postGateway(ctx, &s.endpoint.client, endpoint+action, s.endpoint.token, "", body, nil)
		return status, err
	}
	finish := func(status int, err error) (bool, error) {
		if status == http.StatusUnauthorized {
			link.markClosed()
			return false, err
		}
		// Other permanent faults include an offer that expired or was already finalized.
		return status >= 400 && status < 500 && status != http.StatusTooManyRequests, nil
	}
	if !call.accepted {
		status, err := post("/accept", map[string]string{"session_id": call.sessionID})
		if err != nil || status != http.StatusOK {
			return finish(status, err)
		}
		call.accepted = true
		link.accepted.Store(true)
	}
	status, err := post("/result", map[string]any{
		"session_id": call.sessionID, "error": map[string]string{"code": "not_sent"},
	})
	if err != nil || status != http.StatusOK {
		return finish(status, err)
	}
	return true, nil
}
