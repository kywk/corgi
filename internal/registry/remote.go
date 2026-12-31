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
	"github.com/whippet/corgi/internal/platform/httpkit"
)

const MaxCardBytes = 1 << 20

var (
	ErrEndpoint     = errors.New("registry: invalid or unapproved upstream endpoint")
	ErrCardTooLarge = errors.New("registry: agent card exceeds size limit")
	ErrInvalidCard  = errors.New("registry: invalid agent card")
	ErrUnsupported  = errors.New("registry: no supported A2A interface")
)

// StatusError is a card request answered with anything but 200.
type StatusError int

func (e StatusError) Error() string { return fmt.Sprintf("registry: card HTTP status %d", int(e)) }

// Remote is trusted direct-connection configuration from the registry.
// CardURL and Allowlist are server-configured, never supplied by consumers.
type Remote struct {
	CardURL   string
	Allowlist httpkit.UpstreamAllowlist
	Timeout   time.Duration
	Headers   http.Header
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
	Extensions        []string
}

type Discovery struct {
	Candidate Revision
	// Changes lists changed top-level card fields, plus card_url for a source
	// change. A first discovery reports every field and requires review.
	Changes []string
}

// NewHTTPClient returns an SSRF-protected HTTP client using allowlist.DialContext.
func NewHTTPClient(allowlist httpkit.UpstreamAllowlist, timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DialContext:         allowlist.DialContext,
			TLSHandshakeTimeout: 10 * time.Second,
			IdleConnTimeout:     time.Minute,
		},
	}
}

// Discover uses the caller's trusted transport (or an SSRF-protected client built
// from Allowlist). It never follows redirects or contacts advertised interfaces.
// A readable card that fails validation returns its digest and changes together
// with the error, so a replaced card is never mistaken for an unreachable one.
func (r Remote) Discover(ctx context.Context, client *http.Client, approved *Revision) (Discovery, error) {
	if r.Timeout <= 0 {
		return Discovery{}, errors.New("registry: positive timeout required")
	}
	if !ValidEndpointURL(r.CardURL, r.Allowlist) {
		return Discovery{}, ErrEndpoint
	}
	ctx, cancel := context.WithTimeout(ctx, r.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.CardURL, nil)
	if err != nil {
		return Discovery{}, ErrEndpoint
	}
	req.Header.Set("Accept", "application/json")
	for k, vals := range r.Headers {
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}
	probe := r.probeClient(client)
	resp, err := probe.Do(req)
	if err != nil {
		return Discovery{}, fmt.Errorf("registry: fetch card: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Discovery{}, StatusError(resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxCardBytes+1))
	if err != nil {
		return Discovery{}, fmt.Errorf("registry: read card: %w", err)
	}
	// A canceled read may still end with a clean EOF. The card is then cut off,
	// not invalid.
	if err := ctx.Err(); err != nil {
		return Discovery{}, fmt.Errorf("registry: read card: %w", err)
	}
	if len(body) > MaxCardBytes {
		return Discovery{}, ErrCardTooLarge
	}
	return r.evaluate(body, approved)
}

func (r Remote) probeClient(client *http.Client) http.Client {
	var probe http.Client
	if client != nil {
		probe = *client
	} else {
		probe.Timeout = r.Timeout
	}
	if probe.Transport == nil {
		probe.Transport = &http.Transport{
			DialContext:         r.Allowlist.DialContext,
			TLSHandshakeTimeout: 10 * time.Second,
			IdleConnTimeout:     time.Minute,
		}
	}
	probe.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return probe
}

// ValidEndpointURL permits https:// by default and http:// only when allowlist permits the host/IP.
func ValidEndpointURL(raw string, allowlist httpkit.UpstreamAllowlist) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || strings.Contains(raw, "#") || u.String() != raw {
		return false
	}
	switch u.Scheme {
	case "https":
		return true
	case "http":
		return allowlist.AllowsHost(raw)
	default:
		return false
	}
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
	changes, err := r.diff(fields, approved)
	if err != nil {
		return Discovery{}, err
	}
	rev := Revision{CardURL: r.CardURL, Card: raw, Digest: fmt.Sprintf("%x", sha256.Sum256(raw))}
	valid, err := r.validate(rev)
	if err != nil {
		return Discovery{Candidate: rev, Changes: changes}, err
	}
	return Discovery{Candidate: valid, Changes: changes}, nil
}

// validate fills in the declarations of a card that the Gateway can call.
// usable reports whether the Gateway can call the interface.
func usable(i *a2a.AgentInterface) bool {
	return i.ProtocolVersion == a2a.Version &&
		(i.ProtocolBinding == a2a.TransportProtocolHTTPJSON || i.ProtocolBinding == a2a.TransportProtocolJSONRPC)
}

func (r Remote) validate(rev Revision) (Revision, error) {
	var card a2a.AgentCard
	if json.Unmarshal(rev.Card, &card) != nil || strings.TrimSpace(card.Name) == "" || strings.TrimSpace(card.Version) == "" || len(card.SupportedInterfaces) == 0 {
		return Revision{}, ErrInvalidCard
	}
	rev.Name, rev.Version = card.Name, card.Version
	rev.Streaming, rev.PushNotifications = card.Capabilities.Streaming, card.Capabilities.PushNotifications
	for _, ext := range card.Capabilities.Extensions {
		if ext.URI != "" {
			rev.Extensions = append(rev.Extensions, ext.URI)
		}
	}
	for _, i := range card.SupportedInterfaces {
		if i == nil || i.ProtocolVersion == "" || i.ProtocolBinding == "" {
			return Revision{}, ErrInvalidCard
		}
		if !ValidEndpointURL(i.URL, r.Allowlist) {
			return Revision{}, ErrEndpoint
		}
		if usable(i) {
			rev.Interfaces = append(rev.Interfaces, Interface{URL: i.URL, Binding: string(i.ProtocolBinding), ProtocolVersion: string(i.ProtocolVersion), Tenant: i.Tenant})
		}
	}
	if len(rev.Interfaces) == 0 {
		return Revision{}, ErrUnsupported
	}
	return rev, nil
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
