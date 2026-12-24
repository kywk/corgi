package a2a

import (
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2aclient"
	"github.com/a2aproject/a2a-go/v2/a2acrypto"
	"github.com/whippet/corgi/internal/artifact"
	signing "github.com/whippet/corgi/internal/platform/crypto"
	"github.com/whippet/corgi/internal/platform/httpkit"
	"github.com/whippet/corgi/internal/protocol"
	"github.com/whippet/corgi/internal/scheduler"
)

type service struct {
	protocol.Service
	pause    bool
	received protocol.Message
	config   protocol.PushConfig
}

func (s *service) Discover(_ context.Context, alias string) ([]protocol.Publication, error) {
	if alias != "notes" {
		return nil, protocol.ErrMissing
	}
	return []protocol.Publication{{Alias: alias, Version: "1", Capability: "summary", Streaming: true, Push: true, Cancel: true, Timeout: time.Millisecond}}, nil
}
func snapshot(status string) protocol.Task {
	t := protocol.Task{ID: "job", ContextID: "chat", Status: status}
	if status == "succeeded" {
		t.Artifacts = []artifact.Result{{Ref: artifact.Ref{Artifact: "answer"}, Parts: []artifact.Output{{Info: artifact.Info{Kind: "data"}, Body: []byte(`{"z": 1, "summary": "ok"}`)}}}}
	}
	return t
}
func (s *service) Send(_ context.Context, m protocol.Message) (protocol.Task, error) {
	s.received = m
	return snapshot("queued"), nil
}
func (s *service) Get(_ context.Context, alias, id string, results bool) (protocol.Task, error) {
	if alias != "notes" || id != "job" || !results {
		return protocol.Task{}, fmt.Errorf("internal detail: %w", protocol.ErrMissing)
	}
	return snapshot("succeeded"), nil
}
func (s *service) Watch(ctx context.Context, alias, id string, emit func(protocol.Task) error) error {
	if alias != "notes" || id != "job" {
		return protocol.ErrMissing
	}
	if err := emit(snapshot("running")); err != nil {
		return err
	}
	if s.pause {
		<-ctx.Done()
		return ctx.Err()
	}
	return emit(snapshot("succeeded"))
}
func (s *service) Push(_ context.Context, alias, id, action string, c protocol.PushConfig) ([]protocol.PushConfig, error) {
	if alias != "notes" || id != "job" {
		return nil, protocol.ErrMissing
	}
	switch action {
	case "create":
		s.config = c
	case "get", "delete":
		if c.ID != s.config.ID {
			return nil, protocol.ErrMissing
		}
		if action == "delete" {
			s.config = protocol.PushConfig{}
			return nil, nil
		}
	case "list":
	default:
		return nil, protocol.ErrInvalid
	}
	return []protocol.PushConfig{s.config}, nil
}

type loopback struct{ http.Handler }

