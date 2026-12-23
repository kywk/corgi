package events

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/platform/audit"
	"github.com/whippet/corgi/internal/platform/database"
)

// ErrState marks a request that does not fit the subscription: it is disabled,
// or its ID names subscriptions in several projects.
var ErrState = errors.New("event subscription is disabled or ambiguous")

// DeliveryRecord is one event sent, or still to be sent, to one subscription.
type DeliveryRecord struct {
	ID, EventID, Status string
	Attempts            int
	LastStatus          *int
	NextAttemptAt       *time.Time
}

const deliveryColumns = `d.delivery_id,d.event_id,
 CASE WHEN d.delivered_at IS NOT NULL THEN 'delivered' WHEN d.next_attempt_at='infinity' THEN 'dead' ELSE 'pending' END,
 d.attempts,d.last_status,CASE WHEN d.delivered_at IS NULL AND d.next_attempt_at<'infinity' THEN d.next_attempt_at END`

// inProjects limits subscription s to projects the caller may manage. Task push
// subscriptions belong to consumers and stay out of reach.
const inProjects = ` JOIN unnest($1::text[],$2::text[]) q(workspace_id,project_id)
 ON s.workspace_id=q.workspace_id AND s.project_id=q.project_id AND NOT starts_with(s.subscription_id,'a2a:')`

func split(refs []ProjectRef) (workspaces, projects []string) {
	workspaces, projects = make([]string, len(refs)), make([]string, len(refs))
	for i, q := range refs {
		workspaces[i], projects[i] = q.WorkspaceID, q.ProjectID
	}
	return workspaces, projects
}

// Find resolves a subscription by ID alone within the given projects.
func (s Store) Find(ctx context.Context, refs []ProjectRef, id string) (EventSubscription, error) {
	workspaces, projects := split(refs)
	rows, err := s.Pool.Query(ctx, subscriptionRows+inProjects+" WHERE s.subscription_id=$3 LIMIT 2", workspaces, projects, id)
	if err != nil {
		return EventSubscription{}, err
	}
	sub, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[EventSubscription])
	if errors.Is(err, pgx.ErrTooManyRows) {
		return sub, ErrState
	}
	return sub, err
}

// Deliveries returns the newest records first.
func (s Store) Deliveries(ctx context.Context, sub EventSubscription, limit int) ([]DeliveryRecord, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+deliveryColumns+` FROM events_event_deliveries d
 WHERE d.workspace_id=$1 AND d.project_id=$2 AND d.subscription_id=$3 ORDER BY d.queued_at DESC,d.delivery_id LIMIT $4`,
		sub.WorkspaceID, sub.ProjectID, sub.ID, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[DeliveryRecord])
}

// Redeliver queues the same event again and restarts its 24-hour retry window.
func (s Store) Redeliver(ctx context.Context, refs []ProjectRef, id string) (DeliveryRecord, error) {
	workspaces, projects := split(refs)
	var out DeliveryRecord
	err := database.WithTx(ctx, s.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		var enabled bool
		change := audit.Change{Subject: id}
		var subscription string
		err := tx.QueryRow(ctx, `SELECT s.enabled,s.workspace_id,s.project_id,s.subscription_id FROM events_event_deliveries d
 JOIN events_event_subscriptions s USING(workspace_id,project_id,subscription_id)`+inProjects+` WHERE d.delivery_id=$3 FOR UPDATE OF d`,
			workspaces, projects, id).Scan(&enabled, &change.WorkspaceID, &change.ProjectID, &subscription)
		if err != nil {
			return err
		}
		if !enabled {
			return ErrState
		}
		rows, err := tx.Query(ctx, `UPDATE events_event_deliveries d SET delivered_at=NULL,last_error=NULL,queued_at=now(),next_attempt_at=now()
 WHERE d.delivery_id=$1 RETURNING `+deliveryColumns, id)
		if err != nil {
			return err
		}
		if out, err = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[DeliveryRecord]); err != nil {
			return err
		}
		change.Details = map[string]any{"subscriptionId": subscription, "eventId": out.EventID}
		return audit.Record(ctx, tx, change)
	})
	return out, err
}

// RotateSecret keeps the replaced key valid for signing during the overlap, so
// receivers can switch without losing events.
func (s Store) RotateSecret(ctx context.Context, sub EventSubscription, ref string) error {
	return database.WithTx(ctx, s.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE events_event_subscriptions SET previous_secret_ref=secret_ref,secret_ref=$4,secret_rotated_at=now()
 WHERE workspace_id=$1 AND project_id=$2 AND subscription_id=$3`, sub.WorkspaceID, sub.ProjectID, sub.ID, ref)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return pgx.ErrNoRows
		}
		return sub.record(ctx, tx, map[string]any{})
	})
}
