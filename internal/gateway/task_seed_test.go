package gateway

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
)

// Token-only task seeds require exactly one project grant. A scalar subquery
// rejects ambiguous credentials instead of picking a project by row order.
func fixtureConsumer(op *operation, token string) (principal, error) {
	var project string
	err := op.row(`SELECT (SELECT c.project_id FROM gateway_consumers c
 WHERE c.workspace_id=k.workspace_id AND c.lineage_id=k.lineage_id)
 FROM gateway_keys k WHERE k.token_hash=$1`, tokenHash(token)).Scan(&project)
	if err != nil {
		return principal{}, err
	}
	op.request = httptest.NewRequest("POST", "/v1/projects/"+project, nil)
	op.request.SetPathValue("project", project)
	return op.resolveConsumer(token)
}

func (f fixture) service(token string) principal {
	f.t.Helper()
	var a principal
	err := f.app.evaluationTx(f.t.Context(), func(op *operation) error {
		var err error
		a, err = fixtureConsumer(op, token)
		return err
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return a
}

// Scheduling fixtures start at persistence, without a consumer protocol.
func (f fixture) seedTask(token string, snapshot CompanyAgentSnapshot, key string) string {
	f.t.Helper()
	return f.seedTaskInput(token, snapshot, key, json.RawMessage(`{"text":"synthetic-task"}`))
}

func (f fixture) seedTaskInput(token string, snapshot CompanyAgentSnapshot, key string, input json.RawMessage) string {
	f.t.Helper()
	snapshot = prepareSeedAgent(f.t, f.app, f.service(token), snapshot)
	var id string
	err := f.app.evaluationTx(f.t.Context(), func(op *operation) error {
		a, err := fixtureConsumer(op, token)
		if err != nil {
			return err
		}
		op.actor = a
		id, err = insertFixtureTask(op, snapshot, key, input)
		return err
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return id
}

func (f fixture) cancelSeed(id string) {
	f.t.Helper()
	err := f.app.evaluationTx(f.t.Context(), func(op *operation) error {
		task, err := op.task(id)
		if err != nil {
			return err
		}
		_, err = op.cancel(task.Task)
		return err
	})
	if err != nil {
		f.t.Fatal(err)
	}
}

func (f fixture) resumeSeed(id, answer string) {
	f.t.Helper()
	input, err := json.Marshal(answer)
	if err != nil {
		f.t.Fatal(err)
	}
	var resumed string
	err = f.app.db.QueryRow(`UPDATE gateway_tasks SET status='queued', reason_code='', prior_result_ref=result_ref,
 result_ref='', resume_input=$2, queue_order=nextval('gateway_queue_order'), updated_at=clock_timestamp(),
 queue_observed_at=NULL,queue_observed_reason=NULL WHERE id=$1 AND status='waiting_input' RETURNING id`, id, []byte(input)).Scan(&resumed)
	if err != nil {
		f.t.Fatal(err)
	}
}

func (f fixture) invoke(token string, m invocationMessage, want *apiError) string {
	f.t.Helper()
	// Single-send node fixtures need one approval. Continuations resolve the original task pin.
	if want == nil && m.Action == "send" && m.Binding == (reviewPin{}) && m.Name == "" {
		m = f.approveResourceMessage(token, m)
	}
	var id string
	err := f.app.evaluationTx(f.t.Context(), func(op *operation) error {
		a, err := fixtureConsumer(op, token)
		if err != nil {
			return err
		}
		op.actor = a
		id, err = op.invokePublished(m)
		return err
	})
	var fault *apiError
	if want == nil && err != nil || want != nil && (!errors.As(err, &fault) || fault.Code != want.Code || fault.status != want.status) {
		f.t.Fatalf("invoke %s: got %v, want %v", m.MessageID, err, want)
	}
	return id
}
