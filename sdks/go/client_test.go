package corgi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newTestClient(t *testing.T, baseURL string, token string, retry *RetryPolicy) *Client {
	t.Helper()
	c, err := NewClient(Config{
		BaseURL:           baseURL,
		TokenProvider:     StaticTokenProvider(token),
		AllowInsecureHTTP: true,
		RetryPolicy:       retry,
		PollInterval:      5 * time.Millisecond,
		MaxPollInterval:   15 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return c
}

func directAgent(t *testing.T, c *Client) *AgentClient {
	t.Helper()
	a, err := c.FromHTTPBaseURL(c.baseURL + "/agents/summary/http")
	if err != nil {
		t.Fatal(err)
	}
	return a
}
func TestSecurityDefaults_HTTPSAndUserinfoAndNoRedirect(t *testing.T) {
	// Default client rejects http://
	if _, err := NewClient(Config{BaseURL: "http://gateway.example.com"}); err == nil {
		t.Fatal("expected error for http:// BaseURL when AllowInsecureHTTP is false")
	}

	// Reject userinfo in URL
	if _, err := NewClient(Config{BaseURL: "https://user:pass@gateway.example.com"}); err == nil {
		t.Fatal("expected error for URL containing userinfo")
	}

	// Reject redirects (CheckRedirect returns http.ErrUseLastResponse)
	var targetHits atomic.Int32
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer targetSrv.Close()

	redirectSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, targetSrv.URL+"/stolen", http.StatusFound)
	}))
	defer redirectSrv.Close()

	c := newTestClient(t, redirectSrv.URL, "secret-token", &RetryPolicy{DisableRetries: true})
	_, err := directAgent(t, c).GetTask(context.Background(), "task")
	if err == nil {
		t.Fatal("expected error on 302 redirect")
	}
	apiErr, ok := IsAPIError(err)
	if !ok || apiErr.StatusCode != http.StatusFound {
		t.Fatalf("expected APIError with status 302, got %v", err)
	}
	if targetHits.Load() != 0 {
		t.Fatalf("redirect target should never be contacted, got %d hits", targetHits.Load())
	}
}

func TestListAgents_Pagination(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/handshake":
			io.WriteString(w, `{"protocolVersion":"1.0","supported":["agent_bindings"],"negotiated":["agent_bindings"],"workspace":{"id":"W","name":"Demo"},"apiKey":{"name":"K","expiresAt":null},"errors":[],"projects":[{"index":0,"id":"prj_019b4a2e-7c12-7000-8000-123456789ab0","slug":"demo","name":"Demo","parentProjectId":null,"accessClient":"ac_demo","available":true,"revision":1,"agents":[],"missing":[],"permissions":{"access":true,"createSubproject":false,"actions":["discover"]}}]}`)
			return
		case "/v1/projects/prj_019b4a2e-7c12-7000-8000-123456789ab0/availability":
			io.WriteString(w, `{"projectId":"prj_019b4a2e-7c12-7000-8000-123456789ab0","revision":1,"project":{"enabled":true,"available":true},"targets":[]}`)
			return
		}
		if r.URL.Path != "/v1/projects/prj_019b4a2e-7c12-7000-8000-123456789ab0/agents" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer tok-1" {
			t.Errorf("unexpected auth header: %q", got)
		}
		if got := r.Header.Get("Accept"); got != MediaTypeJSON {
			t.Errorf("unexpected Accept header: %q", got)
		}
		cursor := r.URL.Query().Get("cursor")
		w.Header().Set("Content-Type", MediaTypeJSON)
		if cursor == "" {
			_ = json.NewEncoder(w).Encode(AgentListPage{
				Items:      []AgentCatalogItem{{Alias: "summary", CardURL: "https://gw.example/v1/projects/prj_019b4a2e-7c12-7000-8000-123456789ab0/agents/summary/.well-known/agent-card.json"}},
				NextCursor: "page-2",
			})
			return
		}
		if cursor != "page-2" {
			t.Errorf("unexpected cursor: %q", cursor)
		}
		_ = json.NewEncoder(w).Encode(AgentListPage{
			Items: []AgentCatalogItem{{Alias: "translate", CardURL: "https://gw.example/v1/projects/prj_019b4a2e-7c12-7000-8000-123456789ab0/agents/translate/.well-known/agent-card.json"}},
		})
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := Connect(ctx, Options{Endpoint: srv.URL, APIKey: "tok-1", Projects: []string{"demo"}, AllowInsecureHTTP: true})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	c := conn.Project("demo")
	if err = c.WaitUntilReady(ctx); err != nil {
		t.Fatal(err)
	}
	page1, err := c.ListAgents(context.Background(), "")
	if err != nil {
		t.Fatalf("ListAgents page 1: %v", err)
	}
	if len(page1.Items) != 1 || page1.Items[0].Alias != "summary" || page1.NextCursor != "page-2" {
		t.Fatalf("unexpected page1: %+v", page1)
	}

	page2, err := c.ListAgents(context.Background(), page1.NextCursor)
	if err != nil {
		t.Fatalf("ListAgents page 2: %v", err)
	}
	if len(page2.Items) != 1 || page2.Items[0].Alias != "translate" || page2.NextCursor != "" {
		t.Fatalf("unexpected page2: %+v", page2)
	}
}

