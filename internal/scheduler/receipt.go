package scheduler

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/platform/crypto"
)

const ReceiptURI = "https://corgi.internal/ext/receipt/v1"

type ReceiptClaims struct {
	ReceiptID    string    `json:"receiptId"`
	TaskID       string    `json:"taskId"`
	AttemptID    string    `json:"attemptId"`
	NodeID       string    `json:"nodeId"`
	OutputSHA256 string    `json:"outputSha256"`
	IssuedAt     time.Time `json:"issuedAt"`
}
type Receipt struct {
	ReceiptClaims
	JWS string `json:"jws"`
}

func (e *Engine) sign(a Attempt, parts []byte, now time.Time) (Receipt, error) {
	digest := sha256.Sum256(parts)
	claims := ReceiptClaims{rand.Text(), a.TaskID, a.AttemptID, a.NodeID, hex.EncodeToString(digest[:]), now.UTC().Truncate(time.Microsecond)}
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

// Finish accepts completed output or an agent message for input-required,
// failed or rejected. The digest covers the exact submitted JSON bytes.
func (e *Engine) Finish(ctx context.Context, a Attempt, to Status, parts json.RawMessage) (Task, *Receipt, error) {
	if to != Completed && to != InputRequired && to != Failed && to != Rejected {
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
		var finished time.Time
		err = tx.QueryRow(ctx, `UPDATE scheduler_task_attempts a SET finished_at=clock_timestamp()
 FROM scheduler_tasks t WHERE a.workspace_id=$1 AND a.project_id=$2 AND a.task_id=$3
 AND a.attempt_id=$4 AND a.node_id=$5 AND a.finished_at IS NULL AND a.lease_expires_at>clock_timestamp()
 AND t.task_id=a.task_id AND t.created_at>clock_timestamp()-$6::bigint * interval '1 microsecond'
 RETURNING a.finished_at`, a.WorkspaceID, a.ProjectID, a.TaskID, a.AttemptID, a.NodeID, e.TaskTimeout.Microseconds()).Scan(&finished)
		if err == pgx.ErrNoRows {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		if to != Completed {
			return message(ctx, tx, t.TaskKey, "agent", parts)
		}
		r, err := e.sign(a, parts, finished)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO scheduler_task_artifacts(workspace_id,project_id,task_id,artifact_id,parts,sha256)
 VALUES ($1,$2,$3,$4,$5,$6)`, t.WorkspaceID, t.ProjectID, t.TaskID, rand.Text(), parts, r.OutputSHA256)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO scheduler_execution_receipts
 (receipt_id,workspace_id,project_id,task_id,attempt_id,node_id,output_sha256,issued_at,jws)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, r.ReceiptID, t.WorkspaceID, t.ProjectID, r.TaskID, r.AttemptID, r.NodeID, r.OutputSHA256, r.IssuedAt, r.JWS)
		receipt = &r
		return err
	})
	if err != nil {
		return Task{}, nil, err
	}
	return t, receipt, nil
}
