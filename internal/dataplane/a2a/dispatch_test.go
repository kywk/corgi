package a2a

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/whippet/corgi/internal/billing"
	"github.com/whippet/corgi/internal/catalog"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/protocol"
	"github.com/whippet/corgi/internal/scheduler"
)

type fixture struct {
	Repository
	Scheduler
	Billing
	gate                            string
	deny, admitted, rejected, awake bool
}

func (f *fixture) Lookup(_ context.Context, q protocol.Target) (Route, error) {
	if q.Action != "invoke" {
		return Route{}, protocol.ErrDenied
	}
	return Route{Publication: protocol.Publication{Alias: "notes", Timeout: time.Minute}, Revision: 2, Amount: "1", Currency: "USD"}, nil
}
func (f *fixture) ListAvailableAgents(_ context.Context, a catalog.Access, project, base string) ([]catalog.AvailableAgent, string, error) {
	if project != "p" || !a.Projects["p"] || a.WorkspaceID != "w" {
		return nil, "", protocol.ErrDenied
	}
	return []catalog.AvailableAgent{{Alias: "notes", Status: "available"}}, "", nil
}
func (f *fixture) Submit(_ context.Context, t scheduler.Task, _ json.RawMessage, req map[string]string) (scheduler.Task, error) {
	f.gate = req[BudgetGate]
	if f.gate == "" || t.ProjectID != "p" || t.ClientID != "client" || t.Revision != 2 {
		return t, protocol.ErrInvalid
	}
	t.TaskID = "job"
	t.Status = scheduler.Submitted
	return t, nil
}
func (f *fixture) Reserve(_ context.Context, t billing.Task, key, amount, currency string, expires time.Time) (billing.Reservation, error) {
	if f.deny || t.TaskID != "job" || key != "key" {
		return billing.Reservation{}, protocol.ErrDenied
	}
	return billing.Reservation{Task: t, ID: "reservation"}, nil
}
func (f *fixture) Admit(_ context.Context, r billing.Reservation, gate string) error {
	f.admitted = gate == f.gate && r.ID == "reservation"
	return nil
}
func (f *fixture) WakeOne(context.Context, scheduler.TaskKey) error { f.awake = f.admitted; return nil }
func (f *fixture) Reject(context.Context, scheduler.Task) (scheduler.Task, error) {
	f.rejected = true
	return scheduler.Task{}, nil
}

func TestBudgetAdmission(t *testing.T) {
	for _, deny := range []bool{true, false} {
		f := &fixture{deny: deny}
		d := Dispatcher{Scheduler: f, Billing: f, Catalog: f, Open: func(context.Context, Caller) (Repository, error) { return f, nil }}
		session, err := d.Session(t.Context(), Caller{ProjectGrant: identity.ProjectGrant{WorkspaceID: "w", ProjectID: "p", ClientID: "client"}, KeyID: "key"})
		if err != nil {
			t.Fatal(err)
		}
		task, err := session.Service.Send(t.Context(), protocol.Message{Alias: "notes", MessageID: "m", Input: json.RawMessage(`{}`)})
		if deny {
			if !errors.Is(err, protocol.ErrDenied) || !f.rejected || f.admitted || f.awake {
				t.Fatal(task, err)
			}
		} else if err != nil || task.ID != "job" || !f.awake || f.rejected {
			t.Fatal(task, err)
		}
	}
}

type stubSubscriber struct {
	ch chan struct{}
}

func (s stubSubscriber) SubscribeTaskEvents(context.Context, string) (<-chan struct{}, func(), error) {
	return s.ch, func() {}, nil
}

func TestRateLimit429AndMultimodalCard(t *testing.T) {
	_, key, _ := ed25519.GenerateKey(nil)
	repo := &seam3Repo{route: Route{Publication: protocol.Publication{Alias: "direct", Streaming: true, Timeout: time.Minute}}}
	d := Dispatcher{
		Catalog:     seam3Catalog{},
		RateLimiter: stubRateLimiter{err: &RateLimitError{Reason: "project rate limit exceeded", RetryAfter: 3}},
		Open:        func(context.Context, Caller) (Repository, error) { return repo, nil },
	}
	h, err := Handler(func(_ *http.Request, proj string) (Session, error) {
		return d.Session(t.Context(), Caller{ProjectGrant: identity.ProjectGrant{WorkspaceID: "w", ProjectID: proj, ClientID: "c"}, KeyID: "k"})
	}, "https://example.invalid", "kid", key)
	if err != nil {
		t.Fatal(err)
	}

	cw := httptest.NewRecorder()
	h.ServeHTTP(cw, httptest.NewRequest("GET", "/v1/projects/p/agents/direct/.well-known/agent-card.json", nil))
	var card a2a.AgentCard
	if cw.Code != 200 || json.Unmarshal(cw.Body.Bytes(), &card) != nil || len(card.DefaultInputModes) != 3 || len(card.DefaultOutputModes) != 3 {
		t.Fatalf("unexpected card: %d %s", cw.Code, cw.Body.String())
	}

	for _, tc := range []struct {
		path, ct, body string
	}{
		{"/v1/projects/p/agents/direct/http/v1/message:send", "application/a2a+json", `{"message":{"messageId":"m1","role":"ROLE_USER","parts":[{"text":"hi"}]}}`},
		{"/v1/projects/p/agents/direct/http/v1/message:stream", "application/a2a+json", `{"message":{"messageId":"m2","role":"ROLE_USER","parts":[{"text":"hi"}]}}`},
		{"/v1/projects/p/agents/direct/a2a", "application/json", `{"jsonrpc":"2.0","id":"1","method":"SendMessage","params":{"message":{"messageId":"m3","role":"ROLE_USER","parts":[{"text":"hi"}]}}}`},
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("POST", tc.path, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", tc.ct)
		h.ServeHTTP(w, req)
		if w.Code != http.StatusTooManyRequests || w.Header().Get("Content-Type") != "application/problem+json" || w.Header().Get("Retry-After") != "3" {
			t.Fatalf("%s: got status=%d ct=%q retry=%q body=%s", tc.path, w.Code, w.Header().Get("Content-Type"), w.Header().Get("Retry-After"), w.Body.String())
		}
	}
}

func TestWatchTaskEventSubscriberImmediateWake(t *testing.T) {
	repo := &seam3Repo{
		route: Route{Publication: protocol.Publication{Alias: "direct", Streaming: true, Timeout: time.Minute}},
		tasks: map[string]protocol.Task{"t-1": {ID: "t-1", Alias: "direct", Status: "running", Version: 1}},
	}
	sub := stubSubscriber{ch: make(chan struct{}, 1)}
	d := Dispatcher{Catalog: seam3Catalog{}, Events: sub, Open: func(context.Context, Caller) (Repository, error) { return repo, nil }}
	sess, _ := d.Session(t.Context(), Caller{ProjectGrant: identity.ProjectGrant{WorkspaceID: "w", ProjectID: "p", ClientID: "c"}})
	var seen atomic.Int32
	go func() {
		time.Sleep(20 * time.Millisecond)
		repo.SetTask(protocol.Task{ID: "t-1", Alias: "direct", Status: "succeeded", Version: 2})
		sub.ch <- struct{}{}
	}()
	start := time.Now()
	if err := sess.Service.Watch(t.Context(), "direct", "t-1", func(protocol.Task) error {
		seen.Add(1)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if seen.Load() != 2 || time.Since(start) > 400*time.Millisecond {
		t.Fatalf("expected immediate wakeup, seen=%d dur=%v", seen.Load(), time.Since(start))
	}
}
