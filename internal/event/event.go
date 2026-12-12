// Package event exposes committed task metadata. It never executes tasks.
// Protocol adapters resolve artifacts separately under current retention policy.
package event

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

var (
	ErrNotFound = errors.New("task or subscription unavailable")
	ErrTerminal = errors.New("terminal task: query result")
	ErrLimit    = errors.New("subscription limit reached")
	ErrLease    = errors.New("delivery lease lost")
)

// Scope comes from authenticated server state, never request metadata.
type Scope struct {
	WorkspaceID, ProjectID, UserID  string
	ConsumerID, PrincipalID, TaskID string
}

type Event struct {
	ID                       string
	Seq                      int64
	Kind, Status, ReasonCode string
	CreatedAt                time.Time
}

type Subscription struct {
	Scope
	// DestinationID is an opaque configuration key, never a URL or credential.
	ID, DestinationID string
}

type Action string

const (
	Read     Action = "read"
	Register Action = "register"
	Cancel   Action = "cancel"
	Push     Action = "push"
)

// Authorize must verify consumer, principal, target, current access and,
// for push, destination policy and artifact expiry. Return ErrNotFound for
// permanent denial. Other errors represent temporary verification failure.
// Event is populated only for Push.
type Authorize func(context.Context, Action, Subscription, Event) error

type Store struct {
	DB        *sql.DB
	Authorize Authorize
}

func (s Store) check(ctx context.Context, a Action, sub Subscription, e Event) error {
	if s.Authorize == nil || sub.WorkspaceID == "" || sub.ProjectID == "" || sub.UserID == "" ||
		sub.TaskID == "" || sub.ConsumerID == "" || sub.PrincipalID == "" {
		return ErrNotFound
	}
	return s.Authorize(ctx, a, sub, e)
}

const PageSize = 64

// ReadAfter returns one ordered page for pull-based streaming. Start at zero,
// resume after the last flushed sequence, and poll on empty pages. A closed
// stream has no effect on the task. Recheck access before fetching content.
func (s Store) ReadAfter(ctx context.Context, scope Scope, after int64) ([]Event, error) {
	if err := s.check(ctx, Read, Subscription{Scope: scope}, Event{}); err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `
 SELECT e.event_id,e.seq,e.kind,e.status,e.reason_code,e.created_at
 FROM gateway_tasks t JOIN gateway_task_events e ON e.task_id=t.id
 WHERE t.id=$1 AND t.workspace_id=$2 AND t.project_id=$3 AND t.user_id=$4 AND e.seq>$5
 ORDER BY e.seq LIMIT $6`, scope.TaskID, scope.WorkspaceID, scope.ProjectID, scope.UserID, after, PageSize)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var page []Event
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.Seq, &e.Kind, &e.Status, &e.ReasonCode, &e.CreatedAt); err != nil {
			return nil, err
		}
		page = append(page, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(page) == 0 {
		var exists bool
		if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM gateway_tasks
 WHERE id=$1 AND workspace_id=$2 AND project_id=$3 AND user_id=$4)`,
			scope.TaskID, scope.WorkspaceID, scope.ProjectID, scope.UserID).Scan(&exists); err != nil {
			return nil, err
		}
		if !exists {
			return nil, ErrNotFound
		}
	}
	return page, nil
}

func (s Store) change(ctx context.Context, a Action, sub Subscription, fn func(*sql.Tx, string) error) error {
	if err := s.check(ctx, a, sub, Event{}); err != nil {
		return err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var status string
	err = tx.QueryRowContext(ctx, `SELECT status FROM gateway_tasks WHERE id=$1 AND workspace_id=$2
 AND project_id=$3 AND user_id=$4 FOR UPDATE`, sub.TaskID, sub.WorkspaceID, sub.ProjectID, sub.UserID).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if err = fn(tx, status); err != nil {
		return err
	}
	return tx.Commit()
}

// Subscribe registers a durable push destination, starting with the latest
// status. Repeating an active registration returns the same subscription.
func (s Store) Subscribe(ctx context.Context, scope Scope, destinationID string) (Subscription, error) {
	sub := Subscription{Scope: scope, DestinationID: destinationID}
	if destinationID == "" {
		return Subscription{}, ErrNotFound
	}
	err := s.change(ctx, Register, sub, func(tx *sql.Tx, status string) error {
		switch status {
		case "succeeded", "completed", "failed", "cancelled", "canceled", "rejected":
			return ErrTerminal
		}
		var count int
		err := tx.QueryRowContext(ctx, `SELECT count(*),coalesce(max(id::text) FILTER
 (WHERE consumer_id=$2 AND principal_id=$3 AND destination_id=$4),'')
 FROM gateway_task_subscriptions WHERE task_id=$1 AND cancelled_at IS NULL`,
			scope.TaskID, scope.ConsumerID, scope.PrincipalID, destinationID).Scan(&count, &sub.ID)
		if err != nil || sub.ID != "" {
			return err
		}
		if count >= 32 {
			return ErrLimit
		}
		err = tx.QueryRowContext(ctx, `INSERT INTO gateway_task_subscriptions
 (task_id,workspace_id,project_id,user_id,consumer_id,principal_id,destination_id)
 VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id`, scope.TaskID, scope.WorkspaceID, scope.ProjectID,
			scope.UserID, scope.ConsumerID, scope.PrincipalID, destinationID).Scan(&sub.ID)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO gateway_task_deliveries(subscription_id,task_id,seq,event_id)
 SELECT $1,task_id,seq,event_id FROM gateway_task_events WHERE task_id=$2 ORDER BY seq DESC LIMIT 1`, sub.ID, scope.TaskID)
		return err
	})
	if err != nil {
		return Subscription{}, err
	}
	return sub, nil
}

// Cancel stops future sends, including retries. An in-flight network call
// may already have reached the receiver.
func (s Store) Cancel(ctx context.Context, sub Subscription) error {
	return s.change(ctx, Cancel, sub, func(tx *sql.Tx, _ string) error {
		var id string
		err := tx.QueryRowContext(ctx, `UPDATE gateway_task_subscriptions SET cancelled_at=coalesce(cancelled_at,now())
 WHERE id::text=$1 AND task_id=$2 AND consumer_id=$3 AND principal_id=$4 AND destination_id=$5
 AND workspace_id=$6 AND project_id=$7 AND user_id=$8 RETURNING id`, sub.ID, sub.TaskID, sub.ConsumerID,
			sub.PrincipalID, sub.DestinationID, sub.WorkspaceID, sub.ProjectID, sub.UserID).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE gateway_task_deliveries SET state='cancelled',reason='cancelled',lease=NULL
 WHERE subscription_id=$1 AND state='pending'`, id)
		return err
	})
}