func (l loopback) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if r.Body == nil {
		r.Body = http.NoBody
	}
	defer r.Body.Close()
	w := httptest.NewRecorder()
	http.StripPrefix("/external", l.Handler).ServeHTTP(w, r)
	return w.Result(), nil
}
func clients(t *testing.T, s *service) (*a2aclient.Client, *a2aclient.Client) {
	t.Helper()
	const base = "https://example.invalid/external"
	pub, key, _ := ed25519.GenerateKey(nil)
	h, err := Handler(func(*http.Request, string) (Session, error) { return Session{ProjectID: "p", Service: s}, nil }, base, "key", key)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/v1/projects/p/agents/notes/.well-known/agent-card.json", nil))
	var card a2a.AgentCard
	if err := json.Unmarshal(w.Body.Bytes(), &card); err != nil || len(card.SupportedInterfaces) != 2 || !card.Capabilities.PushNotifications || !card.Capabilities.Streaming {
		t.Fatal(w.Body.String(), err)
	}
	v := a2acrypto.NewVerifier(a2acrypto.VerifierConfig{KeyResolver: a2acrypto.KeyResolverFunc(func(context.Context, string) (crypto.PublicKey, error) { return pub, nil })})
	ext := card.Capabilities.Extensions
	if len(ext) != 3 || ext[2].URI != UsageURI || ext[0].URI != ReceiptURI || ext[1].URI != ResourcesURI || len(card.Signatures) != 1 {
		t.Fatal(card)
	}
	if err := v.Verify(t.Context(), w.Body.Bytes(), &card.Signatures[0]); err != nil {
		t.Fatal(err)
	}
	httpClient := &http.Client{Transport: loopback{h}}
	var clients []*a2aclient.Client
	for i, endpoint := range card.SupportedInterfaces {
		if endpoint.URL != base+"/v1/projects/p/agents/notes/"+[]string{"http/v1", "a2a"}[i] || endpoint.ProtocolVersion != "1.0" {
			t.Fatal(endpoint)
		}
		c, err := a2aclient.NewFromEndpoints(t.Context(), []*a2a.AgentInterface{endpoint}, a2aclient.WithRESTTransport(httpClient), a2aclient.WithJSONRPCTransport(httpClient))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Destroy() })
		clients = append(clients, c)
	}
	return clients[0], clients[1]
}

func TestWaitAndLookup(t *testing.T) {
	s := &service{}
	rest, rpc := clients(t, s)
	ctx := t.Context()
	m := a2a.NewMessage(a2a.MessageRoleUser, a2a.NewDataPart(map[string]string{"text": "notes"}))
	m.ContextID = "chat"
	m.TaskID = "job"
	r := &a2a.SendMessageRequest{Message: m}
	result, err := rest.SendMessage(ctx, r)
	if err != nil || len(result.(*a2a.Task).Artifacts) != 1 || s.received.Alias != "notes" || s.received.MessageID != m.ID || s.received.TaskID != "job" || s.received.ContextID != "chat" || string(s.received.Input) != `{"text":"notes"}` {
		t.Fatal(result, s.received, err)
	}
	s.pause = true
	result, err = rpc.SendMessage(ctx, r)
	if err != nil || result.(*a2a.Task).Status.State != a2a.TaskStateWorking {
		t.Fatal(result, err)
	}
	r.Config = &a2a.SendMessageConfig{ReturnImmediately: true}
	result, err = rest.SendMessage(ctx, r)
	if err != nil || result.(*a2a.Task).Status.State != a2a.TaskStateSubmitted {
		t.Fatal(result, err)
	}
	got, err := rpc.GetTask(ctx, &a2a.GetTaskRequest{ID: result.(*a2a.Task).ID})
	if err != nil || got.Status.State != a2a.TaskStateCompleted || len(got.Artifacts) != 1 || got.Artifacts[0].Parts[0].Data().(map[string]any)["summary"] != "ok" {
		t.Fatal(got, err)
	}
	_, err = rpc.GetTask(ctx, &a2a.GetTaskRequest{ID: "other"})
	if !errors.Is(err, a2a.ErrTaskNotFound) || strings.Contains(err.Error(), "internal detail") {
		t.Fatal(err)
	}
}

func TestStreams(t *testing.T) {
	rest, rpc := clients(t, &service{})
	m := a2a.NewMessage(a2a.MessageRoleUser, a2a.NewDataPart(map[string]string{"text": "notes"}))
	for i, events := range []func(func(a2a.Event, error) bool){
		rest.SendStreamingMessage(t.Context(), &a2a.SendMessageRequest{Message: m}),
		rpc.SubscribeToTask(t.Context(), &a2a.SubscribeToTaskRequest{ID: "job"}),
	} {
		var got []string
		for event, err := range events {
			if err != nil {
				t.Fatal(err)
			}
			switch e := event.(type) {
			case *a2a.Task:
				got = append(got, "task")
			case *a2a.TaskArtifactUpdateEvent:
				got = append(got, string(e.Artifact.ID))
			case *a2a.TaskStatusUpdateEvent:
				got = append(got, string(e.Status.State))
			}
		}
		if strings.Join(got, ",") != []string{"task,TASK_STATE_WORKING,answer,TASK_STATE_COMPLETED", "task,answer,TASK_STATE_COMPLETED"}[i] {
			t.Fatal(got)
		}
	}
}

