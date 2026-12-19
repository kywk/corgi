package a2a

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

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
