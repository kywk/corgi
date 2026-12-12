package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type loopback struct{ http.Handler }

func (l loopback) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Body != nil {
		defer r.Body.Close()
	}
	w := httptest.NewRecorder()
	l.ServeHTTP(w, r)
	return w.Result(), nil
}

func TestAT17ManagedTool(t *testing.T) {
	ctx := t.Context()
	g := Grant{ID: "grant-1", WorkspaceID: "team", ProjectID: "notes", TaskID: "task-1", AttemptID: "attempt-1", UserID: "alice", ToolID: "notes.write", ExpiresAt: time.Now().Add(time.Minute)}
	var calls atomic.Int32
	server := sdk.NewServer(&sdk.Implementation{Name: "notes", Version: "1"}, nil)
	type note struct {
		Revision int64 `json:"revision"`
	}
	sdk.AddTool(server, &sdk.Tool{Name: "write"}, func(_ context.Context, r *sdk.CallToolRequest, n note) (*sdk.CallToolResult, note, error) {
		calls.Add(1)
		meta, _ := r.Params.Meta[GrantMetaKey].(map[string]any)
		if meta["grant_id"] != g.ID || meta["task_id"] != g.TaskID || meta["attempt_id"] != g.AttemptID || n.Revision != 9007199254740993 {
			t.Error("grant correlation or argument precision lost")
		}
		return nil, n, nil
	})
	sdk.AddTool(server, &sdk.Tool{Name: "hidden"}, func(context.Context, *sdk.CallToolRequest, note) (*sdk.CallToolResult, note, error) {
		t.Error("unbound tool called")
		return nil, note{}, nil
	})
	h := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return server }, &sdk.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	b := Binding{Name: "write", FunctionName: "write_note"}
	cfg := Config{WorkspaceID: g.WorkspaceID, ProjectID: g.ProjectID, Endpoint: "https://example.com/mcp", Token: "upstream", Tools: map[string]Binding{g.ToolID: b},
		HTTPClient: &http.Client{Transport: loopback{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer upstream" || r.Header.Get("X-Gateway-User-ID") != "" {
				t.Error("credential isolation")
			}
			h.ServeHTTP(w, r)
		})}}}
	candidate, defs, err := Discover(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer candidate.Close()
	b.SHA256 = defs[g.ToolID].SHA256
	if len(defs) != 1 || b.SHA256 == "" {
		t.Fatal(defs)
	}
	args := json.RawMessage(`{"revision":9007199254740993}`)
	used, revoked := false, true
	attempts := 0
	consume := func(_ context.Context, grant Grant, raw json.RawMessage, digest string) (Grant, error) {
		attempts++
		if revoked || used || digest != b.SHA256 || string(raw) != string(args) {
			return Grant{}, ErrGrant
		}
		used = true
		return grant, nil
	}
	check := func(s *Session, grant Grant, raw json.RawMessage, want error) {
		t.Helper()
		if _, err := s.Call(ctx, grant, raw, consume); !errors.Is(err, want) {
			t.Fatalf("got %v, want %v", err, want)
		}
	}
	check(candidate, g, args, ErrBinding)
	cfg.Tools[g.ToolID] = b
	s, _, err := Discover(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	other := g
	other.ProjectID = "sibling"
	check(s, other, args, ErrGrant)
	check(s, g, json.RawMessage(`{"revision":"wrong"}`), ErrArguments)
	if attempts != 0 {
		t.Fatal("consumed before validation")
	}
	check(s, g, args, ErrGrant)
	if calls.Load() != 0 || attempts != 1 {
		t.Fatal("revocation was not checked")
	}
	revoked = false
	out, err := s.Call(ctx, g, args, consume)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Structured note `json:"structuredContent"`
	}
	if json.Unmarshal(out, &got) != nil || got.Structured.Revision != 9007199254740993 {
		t.Fatalf("unexpected result %s", out)
	}
	check(s, g, args, ErrGrant)
	if calls.Load() != 1 || attempts != 3 {
		t.Fatalf("calls %d, redemptions %d", calls.Load(), attempts)
	}
	cfg.Endpoint += "/changed"
	if changed, _, err := Discover(ctx, cfg); !errors.Is(err, ErrBinding) {
		if changed != nil {
			changed.Close()
		}
		t.Fatalf("changed destination accepted: %v", err)
	}
}
