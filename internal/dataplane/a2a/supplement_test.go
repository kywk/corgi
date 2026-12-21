package a2a

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/protocol"
	"github.com/whippet/corgi/internal/scheduler"
)

type supplementFixture struct {
	fixture
	applied bool
}

func (f *supplementFixture) Lookup(_ context.Context, q protocol.Target) (Route, error) {
	if q.Action != "resume" || q.TaskID != "job" {
		return Route{}, protocol.ErrDenied
	}
	return Route{Publication: protocol.Publication{Alias: "notes"}}, nil
}

func (f *supplementFixture) Get(_ context.Context, alias, id string, _ bool) (protocol.Task, error) {
	status := "waiting_input"
	if f.applied {
		status = "cancelled"
	}
	return protocol.Task{ID: id, Alias: alias, ContextID: "ctx", Status: status}, nil
}

func (f *supplementFixture) SubmitSupplement(_ context.Context, ref scheduler.Task, key string, input json.RawMessage) (scheduler.Task, bool, error) {
	if key != "more" || ref.ContextID != "ctx" || ref.TaskID != "job" {
		return scheduler.Task{}, false, scheduler.ErrInvalid
	}
	if string(input) != "{}" {
		return scheduler.Task{}, false, scheduler.ErrConflict
	}
	first := !f.applied
	f.applied = true
	ref.Status = scheduler.Submitted
	return ref, first, nil
}

func TestSupplementDispatch(t *testing.T) {
	f := &supplementFixture{}
	d := Dispatcher{Scheduler: f, Catalog: f, Open: func(context.Context, Caller) (Repository, error) { return f, nil }}
	sess, err := d.Session(t.Context(), Caller{ProjectGrant: identity.ProjectGrant{WorkspaceID: "w", ProjectID: "p", ClientID: "client"}})
	if err != nil {
		t.Fatal(err)
	}
	m := protocol.Message{Alias: "notes", TaskID: "job", ContextID: "ctx", MessageID: "more", Input: json.RawMessage(`{}`)}
	for _, want := range []string{"queued", "cancelled"} {
		got, err := sess.Service.Send(t.Context(), m)
		if err != nil || got.ID != "job" || got.Status != want || f.wakes != 1 {
			t.Fatal(got, err, f.wakes)
		}
	}
	m.Input = json.RawMessage(`{"changed":true}`)
	_, err = sess.Service.Send(t.Context(), m)
	var conflict *protocol.TargetError
	if !errors.As(err, &conflict) || conflict.Reason != "idempotency_conflict" || f.wakes != 1 {
		t.Fatal(err, f.wakes)
	}
}
