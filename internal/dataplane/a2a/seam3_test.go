package a2a

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
	"github.com/whippet/corgi/internal/artifact"
	"github.com/whippet/corgi/internal/billing"
	"github.com/whippet/corgi/internal/catalog"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/mount"
	signing "github.com/whippet/corgi/internal/platform/crypto"
	"github.com/whippet/corgi/internal/platform/httpkit"
	"github.com/whippet/corgi/internal/protocol"
	"github.com/whippet/corgi/internal/registry"
	"github.com/whippet/corgi/internal/scheduler"
)

type seam3Repo struct {
	mu        sync.Mutex
	route     Route
	tasks     map[string]protocol.Task
	receipt   *scheduler.Receipt
	recorded  int
	submitted int
	mounts    []mount.Resource
	mountErr  error
}

func (r *seam3Repo) Admit(context.Context, billing.Reservation, string) error { return nil }
func (r *seam3Repo) Lookup(context.Context, protocol.Target) (Route, error) {
	return r.route, nil
}
func (r *seam3Repo) Get(_ context.Context, _ string, id string, _ bool) (protocol.Task, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	t, ok := r.tasks[id]
	if !ok {
		return protocol.Task{}, protocol.ErrMissing
	}
	return t, nil
}
func (r *seam3Repo) SetTask(t protocol.Task) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.tasks == nil {
		r.tasks = map[string]protocol.Task{}
	}
	r.tasks[t.ID] = t
}
func (r *seam3Repo) List(context.Context, protocol.Query) (protocol.Page, error) {
	return protocol.Page{}, nil
}
func (r *seam3Repo) Push(context.Context, string, string, string, protocol.PushConfig) ([]protocol.PushConfig, error) {
	return nil, nil
}
func (r *seam3Repo) Evidence(_ context.Context, _ protocol.Task) (*scheduler.Receipt, *Resources, error) {
	return r.receipt, &Resources{Skills: []Revision{}, Harnesses: []Revision{}}, nil
}
func (r *seam3Repo) Mounts(context.Context, Route, string) ([]mount.Resource, error) {
	return r.mounts, r.mountErr
}
func (r *seam3Repo) RecordRemote(ctx context.Context, p Route, m protocol.Message, res a2a.SendMessageResult) (protocol.Task, error) {
	t, _, err := r.RecordRemoteAttempt(ctx, p, m, res)
	return t, err
}
func (r *seam3Repo) RecordRemoteAttempt(_ context.Context, p Route, m protocol.Message, res a2a.SendMessageResult) (protocol.Task, string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.recorded++
	id := m.TaskID
	if id == "" {
		id = fmt.Sprintf("local-task-%d", r.recorded)
	}
	ctxID := m.ContextID
	if ctxID == "" {
		ctxID = "local-ctx-1"
	}
	status := "running"
	var arts []artifact.Result
	if t, ok := res.(*a2a.Task); ok {
		switch t.Status.State {
		case a2a.TaskStateCompleted:
			status = "succeeded"
		case a2a.TaskStateFailed:
			status = "failed"
		case a2a.TaskStateInputRequired:
			status = "waiting_input"
		}
		for _, a := range t.Artifacts {
			if a == nil {
				continue
			}
			var parts []artifact.Output
			for _, pt := range a.Parts {
				switch pt.Content.(type) {
				case a2a.Data:
					b, _ := json.Marshal(pt.Data())
					canon, _ := scheduler.CanonicalOutput(b)
					parts = append(parts, artifact.Output{Info: artifact.Info{Kind: "data", MediaType: "application/json"}, Body: canon})
				case a2a.Text:
					parts = append(parts, artifact.Output{Info: artifact.Info{Kind: "text", MediaType: "text/plain"}, Body: []byte(pt.Text())})
				case a2a.URL:
					parts = append(parts, artifact.Output{Info: artifact.Info{Kind: "file", MediaType: pt.MediaType}, URL: string(pt.URL())})
				}
			}
			arts = append(arts, artifact.Result{Ref: artifact.Ref{Task: id, Artifact: string(a.ID)}, Parts: parts})
		}
	}
	lt := protocol.Task{ID: id, ContextID: ctxID, Alias: p.Alias, Status: status, Version: int64(r.recorded), Artifacts: arts}
	if r.tasks == nil {
		r.tasks = map[string]protocol.Task{}
	}
	r.tasks[id] = lt
	return lt, "att-1", nil
}

type seam3Catalog struct{}

func (seam3Catalog) ListAvailableAgents(context.Context, catalog.Access, string, string) ([]catalog.AvailableAgent, string, error) {
	return []catalog.AvailableAgent{{Alias: "direct", Status: "available"}}, "", nil
}

