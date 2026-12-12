// Package registry discovers remote agents without changing published revisions.
package registry

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
)

const MaxCardBytes = 1 << 20

var (
	ErrEndpoint     = errors.New("registry: invalid or unapproved HTTPS endpoint")
	ErrCardTooLarge = errors.New("registry: agent card exceeds size limit")
	ErrInvalidCard  = errors.New("registry: invalid agent card")
	ErrUnsupported  = errors.New("registry: no supported A2A interface")
)

// Remote is trusted direct-connection configuration from the registry.
// CardURL and AllowedEndpoints are exact URLs, never supplied by consumers.
type Remote struct {
	CardURL          string
	AllowedEndpoints []string
	Timeout          time.Duration
}

type Interface struct {
	URL             string
	Binding         string
	ProtocolVersion string
	Tenant          string
}

// Revision records declarations only. Interfaces contains compatible bindings
// in advertised order. Neither reachability nor business contracts are inferred.
type Revision struct {
	CardURL           string
	Card              json.RawMessage
	Digest            string
	Name              string
	Version           string
	Streaming         bool
	PushNotifications bool
	Interfaces        []Interface
}

type Discovery struct {
	Candidate Revision
	// Changes lists changed top-level card fields, plus card_url for a source
	// change. A first discovery reports every field and requires review.
	Changes []string
}

// Discover uses the caller's trusted transport (including upstream auth and
// TLS roots). It never follows redirects or contacts advertised interfaces.
func (r Remote) Discover(ctx context.Context, client *http.Client, approved *Revision) (Discovery, error) {
	if client == nil || r.Timeout <= 0 {
		return Discovery{}, errors.New("registry: trusted client and positive timeout required")
	}
	if !validHTTPS(r.CardURL) {
		return Discovery{}, ErrEndpoint
	}
	ctx, cancel := context.WithTimeout(ctx, r.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.CardURL, nil)
	if err != nil {
		return Discovery{}, ErrEndpoint
	}
	req.Header.Set("Accept", "application/json")
	probe := *client
	probe.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := probe.Do(req)
	if err != nil {
		return Discovery{}, fmt.Errorf("registry: fetch card: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Discovery{}, fmt.Errorf("registry: card HTTP status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxCardBytes+1))
	if err != nil {
		return Discovery{}, fmt.Errorf("registry: read card: %w", err)
	}
	if len(body) > MaxCardBytes {
		return Discovery{}, ErrCardTooLarge
	}
	return r.evaluate(body, approved)
}

func validHTTPS(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && !strings.Contains(raw, "#") && u.String() == raw
}

// Preserve unknown fields (including contract extensions) and exact numbers
// while ignoring object key order and whitespace.
func cardFields(body []byte) (map[string]any, error) {
	if !json.Valid(body) {
		return nil, ErrInvalidCard
	}
	var fields map[string]any
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if dec.Decode(&fields) != nil || fields == nil {
		return nil, ErrInvalidCard
	}
	return fields, nil
}

func (r Remote) evaluate(body []byte, approved *Revision) (Discovery, error) {
	fields, err := cardFields(body)
	if err != nil {
		return Discovery{}, err
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		return Discovery{}, ErrInvalidCard
	}
	var card a2a.AgentCard
	if json.Unmarshal(raw, &card) != nil || strings.TrimSpace(card.Name) == "" || strings.TrimSpace(card.Version) == "" || len(card.SupportedInterfaces) == 0 {
		return Discovery{}, ErrInvalidCard
	}
	rev := Revision{
		CardURL: r.CardURL, Card: raw,
		Digest: fmt.Sprintf("%x", sha256.Sum256(raw)),
		Name:   card.Name, Version: card.Version,
		Streaming:         card.Capabilities.Streaming,
		PushNotifications: card.Capabilities.PushNotifications,
	}
	for _, i := range card.SupportedInterfaces {
		if i == nil || i.ProtocolVersion == "" || i.ProtocolBinding == "" {
			return Discovery{}, ErrInvalidCard
		}
		if !validHTTPS(i.URL) || !slices.Contains(r.AllowedEndpoints, i.URL) {
			return Discovery{}, ErrEndpoint
		}
		if i.ProtocolVersion != a2a.Version {
			continue
		}
		switch i.ProtocolBinding {
		case a2a.TransportProtocolHTTPJSON, a2a.TransportProtocolJSONRPC:
			rev.Interfaces = append(rev.Interfaces, Interface{URL: i.URL, Binding: string(i.ProtocolBinding), ProtocolVersion: string(i.ProtocolVersion), Tenant: i.Tenant})
		}
	}
	if len(rev.Interfaces) == 0 {
		return Discovery{}, ErrUnsupported
	}
	changes, err := r.diff(fields, approved)
	if err != nil {
		return Discovery{}, err
	}
	return Discovery{Candidate: rev, Changes: changes}, nil
}

func (r Remote) diff(after map[string]any, approved *Revision) ([]string, error) {
	var before map[string]any
	if approved != nil {
		var err error
		before, err = cardFields(approved.Card)
		if err != nil {
			return nil, fmt.Errorf("registry: approved revision: %w", err)
		}
	}
	var changes []string
	if approved == nil || approved.CardURL != r.CardURL {
		changes = append(changes, "card_url")
	}
	for k, v := range after {
		if old, ok := before[k]; !ok || !reflect.DeepEqual(v, old) {
			changes = append(changes, k)
		}
	}
	for k := range before {
		if _, ok := after[k]; !ok {
			changes = append(changes, k)
		}
	}
	slices.Sort(changes)
	return changes, nil
}
