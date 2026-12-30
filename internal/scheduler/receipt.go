package scheduler

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/platform/crypto"
)

const ReceiptURI = "https://corgi.internal/ext/receipt/v1"

type ReceiptClaims struct {
	ReceiptID    string    `json:"receiptId"`
	TaskID       string    `json:"taskId"`
	AttemptID    string    `json:"attemptId"`
	AgentID      string    `json:"agentId"`
	OutputSHA256 string    `json:"outputSha256"`
	IssuedAt     time.Time `json:"issuedAt"`
}
type Receipt struct {
	ReceiptClaims
	JWS string `json:"jws"`
}

func (e *Engine) sign(a Attempt, parts []byte, now time.Time) (Receipt, error) {
	digest := sha256.Sum256(parts)
	claims := ReceiptClaims{rand.Text(), a.TaskID, a.AttemptID, a.AgentID, hex.EncodeToString(digest[:]), now.UTC().Truncate(time.Microsecond)}
	b, err := json.Marshal(claims)
	if err != nil {
		return Receipt{}, err
	}
	token, err := crypto.SignJWS(e.Key, e.KeyID, b)
	if err != nil {
		return Receipt{}, err
	}
	return Receipt{claims, token}, nil
}

func (r Receipt) Verify(key ed25519.PublicKey, kid string, parts []byte) error {
	payload, err := crypto.VerifyJWS(key, kid, r.JWS)
	if err != nil {
		return err
	}
	var signed ReceiptClaims
	digest := sha256.Sum256(parts)
	if json.Unmarshal(payload, &signed) != nil || signed != r.ReceiptClaims || signed.OutputSHA256 != hex.EncodeToString(digest[:]) {
		return crypto.ErrInvalidJWS
	}
	return nil
}

// CanonicalOutput sorts object keys recursively without rounding large integers.
func CanonicalOutput(parts json.RawMessage) (json.RawMessage, error) {
	var value any
	dec := json.NewDecoder(bytes.NewReader(parts))
	dec.UseNumber()
	if !json.Valid(parts) || dec.Decode(&value) != nil {
		return nil, ErrInvalid
	}
	return json.Marshal(value)
}

// PauseForInput closes the active attempt and transitions the task to input-required.
func (e *Engine) PauseForInput(ctx context.Context, agent AgentKey, attemptID string, version int64, parts json.RawMessage) (Task, error) {
	t, _, err := e.FinishAttempt(ctx, agent, attemptID, version, InputRequired, parts)
	return t, err
}

// FinishAttempt resolves ownership from the authenticated agent, never the body.
// Finish rechecks the lease and task version inside the write transaction.
func (e *Engine) FinishAttempt(ctx context.Context, agent AgentKey, id string, version int64, to Status, output json.RawMessage) (Task, *Receipt, error) {
	a, err := e.ownedAttempt(ctx, agent, id, version)
	if err != nil {
		return Task{}, nil, err
	}
	return e.Finish(ctx, a, to, output)
}

// Completion is the final result of an attempt.
type Completion struct {
	AttemptID string
	Version   int64
	Output    json.RawMessage
	// Record, when set, writes what must become visible together with the
	// completed state. It cannot refuse the completion.
	Record func(context.Context, pgx.Tx)
}

// CompleteAttempt is FinishAttempt for completed output.
func (e *Engine) CompleteAttempt(ctx context.Context, agent AgentKey, c Completion) (Task, *Receipt, error) {
	a, err := e.ownedAttempt(ctx, agent, c.AttemptID, c.Version)
	if err != nil {
		return Task{}, nil, err
	}
	return e.finish(ctx, a, Completed, c.Output, agentResult(Completed, "agent"), c.Record)
}

func (e *Engine) ownedAttempt(ctx context.Context, agent AgentKey, id string, version int64) (Attempt, error) {
	var a Attempt
	a.WorkspaceID, a.AgentID, a.AttemptID, a.Version = agent.WorkspaceID, agent.AgentID, id, version
	err := e.DB.QueryRow(ctx, `SELECT project_id,task_id FROM scheduler_task_attempts
 WHERE workspace_id=$1 AND publication_project_id=$2 AND agent_id=$3 AND attempt_id=$4 AND finished_at IS NULL`,
		agent.WorkspaceID, agent.ProjectID, agent.AgentID, id).Scan(&a.ProjectID, &a.TaskID)
	if err == pgx.ErrNoRows {
		err = ErrConflict
	}
	return a, err
}

