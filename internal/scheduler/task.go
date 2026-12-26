// Package scheduler operates on authenticated, project-scoped requests.
package scheduler

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/whippet/corgi/internal/events"
	"github.com/whippet/corgi/internal/mount"
	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/platform/redis"
)

type Engine struct {
	DB          *pgxpool.Pool
	Sessions    redis.Sessions
	Key         ed25519.PrivateKey
	KeyID       string
	TaskTimeout time.Duration
	// Mounts returns the resources that the Agent must receive for this task. It
	// runs in the transaction that starts the attempt and may refuse the start.
	Mounts func(context.Context, pgx.Tx, Execution) ([]mount.Resource, error)
}

var (
	ErrConflict   = errors.New("task version or lease conflict")
	ErrTransition = errors.New("invalid task transition")
	ErrInvalid    = errors.New("invalid scheduler parameters")
)

type Status string

const (
	Submitted     Status = "submitted"
	Working       Status = "working"
	InputRequired Status = "input-required"
	Completed     Status = "completed"
	Failed        Status = "failed"
	Canceled      Status = "canceled"
	Rejected      Status = "rejected"
)

func allowed(from, to Status) bool {
	switch from {
	case Submitted:
		return to == Working || to == Canceled || to == Rejected || to == Failed
	case Working:
		return to == Submitted || to == InputRequired || to == Completed || to == Failed || to == Canceled || to == Rejected
	case InputRequired:
		return to == Submitted || to == Canceled || to == Failed
	}
	return false
}

type TaskKey struct{ WorkspaceID, ProjectID, TaskID string }
type Task struct {
	CancelTarget         *CancelTarget `json:"-"`
	PublicationProjectID string
	ParentTaskID         string
	TaskKey
	ClientID, Tenant, ContextID, Alias string
	Revision, Version                  int64
	Status                             Status
}
type Attempt struct {
	Task
	AttemptID, AgentID string
	LeaseExpiresAt     time.Time
	Input              json.RawMessage
	Mounts             []mount.Resource
}

// WakeOne is a minimal stub in Wave 0/1; Wave 2 wires Outbound Hub wakeups.
func (e *Engine) WakeOne(context.Context, TaskKey) error { return nil }

func (e *Engine) notify(ctx context.Context, k TaskKey) {
	_ = e.WakeOne(ctx, k)
}

// StartAttempt transitions a submitted task to working and records an attempt lease.
func (e *Engine) StartAttempt(ctx context.Context, k TaskKey, pubProjectID, agentID string, lease time.Duration) (Attempt, error) {
	if lease < time.Second || lease > 600*time.Second || agentID == "" {
		return Attempt{}, ErrInvalid
	}
	if pubProjectID == "" {
		pubProjectID = k.ProjectID
	}
	var a Attempt
	err := e.transaction(ctx, func(tx pgx.Tx) error {
		return e.startAttempt(ctx, tx, k, pubProjectID, agentID, lease, &a)
	})
	if err != nil {
		return Attempt{}, err
	}
	return a, nil
}

