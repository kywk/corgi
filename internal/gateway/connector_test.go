package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	wire "github.com/whippet/corgi/internal/connector/session"
)

func TestPostgresConnectorAT19(t *testing.T) {
	f := newPostgresFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	token := strings.Repeat("t", 40)
	t.Setenv("TEST_CONNECTOR_TOKEN", token)
	targets := wire.Targets{
		"card": {Kind: "card", URL: "https://restricted.invalid/card"},
		"http": {Kind: "rest", URL: "https://restricted.invalid/api/", TokenEnv: "TEST_AGENT_TOKEN"},
		"rpc":  {Kind: "rpc", URL: "https://restricted.invalid/rpc"},
	}
	t.Setenv("TEST_AGENT_TOKEN", "local")
	start := func() (*Connectors, http.Handler) {
		g := openEnterprise(t, f.config, AdminConfig{})
		c, err := NewConnectors(map[string]ConnectorConfig{"east": {Token: token, Targets: targets}})
		if err != nil {
			t.Fatal(err)
		}
		h, err := c.Start(ctx, g)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(c.Stop)
		return c, h
	}
	a, _ := start()
	b, h := start()
	client, err := a.Client("east", "card")
	if err != nil {
		t.Fatal(err)
	}
	get := func() error {
		r, _ := http.NewRequestWithContext(ctx, "GET", targets["card"].URL, nil)
		resp, err := client.Do(r)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil || string(body) != "card" {
			return errors.New("missing response")
		}
		return nil
	}
	if get() == nil {
		t.Fatal("offline route")
	}
	post := func(action, gen, secret string, input any, want int) *httptest.ResponseRecorder {
		t.Helper()
		raw, _ := json.Marshal(input)
		r := httptest.NewRequestWithContext(ctx, "POST", wire.Path+"east/"+action, bytes.NewReader(raw))
		r.Header.Set("Authorization", "Bearer "+secret)
		r.Header.Set("Corgi-Targets", targets.Fingerprint())
		r.Header.Set("Corgi-Generation", gen)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s got %d want %d", action, w.Code, want)
		}
		return w
	}
	post("open", "", "wrong", nil, 403)
	old := post("open", "", token, nil, 204).Header().Get("Corgi-Generation")
	pending := make(chan error, 1)
	go func() { pending <- get() }()
	var call wire.Call
	for call.ID == "" {
		if ctx.Err() != nil {
			t.Fatal(ctx.Err())
		}
		time.Sleep(10 * time.Millisecond)
		r := httptest.NewRequestWithContext(ctx, "POST", wire.Path+"east/poll", nil)
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Corgi-Generation", old)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code == 204 {
			continue
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &call) != nil {
			t.Fatal("claim", w.Code)
		}
	}
	post("poll", old, token, nil, 204)
	current := post("open", "", token, nil, 204).Header().Get("Corgi-Generation")
	post("poll", old, token, nil, 409)
	post("open", old, token, nil, 409)
	post("result", old, token, wire.Result{ID: call.ID, Status: 200}, 409)
	post("result", current, token, wire.Result{ID: call.ID, Status: 200}, 409)
	post("poll", current, token, nil, 204)
	if <-pending == nil {
		t.Fatal("accepted superseded result")
	}
	if _, err := a.active.Load().db.ExecContext(ctx, "UPDATE gateway_connector_routes SET lease_until=clock_timestamp() WHERE route_id='east'"); err != nil {
		t.Fatal(err)
	}
	post("poll", current, token, nil, 409)
	if a.Ready(ctx, "east") || get() == nil {
		t.Fatal("expired lease")
	}
	// Only the Connector can reach the upstream. No listener or real network.
	done := make(chan error, 1)
	go func() {
		done <- wire.Run(ctx, wire.Config{Route: "east", Gateway: "https://gateway.invalid", TokenEnv: "TEST_CONNECTOR_TOKEN", Targets: targets}, a2aRoundTrip(func(r *http.Request) (*http.Response, error) {
			w := httptest.NewRecorder()
			switch r.URL.Host {
			case "gateway.invalid":
				h.ServeHTTP(w, r)
			case "restricted.invalid":
				if r.Method == http.MethodHead {
					if r.URL.String() != targets["http"].URL || r.Header.Get("Authorization") != "Bearer local" ||
						r.Header.Get("Cache-Control") != "no-store" || r.Body != nil {
						t.Error("unexpected health request")
					}
					return healthResponse(r, "busy", "120"), nil
				}
				io.WriteString(w, "card")
			default:
				return nil, errors.New("unexpected origin")
			}
			return w.Result(), nil
		}))
	}()
	for !a.Ready(ctx, "east") {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case err := <-done:
			t.Fatal(err)
		case <-time.After(10 * time.Millisecond):
		}
	}
	if err := get(); err != nil {
		t.Fatal(err)
	}
	remote, err := a.ClientFor("east", targets["card"].URL, []string{targets["http"].URL})
	if err != nil {
		t.Fatal(err)
	}
	probe := remoteHealthProbe{client: remote, settings: remoteSettings{Timeout: 3}, endpoint: targets["rpc"].URL}
	if state, ttl := probe.sample(ctx); state != "" || ttl != 0 {
		t.Fatal("reached endpoint outside client scope")
	}
	probe.endpoint = targets["http"].URL
	if state, ttl := probe.sample(ctx); state != "busy" || ttl != 30*time.Second {
		t.Fatal(state, ttl)
	}
	if err := b.Revoke(ctx, "east"); err != nil {
		t.Fatal(err)
	}
	if state, ttl := probe.sample(ctx); state != "" || ttl != 0 {
		t.Fatal("health after revocation")
	}
	if get() == nil {
		t.Fatal("revoked route")
	}
	if !errors.Is(<-done, wire.ErrDenied) {
		t.Fatal("connector did not stop")
	}
	post("open", "", token, nil, 409)
}
