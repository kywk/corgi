package events

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/platform/httpkit"
)

func TestRejectEndpoint(t *testing.T) {
	for _, endpoint := range []string{"http://example.org", "https:///path", "https://user@example.org", "https://example.org:0"} {
		if !errors.Is(ValidateEndpoint(t.Context(), endpoint), ErrEndpoint) {
			t.Errorf("accepted %s", endpoint)
		}
	}
	for _, host := range []string{"127.0.0.1", "[::1]", "[::ffff:10.0.0.1]", "169.254.169.254", "192.168.0.1", "100.64.0.1", "198.18.0.1"} {
		if err := ValidateEndpoint(t.Context(), "https://"+host); !errors.Is(err, httpkit.ErrBlocked) {
			t.Errorf("%s: %v", host, err)
		}
	}
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestOutboxDispatch(t *testing.T) {
	d := delivery{Endpoint: "https://example.org", EventID: "evt", SecretRef: "new", PreviousRef: "old", Payload: []byte(`{"id":"evt"}`), Queued: time.Now()}
	resolve := func(_ context.Context, _, _, ref string) ([]byte, error) { return []byte(ref), nil }
	client := webhookClient(0)
	for _, tc := range []struct {
		attempt, status int
		want            result
	}{
		{1, 503, result{"HTTP 503", 503, 30 * time.Second}},
		{2, 302, result{"HTTP 302", 302, time.Minute}},
		{8, 429, result{"HTTP 429", 429, time.Hour}},
		{9, 204, result{status: 204}},
	} {
		d.Attempts = tc.attempt
		client.Transport = transport(func(r *http.Request) (*http.Response, error) {
			body, err := io.ReadAll(r.Body)
			if err != nil || string(body) != string(d.Payload) || r.Method != "POST" || r.Header.Get("X-Gateway-Event-ID") != d.EventID || len(slices.Compact(r.Header.Values("X-Gateway-Signature"))) != 2 {
				t.Error("invalid webhook")
			}
			return &http.Response{StatusCode: tc.status, Body: http.NoBody, Header: http.Header{"Location": {"https://example.org/redirect"}}}, nil
		})
		if got := dispatch(t.Context(), client, resolve, d); got != tc.want {
			t.Errorf("attempt %d: %+v", tc.attempt, got)
		}
	}
	d.Queued = time.Now().Add(-24 * time.Hour)
	if got := dispatch(t.Context(), client, resolve, d); got != (result{failure: "dead"}) {
		t.Errorf("expired: %+v", got)
	}
}