func TestDiscoverCard_ValidAndSameOriginRejection(t *testing.T) {
	var cardPayload func(serverURL string) AgentCard
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/agents/summary/.well-known/agent-card.json" {
			http.NotFound(w, r)
			return
		}
		if got := r.Header.Get("A2A-Version"); got != "" {
			t.Errorf("DiscoverCard must not send A2A-Version header, got %q", got)
		}
		if got := r.Header.Get("Accept"); got != MediaTypeJSON {
			t.Errorf("expected Accept application/json, got %q", got)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer card-tok" {
			t.Errorf("expected Bearer card-tok, got %q", got)
		}
		w.Header().Set("Content-Type", MediaTypeJSON)
		_ = json.NewEncoder(w).Encode(cardPayload("http://" + r.Host))
	}))
	defer srv.Close()

	// 1. Valid same-origin card
	cardPayload = func(base string) AgentCard {
		return AgentCard{
			Name: "summary",
			SupportedInterfaces: []AgentInterface{
				{URL: base + "/agents/summary/a2a", ProtocolBinding: "JSONRPC", ProtocolVersion: "1.0"},
				{URL: base + "/agents/summary/http", ProtocolBinding: "HTTP+JSON", ProtocolVersion: "1.0"},
			},
		}
	}

	// Works via FromCardURL without BaseURL
	c, err := NewClient(Config{
		TokenProvider:     StaticTokenProvider("card-tok"),
		AllowInsecureHTTP: true,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	agent, err := c.FromCardURL(srv.URL + "/agents/summary/.well-known/agent-card.json")
	if err != nil {
		t.Fatalf("FromCardURL: %v", err)
	}
	card, err := agent.DiscoverCard(context.Background())
	if err != nil {
		t.Fatalf("DiscoverCard: %v", err)
	}
	if card.Name != "summary" {
		t.Fatalf("unexpected card name: %q", card.Name)
	}
	if got, want := agent.HTTPBaseURL(), srv.URL+"/agents/summary/http"; got != want {
		t.Fatalf("cached httpBaseURL = %q, want %q", got, want)
	}

	// 2. Cross-origin interface URL must be rejected
	cardPayload = func(_ string) AgentCard {
		return AgentCard{
			Name: "evil",
			SupportedInterfaces: []AgentInterface{
				{URL: "http://evil.example.com/agents/summary/http", ProtocolBinding: "HTTP+JSON", ProtocolVersion: "1.0"},
			},
		}
	}
	agent2, _ := c.FromCardURL(srv.URL + "/agents/summary/.well-known/agent-card.json")
	if _, err := agent2.DiscoverCard(context.Background()); err == nil {
		t.Fatal("expected same-origin rejection for cross-origin interface URL")
	}

	// 3. Userinfo in interface URL must be rejected
	cardPayload = func(base string) AgentCard {
		return AgentCard{
			Name: "userinfo",
			SupportedInterfaces: []AgentInterface{
				{URL: strings.Replace(base, "http://", "http://user:pass@", 1) + "/agents/summary/http", ProtocolBinding: "HTTP+JSON", ProtocolVersion: "1.0"},
			},
		}
	}
	agent3, _ := c.FromCardURL(srv.URL + "/agents/summary/.well-known/agent-card.json")
	if _, err := agent3.DiscoverCard(context.Background()); err == nil {
		t.Fatal("expected rejection for interface URL with userinfo")
	}
}

func TestSendMessage_FixedMessageIDRetryAnd429RetryAfter(t *testing.T) {
	var attempts atomic.Int32
	var seenMessageIDs []string
	var mu sync.Mutex
	var timestamps []time.Time

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/agents/summary/http/message:send" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("A2A-Version"); got != "1.0" {
			t.Errorf("A2A-Version = %q, want 1.0", got)
		}
		if got := r.Header.Get("Content-Type"); got != MediaTypeA2AJSON {
			t.Errorf("Content-Type = %q, want %s", got, MediaTypeA2AJSON)
		}
		if got := r.Header.Get("Accept"); got != MediaTypeA2AJSON {
			t.Errorf("Accept = %q, want %s", got, MediaTypeA2AJSON)
		}

		var body SendMessageRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}

		mu.Lock()
		seenMessageIDs = append(seenMessageIDs, body.Message.MessageID)
		timestamps = append(timestamps, time.Now())
		mu.Unlock()

		n := attempts.Add(1)
		if n == 1 {
			w.Header().Set("Content-Type", MediaTypeJSON)
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"code":"rate_limited","message":"slow down"}}`))
			return
		}
		if n == 2 {
			w.Header().Set("Content-Type", MediaTypeJSON)
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":{"code":"unavailable","message":"try again"}}`))
			return
		}
		w.Header().Set("Content-Type", MediaTypeA2AJSON)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"task": Task{
				ID:        "task-1",
				ContextID: "ctx-1",
				Status:    TaskStatus{State: TaskStateCompleted},
			},
		})
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL, "svc-token", &RetryPolicy{
		MaxRetries:     3,
		InitialBackoff: 5 * time.Millisecond,
		MaxBackoff:     50 * time.Millisecond,
	})

	task, err := directAgent(t, c).SendMessage(context.Background(), SendMessageRequest{
		Message: Message{
			Parts: []Part{NewDataPart(map[string]any{"text": "hello"})},
		},
	})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if task.ID != "task-1" || task.Status.State != TaskStateCompleted {
		t.Fatalf("unexpected task: %+v", task)
	}
	if attempts.Load() != 3 {
		t.Fatalf("expected 3 attempts, got %d", attempts.Load())
	}
	if len(seenMessageIDs) != 3 || seenMessageIDs[0] == "" {
		t.Fatalf("expected 3 non-empty messageIds, got %v", seenMessageIDs)
	}
	if seenMessageIDs[0] != seenMessageIDs[1] || seenMessageIDs[1] != seenMessageIDs[2] {
		t.Fatalf("messageId changed across retries: %v", seenMessageIDs)
	}
	// Verify Retry-After: 1s was honored between attempt 1 and attempt 2.
	if elapsed := timestamps[1].Sub(timestamps[0]); elapsed < 900*time.Millisecond {
		t.Fatalf("expected >= 900ms wait for Retry-After: 1, got %v", elapsed)
	}
}