func (e *Engine) startAttempt(ctx context.Context, tx pgx.Tx, k TaskKey, pubProjectID, agentID string, lease time.Duration, a *Attempt) error {
	var err error
	a.Task, err = readTask(tx.QueryRow(ctx, `SELECT `+taskFields+` FROM scheduler_tasks t
 WHERE t.workspace_id=$1 AND t.project_id=$2 AND t.task_id=$3 AND t.status='submitted'
 AND t.created_at > clock_timestamp()-$4::bigint * interval '1 microsecond'
 FOR UPDATE OF t SKIP LOCKED`, k.WorkspaceID, k.ProjectID, k.TaskID, e.TaskTimeout.Microseconds()))
	if err != nil {
		return err
	}
	if err = tx.QueryRow(ctx, `SELECT parts FROM scheduler_task_messages
 WHERE workspace_id=$1 AND project_id=$2 AND task_id=$3 AND role='user'
 ORDER BY created_at DESC,message_id DESC LIMIT 1`, a.WorkspaceID, a.ProjectID, a.TaskID).Scan(&a.Input); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrInvalid
		}
		return err
	}
	if err = advance(ctx, tx, &a.Task, a.Version, Working); err != nil {
		return err
	}
	if pubProjectID == "" {
		pubProjectID = a.PublicationProjectID
	}
	a.AttemptID, a.AgentID = rand.Text(), agentID
	err = tx.QueryRow(ctx, `INSERT INTO scheduler_task_attempts
 (workspace_id,project_id,task_id,attempt_id,agent_id,publication_project_id,lease_expires_at,created_at)
 VALUES ($1,$2,$3,$4,$5,$7,clock_timestamp()+$6::bigint * interval '1 microsecond',clock_timestamp()) RETURNING lease_expires_at`,
		a.WorkspaceID, a.ProjectID, a.TaskID, a.AttemptID, agentID, lease.Microseconds(), pubProjectID).Scan(&a.LeaseExpiresAt)
	if err != nil {
		return err
	}
	err = (observation{"dispatched", "assigned", "none", "scheduler"}).write(ctx, tx, k, a.AttemptID)
	if err != nil || e.Mounts == nil {
		return err
	}
	run := Execution{TaskKey: a.TaskKey, PublicationProjectID: pubProjectID, Alias: a.Alias, Revision: a.Revision, AgentID: agentID, AttemptID: a.AttemptID}
	if a.Mounts, err = e.Mounts(ctx, tx, run); err != nil {
		return err
	}
	return RecordMounts(ctx, tx, run, a.Mounts)
}

func (e *Engine) transaction(ctx context.Context, fn func(pgx.Tx) error) error {
	if e.TaskTimeout < time.Microsecond {
		return ErrInvalid
	}
	return database.WithTx(ctx, e.DB, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, fn)
}

func message(ctx context.Context, tx pgx.Tx, k TaskKey, role string, parts json.RawMessage) error {
	if !json.Valid(parts) {
		return ErrInvalid
	}
	_, err := tx.Exec(ctx, `INSERT INTO scheduler_task_messages
 (workspace_id,project_id,task_id,message_id,role,parts) VALUES ($1,$2,$3,$4,$5,$6)`, k.WorkspaceID, k.ProjectID, k.TaskID, rand.Text(), role, parts)
	return err
}

func (e *Engine) Submit(ctx context.Context, t Task, parts json.RawMessage, requirements map[string]string) (Task, error) {
	if t.TaskID == "" {
		t.TaskID = rand.Text()
	}
	if t.ParentTaskID == t.TaskID {
		return Task{}, ErrInvalid
	}
	if t.PublicationProjectID == "" {
		t.PublicationProjectID = t.ProjectID
	}
	t.Status, t.Version = Submitted, 1
	err := e.transaction(ctx, func(tx pgx.Tx) error {
		return insertSubmittedTask(ctx, tx, t, parts, requirements)
	})
	if err != nil {
		return Task{}, err
	}
	e.notify(ctx, t.TaskKey)
	return t, nil
}

func insertSubmittedTask(ctx context.Context, tx pgx.Tx, t Task, parts json.RawMessage, requirements map[string]string) error {
	if _, err := tx.Exec(ctx, `INSERT INTO scheduler_contexts(workspace_id,project_id,client_id,tenant,context_id)
 VALUES ($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, t.WorkspaceID, t.ProjectID, t.ClientID, t.Tenant, t.ContextID); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO scheduler_tasks(workspace_id,project_id,task_id,parent_task_id,client_id,tenant,context_id,alias,revision,publication_project_id)
 SELECT $1,$2,$3,nullif($10,''),$4,$5,$6,$7,$8,$9 FROM catalog_projects WHERE workspace_id=$1 AND project_id=$2 AND $9 IN (project_id,parent_project_id)`,
		t.WorkspaceID, t.ProjectID, t.TaskID, t.ClientID, t.Tenant, t.ContextID, t.Alias, t.Revision, t.PublicationProjectID, t.ParentTaskID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrInvalid
	}
	for cap, value := range requirements {
		if _, err = tx.Exec(ctx, `INSERT INTO scheduler_task_requirements(workspace_id,project_id,task_id,capability,value)
 VALUES ($1,$2,$3,$4,$5)`, t.WorkspaceID, t.ProjectID, t.TaskID, cap, value); err != nil {
			return err
		}
	}
	if err := message(ctx, tx, t.TaskKey, "user", parts); err != nil {
		return err
	}
	if err := (observation{"accepted", "submitted", "none", "scheduler"}).write(ctx, tx, t.TaskKey, ""); err != nil {
		return err
	}
	return events.TaskChanged(ctx, tx, t.WorkspaceID, t.ProjectID, t.TaskID, string(t.Status))
}