func TestPushAcrossBindings(t *testing.T) {
	s := &service{}
	rest, rpc := clients(t, s)
	ctx := t.Context()
	cfg := &a2a.PushConfig{TaskID: "job", ID: "hook", URL: "https://example.invalid/hook"}
	created, err := rest.CreateTaskPushConfig(ctx, cfg)
	if err != nil || created.ID != "hook" {
		t.Fatal(created, err)
	}
	got, err := rpc.GetTaskPushConfig(ctx, &a2a.GetTaskPushConfigRequest{TaskID: "job", ID: "hook"})
	if err != nil || got.URL != cfg.URL {
		t.Fatal(got, err)
	}
	list, err := rest.ListTaskPushConfigs(ctx, &a2a.ListTaskPushConfigRequest{TaskID: "job"})
	if err != nil || len(list) != 1 || list[0].ID != "hook" {
		t.Fatal(list, err)
	}
	if err := rpc.DeleteTaskPushConfig(ctx, &a2a.DeleteTaskPushConfigRequest{TaskID: "job", ID: "hook"}); err != nil || s.config.ID != "" {
		t.Fatal(err)
	}
}

func (s *service) List(_ context.Context, q protocol.Query) (protocol.Page, error) {
	if q.Alias != "notes" || q.Status != "waiting_auth" || q.ContextID != "chat" || q.Limit != 1 || q.Cursor != "next" {
		return protocol.Page{}, protocol.ErrInvalid
	}
	return protocol.Page{Tasks: []protocol.Task{snapshot(q.Status)}, Total: 2}, nil
}

func (s *service) Cancel(_ context.Context, alias, id string) (protocol.Task, error) {
	if alias != "notes" || id != "job" {
		return protocol.Task{}, protocol.ErrState
	}
	return snapshot("cancelling"), nil
}

func TestListAndCancel(t *testing.T) {
	rest, rpc := clients(t, &service{})
	ctx := t.Context()
	page, err := rest.ListTasks(ctx, &a2a.ListTasksRequest{ContextID: "chat", Status: a2a.TaskStateAuthRequired, PageSize: 1, PageToken: "next"})
	if err != nil || page.TotalSize != 2 || len(page.Tasks) != 1 || page.Tasks[0].Status.State != a2a.TaskStateAuthRequired {
		t.Fatal(page, err)
	}
	pending, err := rpc.CancelTask(ctx, &a2a.CancelTaskRequest{ID: page.Tasks[0].ID})
	if err != nil || pending.Status.State != a2a.TaskStateWorking {
		t.Fatal(pending, err)
	}
	if _, err := rest.CancelTask(ctx, &a2a.CancelTaskRequest{ID: "job"}); err != nil {
		t.Fatal(err)
	}
	if _, err := rest.CancelTask(ctx, &a2a.CancelTaskRequest{ID: "finished"}); !errors.Is(err, a2a.ErrTaskNotCancelable) {
		t.Fatal(err)
	}
}

func TestStopWatching(t *testing.T) {
	h := handler{service: &service{}, alias: "notes"}
	for event, err := range h.SubscribeToTask(t.Context(), &a2a.SubscribeToTaskRequest{ID: "job"}) {
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := event.(*a2a.TaskArtifactUpdateEvent); ok {
			return
		}
	}
	t.Fatal("missing artifact")
}

func (s *service) Resolve(ctx context.Context, q protocol.Target) (protocol.Publication, error) {
	pubs, err := s.Discover(ctx, q.Alias)
	if err != nil {
		return protocol.Publication{}, err
	}
	for _, p := range pubs {
		if q.Alias != "" && p.Alias == q.Alias || q.Tool != "" && p.ToolName == q.Tool {
			return p, nil
		}
	}
	return protocol.Publication{}, protocol.ErrMissing
}

