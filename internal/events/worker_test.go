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

func TestSlowEndpointDoesNotStallOthers(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	release, done := make(chan struct{}), make(chan string, 8)
	queue := []delivery{{EventID: "slow"}, {EventID: "a"}, {EventID: "b"}, {EventID: "c"}}
	claim := func(_ context.Context, limit int) ([]delivery, error) {
		n := min(limit, len(queue), 2)
		jobs := queue[:n]
		queue = queue[n:]
		return jobs, nil
	}
	result := make(chan error, 1)
	go func() {
		result <- pump(ctx, 2, claim, func(ctx context.Context, d delivery) error {
			if d.EventID == "slow" {
				select {
				case <-release:
				case <-ctx.Done():
				}
			}
			done <- d.EventID
			return nil
		})
	}()
	for _, want := range []string{"a", "b", "c"} {
		select {
		case got := <-done:
			if got != want {
				t.Fatalf("delivered %q, want %q", got, want)
			}
		case <-ctx.Done():
			t.Fatalf("%q waited for the slow endpoint", want)
		}
	}
	close(release)
	if got := <-done; got != "slow" {
		t.Fatal(got)
	}
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestPumpStopsOnStorageFailure(t *testing.T) {
	broken := errors.New("database")
	claim := func(context.Context, int) ([]delivery, error) { return []delivery{{EventID: "a"}}, nil }
	if err := pump(t.Context(), 2, claim, func(context.Context, delivery) error { return broken }); !errors.Is(err, broken) {
		t.Fatal(err)
	}
}
