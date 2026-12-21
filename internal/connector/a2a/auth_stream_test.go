package a2a

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"iter"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
	"github.com/whippet/corgi/internal/platform/httpkit"
	"github.com/whippet/corgi/internal/registry"
)

func TestAuthValidationAndInjection(t *testing.T) {
	allowLoopback, err := httpkit.ParseUpstreamAllowlist("127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []AuthConfig{
		{Type: "unknown"},
		{Type: "bearer", Secret: ""},
		{Type: "bearer", Secret: "tok\r\nX-Inject: 1"},
		{Type: "api_key_header", HeaderName: "Host", Secret: "s"},
		{Type: "api_key_header", HeaderName: "Content-Length", Secret: "s"},
		{Type: "api_key_header", HeaderName: "Content-Type", Secret: "s"},
		{Type: "api_key_header", HeaderName: "X-Bad\r\nHeader", Secret: "s"},
		{Type: "api_key_header", HeaderName: "X-Api-Key", Secret: "bad\nval"},
		{Type: "oauth2_client_credentials", TokenURL: "http://127.0.0.1/tok", ClientID: "c", Secret: "s"},
	} {
		if err := bad.Validate(httpkit.UpstreamAllowlist{}); !errors.Is(err, ErrInvalidAuth) {
			t.Errorf("expected ErrInvalidAuth for %+v, got %v", bad, err)
		}
	}

	t.Run("bearer and api_key_header", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			auth   AuthConfig
			header string
			want   string
		}{
			{"bearer", AuthConfig{Type: "bearer", Secret: "b-secret"}, "Authorization", "Bearer b-secret"},
			{"api_key", AuthConfig{Type: "api_key_header", HeaderName: "X-Api-Key", Secret: "k-secret"}, "X-Api-Key", "k-secret"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var gotHeader string
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					gotHeader = r.Header.Get(tc.header)
					w.Header().Set("Content-Type", "application/json")
					io.WriteString(w, `{"task":{"id":"up-1","contextId":"ctx-1","status":{"state":"TASK_STATE_COMPLETED"}}}`)
				}))
				defer srv.Close()
				route := registry.Interface{URL: srv.URL, ProtocolVersion: "1.0", Binding: "HTTP+JSON"}
				req := Request{
					Operation: "send",
					MessageID: "m-1",
					Parts:     a2a.ContentParts{a2a.NewTextPart("hello"), a2a.NewDataPart(map[string]any{"k": "v"})},
					Auth:      tc.auth,
					Allowlist: allowLoopback,
				}
				res, err := Exchange(t.Context(), route, nil, req)
				if err != nil || res.TaskInfo().TaskID != "up-1" || gotHeader != tc.want {
					t.Fatalf("got res=%v err=%v header=%q", res, err, gotHeader)
				}
			})
		}
	})
}