// Finish accepts completed output or an agent message for input-required,
// failed, canceled or rejected. The digest covers the canonical artifact JSON.
func (e *Engine) Finish(ctx context.Context, a Attempt, to Status, parts json.RawMessage) (Task, *Receipt, error) {
	return e.finish(ctx, a, to, parts, agentResult(to, "agent"), nil)
}

// FailDispatch closes a direct call without attributing transport errors to the Agent.
func (e *Engine) FailDispatch(ctx context.Context, a Attempt) error {
	_, _, err := e.finish(ctx, a, Failed, json.RawMessage(`{}`), observation{"terminal", "delivery_failed", "gateway", "direct"}, nil)
	return err
}

func (e *Engine) finish(ctx context.Context, a Attempt, to Status, parts json.RawMessage, result observation, record func(context.Context, pgx.Tx)) (Task, *Receipt, error) {
	if !slices.Contains([]Status{Completed, InputRequired, Failed, Canceled, Rejected}, to) {
		return Task{}, nil, ErrTransition
	}
	if !json.Valid(parts) {
		return Task{}, nil, ErrInvalid
	}
	var t Task
	var receipt *Receipt
	err := e.transaction(ctx, func(tx pgx.Tx) error {
		var err error
		t, err = readTask(tx.QueryRow(ctx, `SELECT `+taskFields+` FROM scheduler_tasks t
 WHERE workspace_id=$1 AND project_id=$2 AND task_id=$3 FOR UPDATE`, a.WorkspaceID, a.ProjectID, a.TaskID))
		if err != nil {
			return err
		}
		if t.Status != Working {
			return ErrConflict
		}
		if err = advance(ctx, tx, &t, a.Version, to); err != nil {
			return err
		}
		finished, err := e.closeAttempt(ctx, tx, a, &parts)
		if err != nil {
			return err
		}
		if err = result.write(ctx, tx, t.TaskKey, a.AttemptID); err != nil {
			return err
		}
		if to != Completed {
			return message(ctx, tx, t.TaskKey, "agent", parts)
		}
		r, err := e.recordCompletion(ctx, tx, t, a, parts, finished)
		if err != nil {
			return err
		}
		receipt = &r
		if record != nil {
			record(ctx, tx)
		}
		return nil
	})
	if err != nil {
		return Task{}, nil, err
	}
	return t, receipt, nil
}

// closeAttempt refuses an attempt whose lease or task deadline has passed. It
// replaces parts with PostgreSQL's normalized form.
func (e *Engine) closeAttempt(ctx context.Context, tx pgx.Tx, a Attempt, parts *json.RawMessage) (time.Time, error) {
	var finished time.Time
	err := tx.QueryRow(ctx, `UPDATE scheduler_task_attempts a SET finished_at=clock_timestamp()
 FROM scheduler_tasks t WHERE a.workspace_id=$1 AND a.project_id=$2 AND a.task_id=$3
 AND a.attempt_id=$4 AND a.agent_id=$5 AND a.finished_at IS NULL AND a.lease_expires_at>clock_timestamp()
 AND (t.workspace_id,t.project_id,t.task_id)=(a.workspace_id,a.project_id,a.task_id) AND t.created_at>clock_timestamp()-$6::bigint * interval '1 microsecond'
 RETURNING a.finished_at, $7::jsonb`, a.WorkspaceID, a.ProjectID, a.TaskID, a.AttemptID, a.AgentID, e.TaskTimeout.Microseconds(), *parts).Scan(&finished, parts)
	if err == pgx.ErrNoRows {
		err = ErrConflict
	}
	return finished, err
}

func (e *Engine) recordCompletion(ctx context.Context, tx pgx.Tx, t Task, a Attempt, parts json.RawMessage, finished time.Time) (Receipt, error) {
	// PostgreSQL also normalizes numeric literals (e.g. exponent notation).
	canon, err := CanonicalOutput(parts)
	if err != nil {
		return Receipt{}, err
	}
	r, err := e.sign(a, canon, finished)
	if err != nil {
		return Receipt{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO scheduler_task_artifacts(workspace_id,project_id,task_id,artifact_id,parts,sha256)
 VALUES ($1,$2,$3,$4,$5,$6)`, t.WorkspaceID, t.ProjectID, t.TaskID, rand.Text(), canon, r.OutputSHA256); err != nil {
		return Receipt{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO scheduler_execution_receipts
 (receipt_id,workspace_id,project_id,task_id,attempt_id,agent_id,output_sha256,issued_at,jws)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, r.ReceiptID, t.WorkspaceID, t.ProjectID, r.TaskID, r.AttemptID, r.AgentID, r.OutputSHA256, r.IssuedAt, r.JWS)
	return r, err
}
