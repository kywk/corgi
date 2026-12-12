package gateway

import (
	"encoding/json"
	"errors"
)

func (f fixture) service(token string) principal {
	f.t.Helper()
	var a principal
	err := f.app.evaluationTx(f.t.Context(), func(op *operation) error {
		var err error
		a, err = op.resolveConsumer(token)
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
	var id string
	err := f.app.evaluationTx(f.t.Context(), func(op *operation) error {
		a, err := op.resolveConsumer(token)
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
	var id string
	err := f.app.evaluationTx(f.t.Context(), func(op *operation) error {
		a, err := op.resolveConsumer(token)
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
