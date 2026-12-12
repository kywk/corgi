package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/whippet/corgi"
	"github.com/whippet/corgi/internal/testdb"
)

func TestEmbeddedGateway(t *testing.T) {
	cfg := gateway.Config{
		DatabaseURL: testdb.New(t), EncryptionKey: make([]byte, 32),
		PublicBaseURL: "https://gateway.example.invalid",
		Artifacts:     &gateway.ArtifactConfig{Backend: "local", LocalDir: t.TempDir()},
	}
	rand.Read(cfg.EncryptionKey)
	app, err := gateway.OpenWithAdmin(t.Context(), cfg, gateway.AdminConfig{Identity: hostAdminIdentity})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := app.Close(); err != nil {
			t.Error(err)
		}
	}()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, cfg.PublicBaseURL+"/v1/admin/workspaces", nil)
	req.Header.Set("X-Admin-Role", "superadmin")
	check := func(r *http.Request, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("admin HTTP %d, want %d", w.Code, want)
		}
	}
	check(req, http.StatusUnauthorized)
	check(req.WithContext(context.WithValue(req.Context(), adminKey{}, "host-admin")), http.StatusOK)
}

func TestPublishedTask(t *testing.T) {
	base := url.URL{Scheme: "https", Host: "gateway.example.invalid", Path: "/prefix"}
	const wire = `{"id":"task-1","status":{"state":"TASK_STATE_COMPLETED"}}`
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sample" || r.Header.Get("A2A-Version") != "1.0" || r.Header.Get("Accept") != "application/a2a+json" {
			t.Error("missing consumer credentials or protocol headers")
		}
		switch r.Method + " " + r.URL.Path {
		case "POST /agents/notes/http/message:send":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			data, _ := json.Marshal(body)
			if r.Header.Get("Content-Type") != "application/a2a+json" || string(data) != `{"message":{"messageId":"msg-1","parts":[{"data":{"text":"hello"}}],"role":"ROLE_USER"}}` {
				t.Errorf("unexpected message %s", data)
			}
			fmt.Fprintf(w, `{"task":%s}`, wire)
		case "GET /agents/notes/http/tasks/task-1":
			fmt.Fprint(w, wire)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	})
	h := host{handler: handler, base: base, alias: "notes", token: "sample"}
	sent, err := h.call(t.Context(), "run", "msg-1", "hello")
	if err != nil || sent.ID != "task-1" {
		t.Fatalf("send: %+v %v", sent, err)
	}
	got, err := h.call(t.Context(), "status", sent.ID, "")
	if err != nil || got.Status.State != "TASK_STATE_COMPLETED" {
		t.Fatalf("status: %+v %v", got, err)
	}
}
