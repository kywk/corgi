package interop

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"
)

const (
	idA   = "prj_019b4a2e-7c12-7000-8000-123456789ab0"
	idB   = "prj_019b4a2e-7c12-7000-8000-123456789ab1"
	pathA = "/v1/projects/" + idA
	pathB = "/v1/projects/" + idB
)

func TestPA41(t *testing.T) {
	if os.Getenv("CORGI_PA41") != "1" {
		t.Skip("set CORGI_PA41=1 for three SDKs")
	}
	manifest, err := filepath.Abs("availability/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, lang := range []string{"go", "java", "node"} {
		t.Run(lang, func(t *testing.T) {
			dir := t.TempDir()
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
			defer cancel()
			build := exec.CommandContext(ctx, "bash", "availability/build.sh", lang, dir)
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("build: %v\n%s", err, out)
			}
			h := &heartbeat{t: t, lang: lang}
			server := httptest.NewServer(h)
			runCtx, stop := context.WithTimeout(ctx, 20*time.Second)
			defer stop()
			cmd := exec.CommandContext(runCtx, filepath.Join(dir, "probe"), server.URL, manifest)
			cmd.Dir = dir
			out, err := cmd.CombinedOutput()
			server.Close()
			if err != nil {
				t.Errorf("probe: %v\n%s", err, out)
			}
			if !h.helloA || !h.helloB || h.polls != 4 || h.queries != 1 || h.sends != 2 {
				t.Errorf("handshakes=%t/%t GET=%d query=%d sends=%d", h.helloA, h.helloB, h.polls, h.queries, h.sends)
			}
		})
	}
}

type selector struct {
	Name, RequirementHash, BindingID string
	BindingRevision                  int
}

type projection struct {
	Ref, Source, ManifestHash string
	IncludeDiscovered         bool
	Agents                    []selector
}

type heartbeat struct {
	mu                    sync.Mutex
	t                     *testing.T
	lang, instance        string
	helloA, helloB        bool
	declared              projection
	polls, queries, sends int
}

func (h *heartbeat) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if r.Header.Get("Authorization") != "Bearer synthetic" || r.URL.RawQuery != "" {
		h.t.Error("unexpected credential or URL parameters")
		w.WriteHeader(401)
		return
	}
	switch r.Method + " " + r.URL.Path {
	case "POST /v1/handshake":
		h.handshake(w, r)
	case "GET " + pathA + "/availability":
		h.observe(r, "")
		h.polls++
		tag := r.Header.Get("If-None-Match")
		if h.polls == 1 && tag != "" || h.polls == 2 && tag != "\"busy\"" {
			h.t.Errorf("GET %d unexpected validator %q", h.polls, tag)
		}
		w.Header().Set("Cache-Control", "private, no-cache")
		w.Header().Set("ETag", "\"busy\"")
		if h.polls == 2 {
			w.WriteHeader(304)
			return
		}
		if h.polls > 2 {
			w.Header().Set("ETag", fmt.Sprintf("\"rev-%d\"", h.polls))
		}
		json.NewEncoder(w).Encode(snapshot(idA, h.polls))
	case "POST " + pathB + "/availability/query":
		h.observe(r, h.declared.ManifestHash)
		h.queries++
		var q projection
		if json.NewDecoder(r.Body).Decode(&q) != nil || q.IncludeDiscovered || q.ManifestHash != h.declared.ManifestHash ||
			!slices.Equal(q.Agents, h.declared.Agents) || r.Header.Get("If-None-Match") != "" {
			h.t.Error("query must preserve declared selectors without discovery or ETag")
		}
		json.NewEncoder(w).Encode(snapshot(idB, 1))
	case "POST " + pathA + "/messages:send", "POST " + pathB + "/messages:send":
		h.send(w, r)
	default:
		h.t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		w.WriteHeader(404)
	}
}