func TestOAuth2TokenCacheAnd401Retry(t *testing.T) {
	allowLoopback, err := httpkit.ParseUpstreamAllowlist("127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	var tokenCalls atomic.Int32
	var rejectFirst atomic.Bool
	rejectFirst.Store(true)

	oauthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		n := tokenCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "tok-" + r.Form.Get("client_secret") + "-" + string(rune('0'+n)),
			"expires_in":   3600,
		})
	}))
	defer oauthSrv.Close()

	var seenTokens []string
	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		seenTokens = append(seenTokens, tok)
		if rejectFirst.Swap(false) {
			http.Error(w, "expired", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"task":{"id":"up-1","contextId":"ctx-1","status":{"state":"TASK_STATE_COMPLETED"}}}`)
	}))
	defer apiSrv.Close()

	cache := NewTokenCache()
	route := registry.Interface{URL: apiSrv.URL, ProtocolVersion: "1.0", Binding: "HTTP+JSON"}
	req := Request{
		Operation:  "send",
		MessageID:  "m-1",
		Input:      json.RawMessage(`{"hello":"world"}`),
		AgentID:    "agent-1",
		Allowlist:  allowLoopback,
		TokenCache: cache,
		Auth: AuthConfig{
			Type:     "oauth2_client_credentials",
			TokenURL: oauthSrv.URL,
			ClientID: "cid",
			Secret:   "sec1",
			Scopes:   []string{"a2a.invoke"},
		},
	}
	// First call: token #1 -> 401 -> invalidates -> token #2 -> 200 OK.
	if _, err := Exchange(t.Context(), route, nil, req); err != nil {
		t.Fatalf("expected 401 retry to succeed, got %v", err)
	}
	if tokenCalls.Load() != 2 || len(seenTokens) != 2 || seenTokens[0] == seenTokens[1] {
		t.Fatalf("unexpected token calls=%d seen=%v", tokenCalls.Load(), seenTokens)
	}
	// Second call with same (agentID, secret): uses cached token #2 without fetching.
	if _, err := Exchange(t.Context(), route, nil, req); err != nil {
		t.Fatalf("cached call failed: %v", err)
	}
	if tokenCalls.Load() != 2 {
		t.Fatalf("expected cached token reuse, got tokenCalls=%d", tokenCalls.Load())
	}
	// Changing secret invalidates cache key (agentID, sha256(secret)) and fetches token #3.
	req.Auth.Secret = "sec2"
	if _, err := Exchange(t.Context(), route, nil, req); err != nil {
		t.Fatalf("rotated secret call failed: %v", err)
	}
	if tokenCalls.Load() != 3 {
		t.Fatalf("expected cache miss on rotated secret, got tokenCalls=%d", tokenCalls.Load())
	}
}

type mockStreamHandler struct {
	a2asrv.RequestHandler
	streamFunc    func(context.Context, *a2a.SendMessageRequest) iter.Seq2[a2a.Event, error]
	subscribeFunc func(context.Context, *a2a.SubscribeToTaskRequest) iter.Seq2[a2a.Event, error]
	sendFunc      func(context.Context, *a2a.SendMessageRequest) (a2a.SendMessageResult, error)
	getFunc       func(context.Context, *a2a.GetTaskRequest) (*a2a.Task, error)
}

func (m mockStreamHandler) SendStreamingMessage(ctx context.Context, r *a2a.SendMessageRequest) iter.Seq2[a2a.Event, error] {
	return m.streamFunc(ctx, r)
}
func (m mockStreamHandler) SubscribeToTask(ctx context.Context, r *a2a.SubscribeToTaskRequest) iter.Seq2[a2a.Event, error] {
	return m.subscribeFunc(ctx, r)
}
func (m mockStreamHandler) SendMessage(ctx context.Context, r *a2a.SendMessageRequest) (a2a.SendMessageResult, error) {
	return m.sendFunc(ctx, r)
}
func (m mockStreamHandler) GetTask(ctx context.Context, r *a2a.GetTaskRequest) (*a2a.Task, error) {
	return m.getFunc(ctx, r)
}

func TestStreamDirectSSEAndFallback(t *testing.T) {
	allowLoopback, err := httpkit.ParseUpstreamAllowlist("127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	var pollCount atomic.Int32
	h := mockStreamHandler{
		streamFunc: func(ctx context.Context, r *a2a.SendMessageRequest) iter.Seq2[a2a.Event, error] {
			return func(yield func(a2a.Event, error) bool) {
				if !yield(&a2a.Task{ID: "up-1", ContextID: "ctx-1", Status: a2a.TaskStatus{State: a2a.TaskStateWorking}}, nil) {
					return
				}
				if !yield(&a2a.TaskArtifactUpdateEvent{
					TaskID: "up-1", ContextID: "ctx-1", LastChunk: true,
					Artifact: &a2a.Artifact{ID: "art-1", Parts: a2a.ContentParts{a2a.NewTextPart("hello")}},
				}, nil) {
					return
				}
				yield(&a2a.TaskStatusUpdateEvent{
					TaskID: "up-1", ContextID: "ctx-1",
					Status:   a2a.TaskStatus{State: a2a.TaskStateCompleted},
					Metadata: map[string]any{"https://corgi.internal/ext/usage/v1": map[string]any{"estimatedCost": "0.01", "currency": "USD"}},
				}, nil)
			}
		},
		subscribeFunc: func(ctx context.Context, r *a2a.SubscribeToTaskRequest) iter.Seq2[a2a.Event, error] {
			return func(yield func(a2a.Event, error) bool) {
				yield(&a2a.TaskStatusUpdateEvent{TaskID: r.ID, ContextID: "ctx-1", Status: a2a.TaskStatus{State: a2a.TaskStateCompleted}}, nil)
			}
		},
		sendFunc: func(ctx context.Context, r *a2a.SendMessageRequest) (a2a.SendMessageResult, error) {
			return &a2a.Task{ID: "up-2", ContextID: "ctx-2", Status: a2a.TaskStatus{State: a2a.TaskStateWorking}}, nil
		},
		getFunc: func(ctx context.Context, r *a2a.GetTaskRequest) (*a2a.Task, error) {
			pollCount.Add(1)
			return &a2a.Task{
				ID: r.ID, ContextID: "ctx-2",
				Status:    a2a.TaskStatus{State: a2a.TaskStateCompleted},
				Artifacts: []*a2a.Artifact{{ID: "art-2", Parts: a2a.ContentParts{a2a.NewDataPart(map[string]any{"ok": true})}}},
			}, nil
		},
	}
	mux := http.NewServeMux()
	mux.Handle("/rpc", a2asrv.NewJSONRPCHandler(h))
	mux.Handle("/rest/", http.StripPrefix("/rest", a2asrv.NewRESTHandler(h)))
	srv := httptest.NewServer(mux)
	defer srv.Close()

	for _, binding := range []struct {
		name, path string
	}{
		{string(a2a.TransportProtocolHTTPJSON), "/rest"},
		{string(a2a.TransportProtocolJSONRPC), "/rpc"},
	} {
		t.Run("streaming_"+binding.name, func(t *testing.T) {
			route := registry.Interface{URL: srv.URL + binding.path, ProtocolVersion: "1.0", Binding: binding.name}
			start := time.Now()
			var kinds []string
			for ev, err := range Stream(t.Context(), route, true, nil, Request{
				Operation: "send", MessageID: "m-1", Input: json.RawMessage(`{"q":"hi"}`), Allowlist: allowLoopback,
			}) {
				if err != nil {
					t.Fatal(err)
				}
				switch e := ev.(type) {
				case *a2a.Task:
					kinds = append(kinds, "task:"+string(e.Status.State))
				case *a2a.TaskArtifactUpdateEvent:
					kinds = append(kinds, "artifact:"+string(e.Artifact.ID))
				case *a2a.TaskStatusUpdateEvent:
					kinds = append(kinds, "status:"+string(e.Status.State))
				}
			}
			if time.Since(start) > 500*time.Millisecond {
				t.Fatalf("streaming took too long (%v), expected real-time SSE", time.Since(start))
			}
			want := "task:TASK_STATE_WORKING,artifact:art-1,status:TASK_STATE_COMPLETED"
			if strings.Join(kinds, ",") != want {
				t.Fatalf("got %v, want %s", kinds, want)
			}
		})
	}

	t.Run("subscribe_sse", func(t *testing.T) {
		route := registry.Interface{URL: srv.URL + "/rpc", ProtocolVersion: "1.0", Binding: "JSONRPC"}
		var count int
		for ev, err := range Stream(t.Context(), route, true, nil, Request{
			Operation: "reconcile", TaskID: "up-1", Allowlist: allowLoopback,
		}) {
			if err != nil || ev == nil {
				t.Fatal(ev, err)
			}
			count++
		}
		if count != 1 {
			t.Fatalf("expected 1 subscribe event, got %d", count)
		}
	})

	t.Run("non_streaming_fallback", func(t *testing.T) {
		route := registry.Interface{URL: srv.URL + "/rest", ProtocolVersion: "1.0", Binding: "HTTP+JSON"}
		var states []string
		for ev, err := range Stream(t.Context(), route, false, nil, Request{
			Operation: "send", MessageID: "m-2", Input: json.RawMessage(`{"q":"hi"}`), Allowlist: allowLoopback,
		}) {
			if err != nil {
				t.Fatal(err)
			}
			switch e := ev.(type) {
			case *a2a.Task:
				states = append(states, string(e.Status.State))
			case *a2a.TaskArtifactUpdateEvent:
				states = append(states, string(e.Artifact.ID))
			case *a2a.TaskStatusUpdateEvent:
				states = append(states, string(e.Status.State))
			}
		}
		if pollCount.Load() == 0 || strings.Join(states, ",") != "TASK_STATE_WORKING,art-2,TASK_STATE_COMPLETED" {
			t.Fatalf("fallback failed: pollCount=%d states=%v", pollCount.Load(), states)
		}
	})
}