type seam3Usage struct {
	calls []billing.UsageReport
	task  billing.Task
	agent string
}

func (u *seam3Usage) ReconcileUsage(_ context.Context, _ billing.Reservation, _ string, _ string, r billing.UsageReport) error {
	u.calls = append(u.calls, r)
	return nil
}
func (u *seam3Usage) RecordUsageLedger(_ context.Context, t billing.Task, agentID, _ string, r billing.UsageReport) error {
	u.task = t
	u.agent = agentID
	u.calls = append(u.calls, r)
	return nil
}

type seam3Scheduler struct {
	Scheduler
	submitted int
}

func (s *seam3Scheduler) SubmitInitial(_ context.Context, r scheduler.InitialSubmission) (scheduler.Task, bool, error) {
	t := r.Task
	s.submitted++
	t.TaskID = "out-1"
	t.Status = scheduler.Submitted
	return t, true, nil
}
func (s *seam3Scheduler) WakeOne(context.Context, scheduler.TaskKey) error { return nil }

type stubRateLimiter struct{ err error }

func (l stubRateLimiter) CheckSendLimit(context.Context, Caller, bool) error { return l.err }

type stubOutbound struct {
	avail      map[string]bool
	dispatched int
}

func (o *stubOutbound) Available(_ context.Context, _, _, agentID string) (bool, error) {
	return o.avail[agentID], nil
}
func (o *stubOutbound) DispatchTask(context.Context, scheduler.Task) error {
	o.dispatched++
	return nil
}

type upstreamMock struct {
	a2asrv.RequestHandler
	lastAuth string
	lastMsg  *a2a.Message
}

func (m *upstreamMock) SendMessage(_ context.Context, r *a2a.SendMessageRequest) (a2a.SendMessageResult, error) {
	m.lastMsg = r.Message
	return &a2a.Task{
		ID: "upstream-99", ContextID: "up-ctx",
		Status:    a2a.TaskStatus{State: a2a.TaskStateCompleted},
		Artifacts: []*a2a.Artifact{{ID: "ans", Parts: a2a.ContentParts{a2a.NewDataPart(map[string]any{"ok": true})}}},
		Metadata:  map[string]any{billing.UsageExtURI: map[string]any{"modelProfile": "fast", "inputTokens": 10, "outputTokens": 20, "estimatedCost": "0.005", "currency": "USD"}},
	}, nil
}
func (m *upstreamMock) SendStreamingMessage(_ context.Context, r *a2a.SendMessageRequest) iter.Seq2[a2a.Event, error] {
	return func(yield func(a2a.Event, error) bool) {
		if !yield(&a2a.Task{ID: "upstream-stream", ContextID: "up-ctx", Status: a2a.TaskStatus{State: a2a.TaskStateWorking}}, nil) {
			return
		}
		if !yield(&a2a.TaskArtifactUpdateEvent{
			TaskID: "upstream-stream", ContextID: "up-ctx", LastChunk: true,
			Artifact: &a2a.Artifact{ID: "art-1", Parts: a2a.ContentParts{a2a.NewDataPart(map[string]any{"z": 1})}},
		}, nil) {
			return
		}
		yield(&a2a.TaskStatusUpdateEvent{
			TaskID: "upstream-stream", ContextID: "up-ctx",
			Status:   a2a.TaskStatus{State: a2a.TaskStateCompleted},
			Metadata: map[string]any{billing.UsageExtURI: map[string]any{"estimatedCost": "0.02", "currency": "USD"}},
		}, nil)
	}
}