func (h *heartbeat) handshake(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProtocolVersion string
		Projects        []projection
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil || req.ProtocolVersion != "1.0" || len(req.Projects) != 1 {
		h.t.Error("expected one project per handshake")
		w.WriteHeader(400)
		return
	}
	p := req.Projects[0]
	id, actions := idA, []string{"discover", "invoke"}
	switch p.Ref {
	case "demo-a":
		if h.helloA || p.Source != "discover" {
			h.t.Error("unexpected discovery handshake")
		}
		h.helloA = true
	case "demo-b":
		if h.helloB || p.Source != "manifest" || p.ManifestHash == "" || len(p.Agents) != 4 {
			h.t.Error("unexpected manifest handshake")
			w.WriteHeader(400)
			return
		}
		for i, name := range []string{"review", "read", "check", "report"} {
			if p.Agents[i].Name != name || p.Agents[i].RequirementHash == "" {
				h.t.Errorf("invalid requirement %s", name)
			}
		}
		if p.Agents[0].BindingID != "bind_b_review" || p.Agents[0].BindingRevision != 7 {
			h.t.Error("missing pinned binding")
		}
		h.helloB, h.declared = true, p
		id, actions = idB, []string{"invoke"}
	default:
		h.t.Error("unknown project")
		w.WriteHeader(400)
		return
	}
	project := snapshot(id, 0)
	project["index"], project["slug"], project["name"], project["missing"] = 0, p.Ref, "Demo", []string{}
	project["parentProjectId"] = nil
	project["permissions"] = map[string]any{"createSubproject": false, "access": true, "actions": actions}
	json.NewEncoder(w).Encode(map[string]any{
		"protocolVersion": "1.0", "supported": []string{"agent_bindings"}, "negotiated": []string{"agent_bindings"},
		"workspace": map[string]string{"id": "W", "name": "Demo"}, "apiKey": map[string]any{"name": "K", "expiresAt": nil},
		"projects": []any{project}, "errors": []any{},
	})
}

func (h *heartbeat) send(w http.ResponseWriter, r *http.Request) {
	var msg struct {
		Name, BindingID, Input, MessageID, ManifestHash string
		BindingRevision                                 int
	}
	err := json.NewDecoder(r.Body).Decode(&msg)
	peer := msg.BindingRevision == 7 && h.sends == 0 && h.polls == 3 && h.queries == 1 &&
		r.URL.Path == pathB+"/messages:send" && msg.Input == "peer" &&
		msg.BindingID == "bind_b_review" && msg.ManifestHash == h.declared.ManifestHash
	restored := msg.BindingRevision == 8 && h.sends == 1 && h.polls == 4 &&
		r.URL.Path == pathA+"/messages:send" && msg.Input == "restored" &&
		msg.BindingID == "bind_a_review"
	if err != nil || msg.Name != "review" || msg.MessageID == "" || !(peer || restored) {
		h.t.Errorf("unexpected send %s at poll %d", msg.Input, h.polls)
	}
	h.sends++
	fmt.Fprintf(w, `{"taskId":"task-%d","contextId":"ctx","status":"completed","output":{"result":"ok"}}`, h.sends)
}

func (h *heartbeat) observe(r *http.Request, hash string) {
	get := r.Header.Get
	if h.instance == "" {
		h.instance = get("Corgi-Instance-Id")
	}
	if h.instance == "" || get("Corgi-Instance-Id") != h.instance ||
		get("Corgi-Sdk-Language") != h.lang || get("Corgi-Sdk-Version") == "" ||
		get("Corgi-App-Name") != "interop" || get("Corgi-App-Version") != "1" ||
		get("Corgi-Manifest-Hash") != hash {
		h.t.Error("inconsistent heartbeat headers")
	}
}

func snapshot(id string, step int) map[string]any {
	now := time.Now().UTC().Truncate(time.Second)
	prefix, names := "bind_a_", []string{"review"}
	if id == idB {
		prefix, names = "bind_b_", []string{"review", "read", "check", "report"}
	}
	var agents []map[string]any
	for _, name := range names {
		a := map[string]any{"name": name, "enabled": true, "online": "online", "available": true, "ready": true, "registration": "enabled",
			"bindingId": prefix + name, "bindingRevision": 7, "observedAt": now, "onlineValidUntil": now.Add(30 * time.Second), "statusValidUntil": now.Add(90 * time.Second)}
		if id == idA && step == 4 {
			a["bindingRevision"] = 8
		}
		if id == idA && step == 1 {
			a["ready"], a["reason"], a["allowQueue"] = false, "capacity_busy", true
		}
		if id == idA && step == 3 || name == "report" && step == 0 {
			state, code := "revoked", "resource_revoked"
			if name == "report" {
				state, code = "pending_review", "pending_review"
				delete(a, "bindingId")
				delete(a, "bindingRevision")
			}
			a["enabled"], a["online"], a["available"], a["ready"], a["registration"] = false, "unknown", false, false, state
			a["error"] = map[string]any{"code": code, "message": "Blocked", "actionRequired": "admin", "retryable": false, "traceId": "trace"}
		}
		agents = append(agents, a)
	}
	return map[string]any{"id": id, "accessClient": "ac_demo", "available": true, "revision": step + 1, "agents": agents}
}