type deadlines struct {
	*httptest.ResponseRecorder
	times []time.Time
}

func (w *deadlines) SetWriteDeadline(d time.Time) error { w.times = append(w.times, d); return nil }
func TestSSEDeadline(t *testing.T) {
	_, key, _ := ed25519.GenerateKey(nil)
	h, err := Handler(func(*http.Request, string) (Session, error) { return Session{ProjectID: "p", Service: &service{}}, nil }, "https://example.invalid", "key", key)
	if err != nil {
		t.Fatal(err)
	}
	w := &deadlines{ResponseRecorder: httptest.NewRecorder()}
	r := httptest.NewRequest("POST", "/v1/projects/p/agents/notes/http/v1/message:stream", strings.NewReader(`{"message":{"messageId":"m","role":"ROLE_USER","parts":[{"data":{"text":"ok"}}]}}`))
	r.Header.Set("Content-Type", "application/a2a+json")
	httpkit.WriteDeadline(75*time.Second, h).ServeHTTP(w, r)
	if len(w.times) != 2 || w.times[0].IsZero() || !w.times[1].IsZero() || !strings.Contains(w.Body.String(), "TASK_STATE_COMPLETED") {
		t.Fatal(w.times, w.Body.String())
	}
}

func TestNegotiatedEvidence(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(nil)
	digest := sha256.Sum256([]byte(`{"summary":"ok","z":1}`))
	receipt := scheduler.Receipt{ReceiptClaims: scheduler.ReceiptClaims{OutputSHA256: fmt.Sprintf("%x", digest), TaskID: "job", AttemptID: "run"}}
	raw, _ := json.Marshal(receipt.ReceiptClaims)
	receipt.JWS, _ = signing.SignJWS(key, "key", raw)
	evidence := func(context.Context, protocol.Task) (*scheduler.Receipt, *Resources, error) {
		return &receipt, &Resources{Skills: []Revision{{ResourceID: "notes", Revision: 3}}}, nil
	}
	h, err := Handler(func(*http.Request, string) (Session, error) {
		return Session{ProjectID: "p", Service: &service{}, Evidence: evidence}, nil
	}, "https://example.invalid", "key", key)
	if err != nil {
		t.Fatal(err)
	}
	for _, header := range []string{"", ResourcesURI, ReceiptURI + ", " + ResourcesURI} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/v1/projects/p/agents/notes/http/v1/tasks/job", nil)
		r.Header.Set("A2A-Extensions", header)
		h.ServeHTTP(w, r)
		var result struct {
			Metadata  map[string]json.RawMessage
			Artifacts []struct {
				Parts []struct{ Data json.RawMessage }
			}
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil {
			t.Fatal(w.Body.String())
		}
		if strings.Contains(header, ReceiptURI) {
			var got scheduler.Receipt
			if json.Unmarshal(result.Metadata[ReceiptURI], &got) != nil {
				t.Fatal(w.Body.String())
			}
			if err := got.Verify(pub, "key", result.Artifacts[0].Parts[0].Data); err != nil {
				t.Fatal(err, w.Body.String())
			}
			payload, err := signing.VerifyJWS(pub, "key", got.JWS)
			if err != nil || string(payload) != string(raw) {
				t.Fatal(err)
			}
		} else if result.Metadata[ReceiptURI] != nil {
			t.Fatal("unsolicited receipt")
		}
		if header != "" {
			var snapshot Resources
			if json.Unmarshal(result.Metadata[ResourcesURI], &snapshot) != nil || len(snapshot.Skills) != 1 || snapshot.Skills[0].Revision != 3 {
				t.Fatal(w.Body.String())
			}
		} else if len(result.Metadata) > 0 {
			t.Fatal("unsolicited metadata")
		}
	}
}