func TestSeam3KeyRingAuthUsageAndMultimodal(t *testing.T) {
	allowLoopback, err := httpkit.ParseUpstreamAllowlist("127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	kr, err := signing.NewKeyRing(2, map[int][]byte{
		1: []byte("11111111111111111111111111111111"),
		2: []byte("22222222222222222222222222222222"),
	})
	if err != nil {
		t.Fatal(err)
	}

	mock := &upstreamMock{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mock.lastAuth = r.Header.Get("X-Upstream-Key")
		a2asrv.NewRESTHandler(mock).ServeHTTP(w, r)
	}))
	defer srv.Close()

	aad := []byte("catalog_upstream_agents\x00w\x00pub-p\x00ag-1\x00" + srv.URL)
	sealed, err := kr.Seal([]byte("super-secret"), aad)
	if err != nil {
		t.Fatal(err)
	}
	// Verify v1-sealed value can also be opened after rotation.
	krV1, _ := signing.NewKeyRing(1, map[int][]byte{1: []byte("11111111111111111111111111111111")})
	sealedV1, _ := krV1.Seal([]byte("super-secret"), aad)

	for _, tc := range []struct {
		name      string
		credRef   string
		endpoint  string
		allowlist httpkit.UpstreamAllowlist
		wantErr   error
	}{
		{"v2 credential", sealed, srv.URL, allowLoopback, nil},
		{"v1 rotated credential", sealedV1, srv.URL, allowLoopback, nil},
		{"wrong AAD endpoint", sealed, srv.URL + "/tampered", allowLoopback, protocol.ErrDenied},
		{"ssrf blocked without allowlist", sealed, srv.URL, httpkit.UpstreamAllowlist{}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			member := TargetMember{
				ProjectID: "pub-p", AgentID: "ag-1", ConnectionMode: "direct", Endpoint: tc.endpoint,
				AuthType: "api_key_header", AuthConfig: json.RawMessage(`{"headerName":"X-Upstream-Key"}`),
				CredentialRef: tc.credRef, Streaming: true,
				Interface: &registry.Interface{URL: srv.URL, Binding: "HTTP+JSON", ProtocolVersion: "1.0"},
			}
			repo := &seam3Repo{route: Route{
				PublicationProjectID: "pub-p",
				Publication:          protocol.Publication{Alias: "direct", Streaming: true, Timeout: time.Minute},
				Members:              []TargetMember{member},
				Remote:               member.Interface,
				RemoteMember:         &member,
			}}
			usage := &seam3Usage{}
			d := Dispatcher{
				Catalog: seam3Catalog{}, Usage: usage, KeyRing: kr, Allowlist: tc.allowlist,
				Open: func(context.Context, Caller) (Repository, error) { return repo, nil },
			}
			sess, err := d.Session(t.Context(), Caller{ProjectGrant: identity.ProjectGrant{WorkspaceID: "w", ProjectID: "child-p", ClientID: "c"}})
			if err != nil {
				t.Fatal(err)
			}
			ctx := withParts(t.Context(), a2a.ContentParts{
				a2a.NewTextPart("summarize"),
				a2a.NewFileURLPart("https://files.invalid/doc.pdf", "application/pdf"),
				a2a.NewDataPart(map[string]any{"lang": "zh-TW"}),
			})
			task, err := sess.Service.Send(ctx, protocol.Message{Alias: "direct", MessageID: "m-1", Input: json.RawMessage(`{"parts":[]}`)})
			if tc.name == "ssrf blocked without allowlist" {
				if err == nil {
					t.Fatal("expected SSRF block for http://127.0.0.1")
				}
				return
			}
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("got %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil || task.Status != "succeeded" || mock.lastAuth != "super-secret" {
				t.Fatalf("unexpected result: task=%+v err=%v auth=%q", task, err, mock.lastAuth)
			}
			if len(mock.lastMsg.Parts) != 3 || mock.lastMsg.Parts[0].Text() != "summarize" {
				t.Fatalf("multimodal parts not forwarded: %+v", mock.lastMsg.Parts)
			}
			if len(usage.calls) != 1 || usage.calls[0].EstimatedCost != "0.005" || usage.agent != "ag-1" || usage.task.ProjectID != "child-p" {
				t.Fatalf("usage not reconciled: %+v task=%+v agent=%s", usage.calls, usage.task, usage.agent)
			}
		})
	}
}