func TestNoRetryOnNonRetryableErrors(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		code   string
	}{
		{"400", http.StatusBadRequest, `{"error":{"code":"invalid_request","message":"bad field"}}`, "invalid_request"},
		{"401", http.StatusUnauthorized, `{"error":{"code":"unauthenticated","message":"invalid key"}}`, "unauthenticated"},
		{"403", http.StatusForbidden, `{"error":{"code":"forbidden","message":"denied"}}`, "forbidden"},
		{"404", http.StatusNotFound, `{"error":{"code":"not_found","message":"missing"}}`, "not_found"},
		{"409", http.StatusConflict, `{"error":{"code":"idempotency_conflict","message":"conflict"}}`, "idempotency_conflict"},
		{"A2A -32602 even on 503", http.StatusServiceUnavailable, `{"error":{"code":-32602,"message":"invalid params"}}`, "-32602"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var hits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				w.Header().Set("Content-Type", MediaTypeJSON)
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			c := newTestClient(t, srv.URL, "tok", &RetryPolicy{
				MaxRetries:     3,
				InitialBackoff: time.Millisecond,
			})
			_, err := directAgent(t, c).SendMessage(context.Background(), SendMessageRequest{
				Message: Message{Parts: []Part{NewDataPart(map[string]any{"text": "x"})}},
			})
			if err == nil {
				t.Fatal("expected error")
			}
			apiErr, ok := IsAPIError(err)
			if !ok {
				t.Fatalf("expected *APIError, got %T: %v", err, err)
			}
			if apiErr.Code != tc.code {
				t.Fatalf("APIError.Code = %q, want %q", apiErr.Code, tc.code)
			}
			if apiErr.Retryable {
				t.Fatalf("APIError.Retryable = true, want false")
			}
			if hits.Load() != 1 {
				t.Fatalf("expected exactly 1 attempt (no retry), got %d", hits.Load())
			}
		})
	}
}

