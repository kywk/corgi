package event

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Sender must honor ctx and deduplicate by subscription ID and event ID.
// Return nil only on acknowledgement. Errors are never persisted verbatim.
type Sender func(context.Context, Subscription, Event) error

const MaxAttempts = 5

type delivery struct {
	sub      Subscription
	event    Event
	id       int64
	lease    string
	attempts int
}

// Only the head of each subscription is eligible, including when it is
// leased or in backoff. next_attempt_at doubles as the lease deadline.
func (s Store) claim(ctx context.Context) (delivery, error) {
	var d delivery
	b, e := &d.sub, &d.event
	err := s.DB.QueryRowContext(ctx, `
 WITH head AS (
 SELECT d.id FROM gateway_task_deliveries d
 JOIN gateway_task_subscriptions s ON s.id=d.subscription_id
 WHERE s.cancelled_at IS NULL AND d.state='pending' AND d.next_attempt_at<=now()
 AND NOT EXISTS (SELECT FROM gateway_task_deliveries p WHERE p.subscription_id=d.subscription_id
 AND p.state='pending' AND p.seq<d.seq)
 ORDER BY d.next_attempt_at,d.id LIMIT 1 FOR UPDATE OF d SKIP LOCKED
 )
 UPDATE gateway_task_deliveries d SET attempts=d.attempts+1,lease=gen_random_uuid(),
 next_attempt_at=clock_timestamp()+interval '30 seconds'
 FROM head h,gateway_task_subscriptions s,gateway_task_events e
 WHERE d.id=h.id AND s.id=d.subscription_id AND e.event_id=d.event_id
 RETURNING d.id,d.lease,d.attempts,s.id,s.task_id,s.workspace_id,s.project_id,s.user_id,
 s.consumer_id,s.principal_id,s.destination_id,e.event_id,e.seq,e.kind,e.status,e.reason_code,e.created_at`).
		Scan(&d.id, &d.lease, &d.attempts, &b.ID, &b.TaskID, &b.WorkspaceID, &b.ProjectID, &b.UserID,
			&b.ConsumerID, &b.PrincipalID, &b.DestinationID, &e.ID, &e.Seq, &e.Kind, &e.Status, &e.ReasonCode, &e.CreatedAt)
	return d, err
}

func (s Store) finish(ctx context.Context, d delivery, state, reason string, delay int) error {
	r, err := s.DB.ExecContext(ctx, `UPDATE gateway_task_deliveries SET state=$3,reason=$4,
 lease=NULL,next_attempt_at=clock_timestamp()+$5::integer*interval '1 second'
 WHERE id=$1 AND lease=$2 AND state='pending' AND next_attempt_at>clock_timestamp()`,
		d.id, d.lease, state, reason, delay)
	if err != nil {
		return err
	}
	n, err := r.RowsAffected()
	if err == nil && n == 0 {
		return ErrLease
	}
	return err
}

// DeliverOne processes at most one event; callers control worker concurrency.
// false,nil means idle. Transport failures are recorded as retries/dead letters.
// No transaction or database connection is held during callbacks.
func (s Store) DeliverOne(ctx context.Context, send Sender) (bool, error) {
	if send == nil || s.Authorize == nil {
		return false, ErrNotFound
	}
	d, err := s.claim(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if d.attempts > MaxAttempts {
		return true, s.finish(ctx, d, "dead", "exhausted", 0)
	}
	attempt, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	err = s.check(attempt, Push, d.sub, d.event)
	if errors.Is(err, ErrNotFound) {
		return true, s.finish(ctx, d, "dead", "denied", 0)
	}
	if err == nil {
		var active bool
		err = s.DB.QueryRowContext(attempt, `SELECT EXISTS (SELECT FROM gateway_task_deliveries d
 JOIN gateway_task_subscriptions s ON s.id=d.subscription_id
 JOIN gateway_tasks t ON t.id=s.task_id AND t.workspace_id=s.workspace_id
 AND t.project_id=s.project_id AND t.user_id=s.user_id
 WHERE d.id=$1 AND d.lease=$2 AND d.state='pending' AND s.cancelled_at IS NULL
 AND d.next_attempt_at>clock_timestamp())`, d.id, d.lease).Scan(&active)
		if err == nil && !active {
			return true, ErrLease
		}
		if err == nil {
			err = send(attempt, d.sub, d.event)
		}
	}
	if err == nil {
		return true, s.finish(ctx, d, "sent", "", 0)
	}
	if d.attempts >= MaxAttempts {
		return true, s.finish(ctx, d, "dead", "exhausted", 0)
	}
	return true, s.finish(ctx, d, "pending", "retry", 1<<(d.attempts-1))
}
