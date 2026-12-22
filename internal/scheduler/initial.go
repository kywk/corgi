package scheduler

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/jackc/pgx/v5"
)

// Admission runs after claiming a new operation key, before inserting the task.
// It must only perform database work using the supplied transaction.
type Admission func(context.Context, pgx.Tx) error

type InitialSubmission struct {
	Admission    Admission
	Task         Task
	MessageID    string
	Input        json.RawMessage
	Requirements map[string]string
}

// Compare caller input before generating a context or applying routing and budget defaults.
func (r InitialSubmission) hash() (string, error) {
	if !json.Valid(r.Input) {
		return "", ErrInvalid
	}
	var input any
	dec := json.NewDecoder(bytes.NewReader(r.Input))
	dec.UseNumber()
	if err := dec.Decode(&input); err != nil {
		return "", ErrInvalid
	}
	fields := []any{"invoke", r.Task.Alias, r.Task.ContextID, input}
	if r.Task.TaskID != "" {
		fields = []any{"resume", r.Task.Alias, r.Task.ContextID, input, r.Task.TaskID}
	}
	content, err := json.Marshal(fields)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(content)
	return hex.EncodeToString(digest[:]), nil
}

// SubmitInitial returns created=true only to the owner of admission and dispatch.
func (e *Engine) SubmitInitial(ctx context.Context, r InitialSubmission) (Task, bool, error) {
	t := r.Task
	if r.MessageID == "" || t.TaskID != "" || t.ParentTaskID != "" {
		return Task{}, false, ErrInvalid
	}
	t.TaskID = rand.Text()
	if t.ContextID == "" {
		t.ContextID = rand.Text()
	}
	if t.PublicationProjectID == "" {
		t.PublicationProjectID = t.ProjectID
	}
	t.Status, t.Version = Submitted, 1
	return e.submitOnce(ctx, r, t)
}

// SubmitSupplement returns applied=true only for the request that resumed the task.
func (e *Engine) SubmitSupplement(ctx context.Context, ref Task, messageID string, input json.RawMessage) (Task, bool, error) {
	if ref.TaskID == "" || messageID == "" || ref.ContextID == "" {
		return Task{}, false, ErrInvalid
	}
	return e.submitOnce(ctx, InitialSubmission{Task: ref, MessageID: messageID, Input: input}, ref)
}

func (e *Engine) submitOnce(ctx context.Context, r InitialSubmission, t Task) (Task, bool, error) {
	digest, err := r.hash()
	if err != nil {
		return Task{}, false, err
	}
	var created bool
	err = e.transaction(ctx, func(tx pgx.Tx) error {
		// The deferred owner FK lets us reserve before writing any task or outbox rows.
		tag, err := tx.Exec(ctx, `INSERT INTO scheduler_task_idempotency
 (workspace_id,project_id,client_id,tenant,idempotency_key,task_id,request_hash,expires_at)
 VALUES ($1,$2,$3,$4,$5,$6,$7,'infinity') ON CONFLICT DO NOTHING`,
			t.WorkspaceID, t.ProjectID, t.ClientID, t.Tenant, r.MessageID, t.TaskID, digest)
		if err != nil {
			return err
		}
		created = tag.RowsAffected() == 1
		if !created {
			t, err = r.replay(ctx, tx, digest)
			return err
		}
		if r.Task.TaskID == "" {
			return r.insert(ctx, tx, t)
		}
		t, err = changeTask(ctx, tx, r.Task, Submitted)
		if err == ErrConflict {
			// A stale version is a state error, distinct from a reused key.
			return ErrTransition
		}
		if err != nil {
			return err
		}
		return message(ctx, tx, t.TaskKey, "user", r.Input)
	})
	if err != nil {
		return Task{}, false, err
	}
	if created {
		e.notify(ctx, t.TaskKey)
	}
	return t, created, nil
}

// A separate READ COMMITTED statement sees the winner after ON CONFLICT waits.
func (r InitialSubmission) replay(ctx context.Context, tx pgx.Tx, digest string) (Task, error) {
	t := r.Task
	task, err := readTask(tx.QueryRow(ctx, `SELECT `+taskFields+`
 FROM scheduler_task_idempotency i JOIN scheduler_tasks t
 USING(workspace_id,project_id,client_id,tenant,task_id)
 WHERE i.workspace_id=$1 AND i.project_id=$2 AND i.client_id=$3 AND i.tenant=$4
 AND i.idempotency_key=$5 AND i.request_hash=$6`,
		t.WorkspaceID, t.ProjectID, t.ClientID, t.Tenant, r.MessageID, digest))
	if err == pgx.ErrNoRows {
		return Task{}, ErrConflict
	}
	return task, err
}

func (r InitialSubmission) insert(ctx context.Context, tx pgx.Tx, t Task) error {
	if r.Admission != nil {
		if err := r.Admission(ctx, tx); err != nil {
			return err
		}
	}
	return insertSubmittedTask(ctx, tx, t, r.Input, r.Requirements)
}