func TestSeam3AgentGroupRoutingAndStreaming(t *testing.T) {
	allowLoopback, err := httpkit.ParseUpstreamAllowlist("127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	mock := &upstreamMock{}
	srv := httptest.NewServer(a2asrv.NewRESTHandler(mock))
	defer srv.Close()

	directMember := TargetMember{
		ProjectID: "p", AgentID: "ag-direct", ConnectionMode: "direct", Endpoint: srv.URL,
		Streaming: true, Interface: &registry.Interface{URL: srv.URL, Binding: "HTTP+JSON", ProtocolVersion: "1.0"},
	}
	outMember := TargetMember{ProjectID: "p", AgentID: "ag-out", ConnectionMode: "outbound"}

	t.Run("mixed group skips unavailable outbound and uses direct", func(t *testing.T) {
		out := &stubOutbound{avail: map[string]bool{"ag-out": false}}
		sched := &seam3Scheduler{}
		repo := &seam3Repo{route: Route{
			PublicationProjectID: "p", GroupID: "grp-1",
			Publication: protocol.Publication{Alias: "direct", Streaming: true, Timeout: time.Minute},
			Members:     []TargetMember{outMember, directMember},
		}}
		d := Dispatcher{Catalog: seam3Catalog{}, Scheduler: sched, Outbound: out, Allowlist: allowLoopback, Open: func(context.Context, Caller) (Repository, error) { return repo, nil }}
		sess, _ := d.Session(t.Context(), Caller{ProjectGrant: identity.ProjectGrant{WorkspaceID: "w", ProjectID: "p", ClientID: "c"}})
		got, err := sess.Service.Send(t.Context(), protocol.Message{Alias: "direct", MessageID: "m1", Input: json.RawMessage(`{"a":1}`)})
		if err != nil || got.Status != "succeeded" || sched.submitted != 0 {
			t.Fatalf("expected direct routing, got task=%+v err=%v submitted=%d", got, err, sched.submitted)
		}
	})

	t.Run("mixed group picks available outbound first", func(t *testing.T) {
		out := &stubOutbound{avail: map[string]bool{"ag-out": true}}
		sched := &seam3Scheduler{}
		repo := &seam3Repo{route: Route{
			PublicationProjectID: "p", GroupID: "grp-1",
			Publication: protocol.Publication{Alias: "direct", Streaming: true, Timeout: time.Minute},
			Members:     []TargetMember{outMember, directMember},
		}}
		d := Dispatcher{Catalog: seam3Catalog{}, Scheduler: sched, Outbound: out, Allowlist: allowLoopback, Open: func(context.Context, Caller) (Repository, error) { return repo, nil }}
		sess, _ := d.Session(t.Context(), Caller{ProjectGrant: identity.ProjectGrant{WorkspaceID: "w", ProjectID: "p", ClientID: "c"}})
		got, err := sess.Service.Send(t.Context(), protocol.Message{Alias: "direct", MessageID: "m1", Input: json.RawMessage(`{"a":1}`)})
		if err != nil || got.Status != "queued" || sched.submitted != 1 || out.dispatched != 1 {
			t.Fatalf("expected outbound routing, got task=%+v err=%v submitted=%d dispatched=%d", got, err, sched.submitted, out.dispatched)
		}
	})

	t.Run("direct real-time SSE forwarding with receipt and usage", func(t *testing.T) {
		pub, key, _ := ed25519.GenerateKey(nil)
		digest := sha256.Sum256([]byte(`{"z":1}`))
		rcpt := scheduler.Receipt{ReceiptClaims: scheduler.ReceiptClaims{ReceiptID: "r1", TaskID: "local-task-1", AttemptID: "att-1", AgentID: "ag-direct", OutputSHA256: fmt.Sprintf("%x", digest)}}
		rawClaims, _ := json.Marshal(rcpt.ReceiptClaims)
		rcpt.JWS, _ = signing.SignJWS(key, "kid", rawClaims)

		repo := &seam3Repo{
			receipt: &rcpt,
			route: Route{
				PublicationProjectID: "p",
				Publication:          protocol.Publication{Alias: "direct", Streaming: true, Timeout: time.Minute},
				Members:              []TargetMember{directMember}, Remote: directMember.Interface, RemoteMember: &directMember,
			},
		}
		usage := &seam3Usage{}
		d := Dispatcher{Catalog: seam3Catalog{}, Usage: usage, Allowlist: allowLoopback, Open: func(context.Context, Caller) (Repository, error) { return repo, nil }}
		h, err := Handler(func(_ *http.Request, proj string) (Session, error) {
			return d.Session(t.Context(), Caller{ProjectGrant: identity.ProjectGrant{WorkspaceID: "w", ProjectID: proj, ClientID: "c"}})
		}, "https://example.invalid", "kid", key)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		w := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/v1/projects/p/agents/direct/http/v1/message:stream", strings.NewReader(`{"message":{"messageId":"ms","role":"ROLE_USER","parts":[{"text":"hello"}]}}`))
		req.Header.Set("Content-Type", "application/a2a+json")
		req.Header.Set("A2A-Extensions", ReceiptURI)
		h.ServeHTTP(w, req)
		if w.Code != 200 || time.Since(start) > 500*time.Millisecond {
			t.Fatalf("SSE failed or too slow: code=%d dur=%v body=%s", w.Code, time.Since(start), w.Body.String())
		}
		body := w.Body.String()
		if strings.Contains(body, "upstream-stream") || !strings.Contains(body, "local-task-1") || !strings.Contains(body, "TASK_STATE_COMPLETED") || !strings.Contains(body, rcpt.JWS) {
			t.Fatalf("unexpected SSE output: %s", body)
		}
		if err := rcpt.Verify(pub, "kid", []byte(`{"z":1}`)); err != nil || len(usage.calls) != 1 || usage.calls[0].EstimatedCost != "0.02" {
			t.Fatalf("receipt or usage check failed: err=%v usage=%+v", err, usage.calls)
		}
	})
}