const taskFields = `t.workspace_id,t.project_id,t.task_id,t.client_id,t.tenant,t.context_id,t.alias,t.revision,t.version,t.status,t.publication_project_id,coalesce(t.parent_task_id,'')`

func readTask(row pgx.Row) (Task, error) {
	var t Task
	err := row.Scan(&t.WorkspaceID, &t.ProjectID, &t.TaskID, &t.ClientID, &t.Tenant, &t.ContextID, &t.Alias, &t.Revision, &t.Version, &t.Status, &t.PublicationProjectID, &t.ParentTaskID)
	return t, err
}

func advance(ctx context.Context, tx pgx.Tx, t *Task, expected int64, to Status) error {
	if t.Version != expected {
		return ErrConflict
	}
	if !allowed(t.Status, to) {
		return ErrTransition
	}
	tag, err := tx.Exec(ctx, `UPDATE scheduler_tasks SET status=$5,version=version+1,updated_at=clock_timestamp()
 WHERE workspace_id=$1 AND project_id=$2 AND task_id=$3 AND version=$4`, t.WorkspaceID, t.ProjectID, t.TaskID, expected, string(to))
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrConflict
	}
	t.Version++
	t.Status = to
	return events.TaskChanged(ctx, tx, t.WorkspaceID, t.ProjectID, t.TaskID, string(to))
}

func (e *Engine) Cancel(ctx context.Context, t Task) (Task, error) {
	return e.change(ctx, t, Canceled, nil)
}
func (e *Engine) Supplement(ctx context.Context, t Task, parts json.RawMessage) (Task, error) {
	return e.change(ctx, t, Submitted, parts)
}
func (e *Engine) Reject(ctx context.Context, t Task) (Task, error) {
	return e.change(ctx, t, Rejected, nil)
}

func (e *Engine) change(ctx context.Context, ref Task, to Status, parts json.RawMessage) (Task, error) {
	var t Task
	err := e.transaction(ctx, func(tx pgx.Tx) error {
		var err error
		t, err = changeTask(ctx, tx, ref, to)
		if err != nil {
			return err
		}
		if to == Submitted {
			return message(ctx, tx, t.TaskKey, "user", parts)
		}
		return err
	})
	if err != nil {
		return Task{}, err
	}
	if to == Submitted {
		e.notify(ctx, t.TaskKey)
	}
	return t, nil
}

func changeTask(ctx context.Context, tx pgx.Tx, ref Task, to Status) (Task, error) {
	t, err := readTask(tx.QueryRow(ctx, `SELECT `+taskFields+` FROM scheduler_tasks t
 WHERE workspace_id=$1 AND project_id=$2 AND task_id=$3 AND client_id=$4 AND tenant=$5 FOR UPDATE`,
		ref.WorkspaceID, ref.ProjectID, ref.TaskID, ref.ClientID, ref.Tenant))
	if err != nil {
		return Task{}, err
	}
	if ref.Version != t.Version {
		return Task{}, ErrConflict
	}
	if to == Submitted && t.Status != InputRequired {
		return Task{}, ErrTransition
	}
	active := t.Status == Working
	if err = advance(ctx, tx, &t, ref.Version, to); err != nil {
		return Task{}, err
	}
	if active && to == Canceled {
		if err = captureCancel(ctx, tx, &t); err != nil {
			return Task{}, err
		}
	}
	var id string
	if active {
		err = tx.QueryRow(ctx, `UPDATE scheduler_task_attempts SET finished_at=clock_timestamp()
 WHERE workspace_id=$1 AND project_id=$2 AND task_id=$3 AND finished_at IS NULL RETURNING attempt_id`, t.WorkspaceID, t.ProjectID, t.TaskID).Scan(&id)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return Task{}, err
		}
	}
	o := observation{"terminal", "rejected", "gateway", "scheduler"}
	switch to {
	case Submitted:
		o = observation{"resumed", "supplement", "none", "scheduler"}
	case Canceled:
		o = observation{"terminal", "canceled", "canceled", "scheduler"}
	}
	return t, o.write(ctx, tx, t.TaskKey, id)
}