func TestSendAndWait_AndResumeInput_AndListAndCancel(t *testing.T) {
	var pollCount atomic.Int32
	var resumedMsg Message

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", MediaTypeA2AJSON)
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/http/message:send":
			var req SendMessageRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Message.TaskID != "" {
				resumedMsg = req.Message
				_ = json.NewEncoder(w).Encode(map[string]any{
					"task": Task{
						ID:        req.Message.TaskID,
						ContextID: req.Message.ContextID,
						Status:    TaskStatus{State: TaskStateCompleted},
						Artifacts: []Artifact{{ArtifactID: "art-1", Parts: []Part{NewDataPart(map[string]any{"summary": "done"})}}},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"task": Task{ID: "t-100", ContextID: "c-100", Status: TaskStatus{State: TaskStateSubmitted}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/http/tasks/t-100":
			n := pollCount.Add(1)
			state := TaskStateWorking
			if n >= 2 {
				state = TaskStateInputRequired
			}
			_ = json.NewEncoder(w).Encode(Task{ID: "t-100", ContextID: "c-100", Status: TaskStatus{State: state}})
		case r.Method == http.MethodGet && r.URL.Path == "/http/tasks":
			if r.URL.Query().Get("contextId") != "c-100" || r.URL.Query().Get("pageSize") != "10" || r.URL.Query().Get("includeArtifacts") != "true" {
				t.Errorf("unexpected ListTasks query: %s", r.URL.RawQuery)
			}
			_ = json.NewEncoder(w).Encode(ListTasksResponse{
				Tasks:         []Task{{ID: "t-100", ContextID: "c-100", Status: TaskStatus{State: TaskStateCompleted}}},
				NextPageToken: "next-tok",
				PageSize:      10,
				TotalSize:     1,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/http/tasks/t-100:cancel":
			raw, _ := io.ReadAll(r.Body)
			if strings.TrimSpace(string(raw)) != "{}" {
				t.Errorf("expected {} body for cancel, got %q", string(raw))
			}
			_ = json.NewEncoder(w).Encode(Task{ID: "t-100", ContextID: "c-100", Status: TaskStatus{State: TaskStateCanceled}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c, err := NewClient(Config{
		TokenProvider:     StaticTokenProvider("tok"),
		AllowInsecureHTTP: true,
		PollInterval:      2 * time.Millisecond,
		MaxPollInterval:   10 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	agent, err := c.FromHTTPBaseURL(srv.URL + "/http")
	if err != nil {
		t.Fatalf("FromHTTPBaseURL: %v", err)
	}

	// SendAndWait polls through SUBMITTED -> WORKING -> INPUT_REQUIRED
	task, err := agent.SendAndWait(context.Background(), SendMessageRequest{
		Message:       Message{MessageID: "initial-msg-id", Parts: []Part{NewDataPart(map[string]any{"text": "draft"})}},
		Configuration: &SendMessageConfig{ReturnImmediately: true},
	})
	if err != nil {
		t.Fatalf("SendAndWait: %v", err)
	}
	if task.Status.State != TaskStateInputRequired {
		t.Fatalf("expected INPUT_REQUIRED, got %s", task.Status.State)
	}
	if pollCount.Load() != 2 {
		t.Fatalf("expected 2 GetTask polls, got %d", pollCount.Load())
	}

	// ResumeInput keeps taskId & contextId, generates a fresh messageId
	resumed, err := agent.ResumeInput(context.Background(), task.ID, task.ContextID, map[string]any{"text": "more details"})
	if err != nil {
		t.Fatalf("ResumeInput: %v", err)
	}
	if resumed.Status.State != TaskStateCompleted {
		t.Fatalf("expected COMPLETED after resume, got %s", resumed.Status.State)
	}
	if resumedMsg.TaskID != "t-100" || resumedMsg.ContextID != "c-100" {
		t.Fatalf("ResumeInput did not preserve taskId/contextId: %+v", resumedMsg)
	}
	if resumedMsg.MessageID == "" || resumedMsg.MessageID == "initial-msg-id" {
		t.Fatalf("ResumeInput did not generate a fresh messageId: %q", resumedMsg.MessageID)
	}

	// ListTasks
	listResp, err := agent.ListTasks(context.Background(), ListTasksQuery{
		ContextID:        "c-100",
		PageSize:         10,
		IncludeArtifacts: true,
	})
	if err != nil {
		t.Fatalf("ListTasks: %v", err)
	}
	if len(listResp.Tasks) != 1 || listResp.NextPageToken != "next-tok" {
		t.Fatalf("unexpected ListTasksResponse: %+v", listResp)
	}

	// CancelTask
	canceled, err := agent.CancelTask(context.Background(), "t-100")
	if err != nil {
		t.Fatalf("CancelTask: %v", err)
	}
	if canceled.Status.State != TaskStateCanceled {
		t.Fatalf("expected CANCELED, got %s", canceled.Status.State)
	}
}

func TestStreamMessage_AndSubscribeTask_AndNoRetry(t *testing.T) {
	var streamCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/agents/summary/http/message:stream" {
			n := streamCalls.Add(1)
			if r.Header.Get("X-Fail-Once") == "1" {
				w.Header().Set("Content-Type", MediaTypeJSON)
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"error":{"code":"unavailable","message":"busy"}}`))
				return
			}
			_ = n
			if got := r.Header.Get("Accept"); got != MediaTypeSSE {
				t.Errorf("expected Accept text/event-stream, got %q", got)
			}
			w.Header().Set("Content-Type", MediaTypeSSE)
			flusher, _ := w.(http.Flusher)
			_, _ = fmt.Fprint(w, ": heartbeat\n\n")
			_, _ = fmt.Fprint(w, "data: {\"task\":{\"id\":\"t-s1\",\"contextId\":\"c-s1\",\"status\":{\"state\":\"TASK_STATE_WORKING\"}}}\n\n")
			_, _ = fmt.Fprint(w, "data: {\"artifactUpdate\":{\"taskId\":\"t-s1\",\"contextId\":\"c-s1\",\"lastChunk\":true,\"artifact\":{\"artifactId\":\"a-1\",\"parts\":[{\"data\":{\"summary\":\"hi\"}}]}}}\n\n")
			_, _ = fmt.Fprint(w, "data: {\"statusUpdate\":{\"taskId\":\"t-s1\",\"contextId\":\"c-s1\",\"status\":{\"state\":\"TASK_STATE_COMPLETED\"},\"final\":true}}\n\n")
			if flusher != nil {
				flusher.Flush()
			}
			return
		}
		if r.URL.Path == "/agents/summary/http/tasks/t-s1:subscribe" {
			w.Header().Set("Content-Type", MediaTypeSSE)
			_, _ = fmt.Fprint(w, "data: {\"statusUpdate\":{\"taskId\":\"t-s1\",\"status\":{\"state\":\"TASK_STATE_COMPLETED\"}}}\n\n")
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL, "tok", &RetryPolicy{MaxRetries: 3, InitialBackoff: time.Millisecond})
	agent := directAgent(t, c)

	// Streaming must NOT retry 503
	if _, err := agent.StreamMessage(context.Background(), SendMessageRequest{
		Message: Message{Parts: []Part{NewDataPart(map[string]any{"text": "x"})}},
	}, WithHeader("X-Fail-Once", "1")); err == nil {
		t.Fatal("expected 503 error")
	}
	if streamCalls.Load() != 1 {
		t.Fatalf("StreamMessage must not auto-retry, got %d calls", streamCalls.Load())
	}

	// Normal streaming events
	stream, err := agent.StreamMessage(context.Background(), SendMessageRequest{
		Message: Message{Parts: []Part{NewDataPart(map[string]any{"text": "hello"})}},
	})
	if err != nil {
		t.Fatalf("StreamMessage: %v", err)
	}
	defer stream.Close()

	var events []StreamEvent
	for stream.Next() {
		events = append(events, stream.Event())
	}
	if err := stream.Err(); err != nil {
		t.Fatalf("stream.Err(): %v", err)
	}
	if len(events) != 3 {
		t.Fatalf("expected 3 events, got %d", len(events))
	}
	if events[0].Task == nil || events[0].Task.ID != "t-s1" {
		t.Fatalf("event[0] expected Task, got %+v", events[0])
	}
	if events[1].ArtifactUpdate == nil || events[1].ArtifactUpdate.Artifact == nil || events[1].ArtifactUpdate.Artifact.ArtifactID != "a-1" {
		t.Fatalf("event[1] expected ArtifactUpdate, got %+v", events[1])
	}
	if events[2].StatusUpdate == nil || events[2].StatusUpdate.Status.State != TaskStateCompleted {
		t.Fatalf("event[2] expected StatusUpdate COMPLETED, got %+v", events[2])
	}

	// SubscribeTask
	sub, err := agent.SubscribeTask(context.Background(), "t-s1")
	if err != nil {
		t.Fatalf("SubscribeTask: %v", err)
	}
	defer sub.Close()
	if !sub.Next() || sub.Event().StatusUpdate == nil {
		t.Fatalf("expected StatusUpdate from SubscribeTask, err=%v", sub.Err())
	}
}

func TestDownloadArtifact_SameOriginAndSignedQuery(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/artifacts/download" {
			http.NotFound(w, r)
			return
		}
		if r.URL.RawQuery != "id=art-1&exp=9999999999&sig=abc%2B123" {
			t.Errorf("signed query parameters altered: %q", r.URL.RawQuery)
		}
		authVals := r.Header.Values("Authorization")
		if len(authVals) != 1 || authVals[0] != "Bearer delegated-user-tok" {
			t.Errorf("expected single Authorization Bearer header, got %v", authVals)
		}
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", `attachment; filename="report.pdf"`)
		_, _ = w.Write([]byte("%PDF-1.7-test"))
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL, "service-tok", nil)
	agent := directAgent(t, c)

	// Cross-origin artifact download must be rejected
	if _, err := agent.DownloadArtifact(context.Background(), "http://other-host.example/artifacts/download?sig=1"); err == nil {
		t.Fatal("expected cross-origin artifact download to be rejected")
	}

	// Valid same-origin download with per-request delegated token
	dl, err := agent.DownloadArtifact(
		context.Background(),
		srv.URL+"/artifacts/download?id=art-1&exp=9999999999&sig=abc%2B123",
		WithToken("delegated-user-tok"),
	)
	if err != nil {
		t.Fatalf("DownloadArtifact: %v", err)
	}
	if string(dl.Data) != "%PDF-1.7-test" {
		t.Fatalf("unexpected data: %q", string(dl.Data))
	}
	if dl.ContentType != "application/pdf" {
		t.Fatalf("unexpected ContentType: %q", dl.ContentType)
	}
	if dl.ContentDisposition != `attachment; filename="report.pdf"` {
		t.Fatalf("unexpected ContentDisposition: %q", dl.ContentDisposition)
	}
}

func TestOAuthClientCredentialsProvider_CacheAndAutoRefresh(t *testing.T) {
	var tokenCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}
		if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/x-www-form-urlencoded") {
			t.Errorf("unexpected Content-Type: %q", ct)
		}
		if err := r.ParseForm(); err != nil {
			t.Errorf("ParseForm: %v", err)
		}
		if r.Form.Get("grant_type") != "client_credentials" ||
			r.Form.Get("client_id") != "web-svc" ||
			r.Form.Get("client_secret") != "top-secret" ||
			r.Form.Get("scope") != "discover invoke" ||
			r.Form.Get("audience") != "agent-gateway" {
			t.Errorf("unexpected OAuth form: %v", r.Form)
		}
		n := tokenCalls.Add(1)
		w.Header().Set("Content-Type", MediaTypeJSON)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": fmt.Sprintf("oauth-tok-%d", n),
			"token_type":   "Bearer",
			"expires_in":   120,
		})
	}))
	defer srv.Close()

	provider, err := NewOAuthClientCredentialsProvider(OAuthConfig{
		TokenURL:          srv.URL + "/oauth/token",
		ClientID:          "web-svc",
		ClientSecret:      "top-secret",
		Scope:             "discover invoke",
		Audience:          "agent-gateway",
		RefreshSkew:       30 * time.Second,
		AllowInsecureHTTP: true,
	})
	if err != nil {
		t.Fatalf("NewOAuthClientCredentialsProvider: %v", err)
	}

	fakeNow := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	var nowMu sync.Mutex
	provider.now = func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return fakeNow
	}

	// Concurrent initial calls should only hit TokenURL once
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tok, err := provider.Token(context.Background())
			if err != nil || tok != "oauth-tok-1" {
				t.Errorf("unexpected token=%q err=%v", tok, err)
			}
		}()
	}
	wg.Wait()
	if tokenCalls.Load() != 1 {
		t.Fatalf("expected 1 token fetch while valid, got %d", tokenCalls.Load())
	}

	// Advance time to within RefreshSkew (95s elapsed out of 120s -> 25s left < 30s skew)
	nowMu.Lock()
	fakeNow = fakeNow.Add(95 * time.Second)
	nowMu.Unlock()

	tok2, err := provider.Token(context.Background())
	if err != nil {
		t.Fatalf("Token refresh: %v", err)
	}
	if tok2 != "oauth-tok-2" {
		t.Fatalf("expected refreshed oauth-tok-2, got %q", tok2)
	}
	if tokenCalls.Load() != 2 {
		t.Fatalf("expected 2 token fetches after skew threshold, got %d", tokenCalls.Load())
	}
}

func TestPerRequestTokenProviderOverride(t *testing.T) {
	var seenAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", MediaTypeJSON)
		_ = json.NewEncoder(w).Encode(AgentListPage{Items: []AgentCatalogItem{}})
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL, "default-service-tok", nil)
	if _, err := directAgent(t, c).GetTask(context.Background(), "task", WithTokenProvider(StaticTokenProvider("user-delegated-tok"))); err != nil {
		t.Fatalf("ListAgents: %v", err)
	}
	if seenAuth != "Bearer user-delegated-tok" {
		t.Fatalf("Authorization = %q, want Bearer user-delegated-tok", seenAuth)
	}
}

func TestParseAPIError_BothLayers(t *testing.T) {
	// 1. Corgi Gateway error
	resp1 := &http.Response{
		StatusCode: http.StatusTooManyRequests,
		Header:     http.Header{"Retry-After": []string{"5"}},
	}
	err1 := ParseAPIError(resp1, []byte(`{"error":{"code":"rate_limited","message":"quota exceeded"}}`))
	if err1.Code != "rate_limited" || err1.Message != "quota exceeded" || err1.RetryAfter != 5*time.Second || !err1.Retryable {
		t.Fatalf("unexpected Corgi APIError: %+v", err1)
	}

	// 2. A2A REST google.rpc.Status error
	resp2 := &http.Response{StatusCode: http.StatusNotFound, Header: http.Header{}}
	err2 := ParseAPIError(resp2, []byte(`{"error":{"code":404,"status":"NOT_FOUND","message":"task missing","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"TASK_NOT_FOUND","domain":"a2a-protocol.org"}]}}`))
	if err2.Code != "TASK_NOT_FOUND" || err2.Message != "task missing" || err2.Retryable {
		t.Fatalf("unexpected A2A REST APIError: %+v", err2)
	}

	// 3. A2A JSON-RPC numeric error
	resp3 := &http.Response{StatusCode: http.StatusBadRequest, Header: http.Header{}}
	err3 := ParseAPIError(resp3, []byte(`{"error":{"code":-32602,"message":"duplicate messageId with different payload"}}`))
	if err3.Code != "-32602" || err3.Retryable {
		t.Fatalf("unexpected A2A numeric APIError: %+v", err3)
	}
	var target *APIError
	if !errors.As(err3, &target) {
		t.Fatal("APIError should work with errors.As")
	}
}

func TestConnectValidation(t *testing.T) {
	for _, o := range []Options{
		{Endpoint: "https://gateway.example", APIKey: "K"},
		{Endpoint: "https://gateway.example", Projects: []string{"demo"}},
		{Endpoint: "https://gateway.example?query=1", APIKey: "K", Projects: []string{"demo"}},
		{Endpoint: "https://gateway.example", APIKey: "K", Projects: []string{"demo", "bad--slug"}},
		{Endpoint: "https://gateway.example", APIKey: "K", Projects: []string{"demo"}, CheckTimeout: -1},
		{Endpoint: "http://gateway.example", APIKey: "K", Projects: []string{"demo"}, AllowInsecureHTTP: true},
	} {
		if c, err := Connect(context.Background(), o); err == nil {
			c.Close()
			t.Error("invalid connection accepted")
		}
	}
}
