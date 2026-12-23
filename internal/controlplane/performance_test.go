package controlplane

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/catalog"
)

func TestStaticCachingAndEncoding(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"index.html": "SPA", "assets/app-1a2b.js": "plain", "assets/app-1a2b.js.br": "brotli", "assets/app-1a2b.js.gz": "gzip", "assets/raw-9z.js": "raw",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	h := New(Config{AdminDir: dir, AdminBasePath: "/admin"})
	const immutable = "public, max-age=31536000, immutable"
	for _, tc := range []struct{ path, accept, encoding, body, cache string }{
		{"/admin/assets/app-1a2b.js", "gzip, br", "br", "brotli", immutable},
		{"/admin/assets/app-1a2b.js", "gzip, br;q=0", "gzip", "gzip", immutable},
		{"/admin/assets/app-1a2b.js", "", "", "plain", immutable},
		{"/admin/assets/raw-9z.js", "br", "", "raw", immutable},
		{"/admin/", "br", "", "SPA", "no-cache"},
		{"/admin/deep/link", "br", "", "SPA", "no-cache"},
	} {
		w := request(h, "GET", tc.path, "", "Accept-Encoding", tc.accept)
		if w.Code != 200 || w.Body.String() != tc.body || w.Header().Get("Content-Encoding") != tc.encoding || w.Header().Get("Cache-Control") != tc.cache || w.Header().Get("Vary") != "Accept-Encoding" {
			t.Fatalf("%+v: %d %v %s", tc, w.Code, w.Header(), w.Body)
		}
		if strings.HasSuffix(tc.path, ".js") && !strings.Contains(w.Header().Get("Content-Type"), "javascript") {
			t.Fatalf("content type %q", w.Header().Get("Content-Type"))
		}
		again := request(h, "GET", tc.path, "", "Accept-Encoding", tc.accept, "If-None-Match", w.Header().Get("ETag"))
		if again.Code != http.StatusNotModified || again.Body.Len() != 0 {
			t.Fatalf("%s revalidation: %d", tc.path, again.Code)
		}
	}
	// An error after a sidecar was chosen must stay readable.
	w := request(h, "GET", "/admin/assets/app-1a2b.js", "", "Accept-Encoding", "br", "Range", "bytes=99-100")
	checkProblem(t, w, 416)
	if w.Header().Get("Content-Encoding") != "" || strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
		t.Fatal(w.Header())
	}
}

func TestAdminReadsAreCompressed(t *testing.T) {
	op := routes()["GET /v1/admin/audit"]
	events := []any{}
	for i := range 100 {
		events = append(events, map[string]any{"id": fmt.Sprintf("3f0c%04d-aaaa", i), "at": "2026-01-01T00:00:00Z", "action": "review.submitted", "outcome": "success", "subject": "agent", "workspaceId": "w", "actor": map[string]any{"kind": "human", "id": "root"}})
	}
	a := Admin{
		Authorize:  func(context.Context, Command) error { return nil },
		Operations: map[string]Operation{"listAuditEvents": func(context.Context, Command) (any, error) { return map[string]any{"events": events}, nil }},
	}
	read := func(accept string) (*httptest.ResponseRecorder, []byte) {
		r := httptest.NewRequest("GET", "/v1/admin/audit", nil)
		r.Header.Set("Accept-Encoding", accept)
		w := httptest.NewRecorder()
		if err := a.execute(w, r, op, "admin"); err != nil {
			t.Fatal(err)
		}
		return w, w.Body.Bytes()
	}
	plainResp, plain := read("identity")
	packedResp, packed := read("gzip")
	if plainResp.Header().Get("Content-Encoding") != "" || packedResp.Header().Get("Content-Encoding") != "gzip" || len(packed)*5 > len(plain) {
		t.Fatalf("plain=%d packed=%d %v", len(plain), len(packed), packedResp.Header())
	}
	z, err := gzip.NewReader(strings.NewReader(string(packed)))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(z); err != nil || string(got) != string(plain) {
		t.Fatal("compressed body differs", err)
	}
	var out struct {
		Events []struct{ ID, Subject string }
	}
	if json.Unmarshal(plain, &out) != nil || len(out.Events) != 100 || out.Events[0].Subject != "agent" {
		t.Fatalf("%s", plain)
	}
}

type listOnlyCatalog struct {
	UpstreamCatalog
	agents []catalog.UpstreamAgent
}

func (c listOnlyCatalog) ListUpstreamAgents(context.Context, catalog.Scope) ([]catalog.UpstreamAgent, error) {
	return c.agents, nil
}

func (c listOnlyCatalog) Publications(context.Context, catalog.Scope, string) (map[string]catalog.Publication, error) {
	return map[string]catalog.Publication{"alias-1": {Revision: 3, Live: true}}, nil
}

func (c listOnlyCatalog) AgentMounts(context.Context, catalog.Scope, string, int64) ([]catalog.AgentMount, error) {
	return nil, nil
}

func (c listOnlyCatalog) CardChecks(context.Context, catalog.Scope, string) (map[string]catalog.CardCheck, error) {
	return nil, nil
}

func TestUpstreamListReadsRuntimeOnce(t *testing.T) {
	cat, calls := listOnlyCatalog{}, 0
	for i := range 50 {
		mode := "outbound"
		if i%5 == 0 {
			mode = "direct"
		}
		cat.agents = append(cat.agents, catalog.UpstreamAgent{Agent: catalog.Agent{AgentID: fmt.Sprint("a", i)}, Alias: fmt.Sprint("alias-", i), ConnectionMode: mode, Enabled: true, Capacity: 2})
	}
	ops := UpstreamOperations(UpstreamConfig{Catalog: cat, Runtime: func(_ context.Context, _ catalog.Scope, ids []string) (map[string]RuntimeSnapshot, error) {
		calls++
		if len(ids) != 40 {
			t.Fatalf("asked for %d agents", len(ids))
		}
		// A partial failure must keep the readable entries.
		return map[string]RuntimeSnapshot{"a1": {AvailableSlots: 1, UpdatedAt: time.Now()}, "a2": {}}, context.DeadlineExceeded
	}})
	out, err := ops["listUpstreamAgents"](t.Context(), Command{})
	if err != nil || calls != 1 {
		t.Fatal(err, calls)
	}
	items := out.(map[string]any)["items"].([]map[string]any)
	for i, want := range []string{"online", "online", "busy", "offline"} {
		if items[i]["status"] != want {
			t.Fatalf("item %d is %v, want %s", i, items[i]["status"], want)
		}
	}
	if items[0]["published"] != false || items[1]["published"] != true || items[1]["publicationRevision"] != int64(3) {
		t.Fatalf("publication state: %v %v", items[0], items[1])
	}
}
