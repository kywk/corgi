// Package cardmonitor finds direct Agents whose published Agent Card no longer
// matches the version approved for consumers. It only reports: dispatch keeps
// using the approved card until a new version passes review.
package cardmonitor

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/whippet/corgi/internal/catalog"
	connector "github.com/whippet/corgi/internal/connector/a2a"
	"github.com/whippet/corgi/internal/platform/httpkit"
	"github.com/whippet/corgi/internal/registry"
	"golang.org/x/sync/errgroup"
)

// Failure codes shown to administrators. The underlying error may name internal
// hosts, so it is only logged.
const (
	failUnreachable  = "unreachable"
	failUnauthorized = "unauthorized"
	failHTTPStatus   = "http_status"
	failInvalidCard  = "invalid_card"
	failCredential   = "credential_unavailable"
	failBlocked      = "blocked_by_allowlist"
)

const (
	batch        = 8
	fetchTimeout = 10 * time.Second
	// lease outlasts one batch, so a slow card is never checked twice at once.
	lease = 2 * time.Minute
	// poll bounds how late a newly approved version gets its first check.
	poll = time.Minute
)

type Store interface {
	ClaimCards(context.Context, int, time.Duration) ([]catalog.DueCard, error)
	FinishCard(context.Context, catalog.DueCard, catalog.CardResult, time.Duration) error
}

// Opener decrypts a stored upstream credential.
type Opener interface {
	Open(sealed string, aad []byte) ([]byte, error)
}

type Monitor struct {
	Store     Store
	Keys      Opener
	Allowlist httpkit.UpstreamAllowlist
	Interval  time.Duration
	// Client defaults to one that enforces Allowlist when it connects.
	Client *http.Client
}

// Run checks due cards until ctx ends. Errors are logged and retried, because
// a failing check must not stop the gateway.
func (m Monitor) Run(ctx context.Context) error {
	if m.Client == nil {
		m.Client = registry.NewHTTPClient(m.Allowlist, fetchTimeout)
	}
	tick := time.NewTicker(min(m.Interval, poll))
	defer tick.Stop()
	for {
		if err := m.drain(ctx); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "agent card check failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

func (m Monitor) drain(ctx context.Context) error {
	for {
		cards, err := m.Store.ClaimCards(ctx, batch, lease)
		if err != nil {
			return err
		}
		var group errgroup.Group
		for _, d := range cards {
			group.Go(func() error {
				result := m.check(ctx, d)
				if ctx.Err() != nil {
					return ctx.Err() // Shutting down says nothing about the Agent.
				}
				return m.Store.FinishCard(ctx, d, result, m.Interval)
			})
		}
		if err = group.Wait(); err != nil || len(cards) < batch {
			return err
		}
	}
}

func (m Monitor) check(ctx context.Context, d catalog.DueCard) catalog.CardResult {
	client, err := m.client(d)
	if err != nil {
		return failed(ctx, d, failCredential, err)
	}
	approved := &registry.Revision{CardURL: d.CardURL, Card: json.RawMessage(d.ApprovedCard)}
	found, err := registry.Remote{CardURL: d.CardURL, Allowlist: m.Allowlist, Timeout: fetchTimeout}.Discover(ctx, client, approved)
	// A card that was read is compared even if the Gateway could no longer use it.
	if found.Candidate.Digest == "" {
		return failed(ctx, d, failure(err), err)
	}
	return catalog.CardResult{Digest: found.Candidate.Digest, Changes: found.Changes}
}

func failed(ctx context.Context, d catalog.DueCard, code string, err error) catalog.CardResult {
	slog.WarnContext(ctx, "agent card could not be checked", "workspace", d.WorkspaceID, "project", d.ProjectID, "agent", d.AgentID, "reason", code, "error", err)
	return catalog.CardResult{Failure: code}
}

func failure(err error) string {
	var code registry.StatusError
	switch {
	case errors.As(err, &code) && (code == http.StatusUnauthorized || code == http.StatusForbidden):
		return failUnauthorized
	case errors.As(err, &code):
		return failHTTPStatus
	case errors.Is(err, registry.ErrInvalidCard), errors.Is(err, registry.ErrCardTooLarge):
		return failInvalidCard
	case errors.Is(err, registry.ErrEndpoint):
		return failBlocked
	case errors.Is(err, connector.ErrTokenExchange):
		return failCredential
	}
	return failUnreachable
}

// client adds the Agent's credential only when the card lives on the approved
// endpoint's origin, where the credential is already sent on every dispatch.
func (m Monitor) client(d catalog.DueCard) (*http.Client, error) {
	if d.CredentialRef == "" || d.Endpoint != d.ApprovedEndpoint || !sameOrigin(d.CardURL, d.Endpoint) {
		return m.Client, nil
	}
	var auth connector.AuthConfig
	if len(d.AuthConfig) > 0 {
		if err := json.Unmarshal(d.AuthConfig, &auth); err != nil {
			return nil, err
		}
	}
	secret, err := m.Keys.Open(d.CredentialRef, catalog.CredentialAAD(d.Scope, d.AgentID, d.Endpoint))
	if err != nil {
		return nil, err
	}
	auth.Type, auth.Secret = d.AuthType, string(secret)
	return auth.WrapClient(d.AgentID, m.Client, m.Allowlist, nil)
}

func sameOrigin(a, b string) bool {
	x, errX := url.Parse(a)
	y, errY := url.Parse(b)
	return errX == nil && errY == nil && x.Host != "" && x.Scheme == y.Scheme && strings.EqualFold(x.Host, y.Host)
}
