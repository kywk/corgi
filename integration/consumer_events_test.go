package integration

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"sync/atomic"
	"testing"
	"time"

	receiver "github.com/whippet/corgi/examples/event-receiver"
	"github.com/whippet/corgi/internal/gateway"
)

const ga10Project = "sample-project"
const ga10Subscription = "/v1/admin/event-subscriptions/ga10-receiver"

func governanceTestConfig(t *testing.T) gateway.Config {
	t.Helper()
	raw := os.Getenv("GATEWAY_TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("set GATEWAY_TEST_DATABASE_URL to an isolated PostgreSQL database")
	}
	dsn, err := url.Parse(raw)
	if err != nil || (dsn.Scheme != "postgres" && dsn.Scheme != "postgresql") {
		t.Fatal("invalid PostgreSQL test configuration")
	}
	db, err := sql.Open("postgres", raw)
	if err != nil {
		t.Fatal("open PostgreSQL fixture failed")
	}
	t.Cleanup(func() { db.Close() })
	var nonce [12]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		t.Fatal("generate schema name failed")
	}
	schema := "corgi_governance_" + hex.EncodeToString(nonce[:])
	if _, err := db.Exec("CREATE SCHEMA " + schema); err != nil {
		t.Fatal("create isolated governance schema failed")
	}
	t.Cleanup(func() {
		if _, err := db.Exec("DROP SCHEMA " + schema + " CASCADE"); err != nil {
			t.Error("remove isolated governance schema failed")
		}
	})
	params := dsn.Query()
	params.Set("search_path", schema)
	dsn.RawQuery = params.Encode()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal("generate fixture encryption key failed")
	}
	return gateway.Config{DatabaseURL: dsn.String(), EncryptionKey: key}
}

func governanceTestGateway(t *testing.T, cfg gateway.Config, adminDir, operator string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	admin := gateway.AdminConfig{Identity: func(*http.Request) (gateway.AdminIdentity, error) {
		return gateway.AdminIdentity{Actor: gateway.Actor{Kind: "human", ID: operator},
			Grants: []gateway.Grant{{Role: gateway.RolePlatformAdmin}}}, nil
	}}
	app, err := gateway.OpenWithAdmin(gateway.WithEventLoopbackHTTP(ctx), cfg, admin)
	if err != nil {
		t.Fatal("start Gateway failed")
	}
	t.Cleanup(func() { app.Close() })
	handler := app.Handler()
	if adminDir != "" {
		mux := http.NewServeMux()
		mux.Handle("/v1/", handler)
		mux.Handle("/", http.FileServer(http.Dir(adminDir)))
		handler = mux
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server.URL
}

func ga10API(t *testing.T, ctx context.Context, base, method, path string, body any, want int, result any) {
	t.Helper()
	var raw []byte
	if body != nil {
		var err error
		raw, err = json.Marshal(body)
		if err != nil {
			t.Fatal("encode GA10 request failed")
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, bytes.NewReader(raw))
	if err != nil {
		t.Fatal("create GA10 request failed")
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal("send GA10 request failed")
	}
	defer res.Body.Close()
	if res.StatusCode != want {
		t.Fatalf("%s %s returned %d, want %d", method, path, res.StatusCode, want)
	}
	if result != nil && json.NewDecoder(res.Body).Decode(result) != nil {
		t.Fatal("decode GA10 response failed")
	}
	if result == nil {
		_, _ = io.Copy(io.Discard, res.Body)
	}
}

type consumerEventKey struct {
	Key struct {
		ID        string
		LineageID string `json:"lineage_id"`
	}
	Token string
}

func issueConsumerEventKey(t *testing.T, ctx context.Context, base string) consumerEventKey {
	t.Helper()
	ga10API(t, ctx, base, http.MethodPost, "/v1/admin/projects",
		map[string]any{"id": ga10Project, "name": "事件驗收專案", "limits": map[string]any{"workspace_ids": []string{"reports"}}}, 201, nil)
	ga10API(t, ctx, base, http.MethodPut, "/v1/admin/projects/"+ga10Project+"/workspaces/reports",
		map[string]any{"name": "Reports", "enabled": true}, 200, nil)
	var issued consumerEventKey
	ga10API(t, ctx, base, http.MethodPost, "/v1/admin/projects/"+ga10Project+"/keys",
		map[string]any{"name": "fixture-key", "workspace_ids": []string{"reports"}}, 201, &issued)
	return issued
}

type ga10Delivery struct {
	ID       string
	EventID  string `json:"event_id"`
	Status   string
	Attempts int
}

func waitConsumerEventDelivery(t *testing.T, ctx context.Context, base, subscription string, attempts int) ga10Delivery {
	t.Helper()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		var result struct{ Deliveries []ga10Delivery }
		ga10API(t, ctx, base, http.MethodGet, subscription+"/deliveries", nil, 200, &result)
		if len(result.Deliveries) == 1 && result.Deliveries[0].Status == "delivered" && result.Deliveries[0].Attempts == attempts {
			return result.Deliveries[0]
		}
		select {
		case <-ctx.Done():
			t.Fatal("consumer event delivery did not reach the expected state")
		case <-ticker.C:
		}
	}
}

func TestGA10EventOutlet(t *testing.T) {
	cfg := governanceTestConfig(t)
	primary := governanceTestGateway(t, cfg, "", "ga10-operator")
	peer := governanceTestGateway(t, cfg, "", "ga10-operator")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	keyID := issueConsumerEventKey(t, ctx, primary).Key.ID

	type receiverHandler struct{ http.Handler }
	var verified atomic.Pointer[receiverHandler]
	var calls atomic.Int64
	state := t.TempDir()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler := verified.Load()
		if handler == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		calls.Add(1)
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()

	var subscription struct{ Secret string }
	ga10API(t, ctx, primary, http.MethodPut, ga10Subscription, map[string]any{
		"url": server.URL + "/events", "project_id": ga10Project, "event_types": []string{"key.revoked"}, "enabled": true,
	}, 200, &subscription)
	handler, err := receiver.Handler(state, [][]byte{[]byte(subscription.Secret)})
	if err != nil {
		t.Fatal("start signing example failed")
	}
	verified.Store(&receiverHandler{handler})
	ga10API(t, ctx, primary, http.MethodDelete, "/v1/admin/projects/"+ga10Project+"/keys/"+keyID, nil, 204, nil)

	first := waitConsumerEventDelivery(t, ctx, peer, ga10Subscription, 1)
	if first.EventID == "" || calls.Load() != 1 {
		t.Fatal("both Gateways did not agree on the single successful delivery")
	}
	ga10API(t, ctx, peer, http.MethodPost, "/v1/admin/event-deliveries/"+first.ID+"/redeliver", nil, 202, nil)
	second := waitConsumerEventDelivery(t, ctx, primary, ga10Subscription, 2)
	if second.EventID != first.EventID || calls.Load() != 2 {
		t.Fatal("manual redelivery did not preserve the original event")
	}
	if records, err := os.ReadDir(state); err != nil || len(records) != 1 {
		t.Fatal("the example receiver did not persist exactly one event marker")
	}
}

func TestGA10EventOutletBrowser(t *testing.T) {
	adminDir, python := os.Getenv("GATEWAY_TEST_EVENT_ADMIN_DIR"), os.Getenv("GATEWAY_TEST_BROWSER_PYTHON")
	if adminDir == "" || python == "" {
		t.Skip("set GATEWAY_TEST_EVENT_ADMIN_DIR and GATEWAY_TEST_BROWSER_PYTHON")
	}
	base := governanceTestGateway(t, governanceTestConfig(t), adminDir, "ga10-operator")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	key := issueConsumerEventKey(t, ctx, base).Key.ID
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer server.Close()
	command := exec.CommandContext(ctx, python, "testdata/consumer-events-browser.py", base, server.URL, key)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("GA10 browser failed: %s", output)
	}
	t.Log(string(output))
}
