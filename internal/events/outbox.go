package events

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/platform/database"
)

type Event struct {
	WorkspaceID string          `json:"workspace_id"`
	ProjectID   string          `json:"project_id"`
	ID          string          `json:"id"`
	Type        string          `json:"type"`
	Version     int             `json:"version"`
	OccurredAt  time.Time       `json:"occurred_at"`
	Subject     json.RawMessage `json:"subject"`
	Data        json.RawMessage `json:"data"`
}

// EnqueueTx uses the caller's business transaction and never commits it.
func EnqueueTx(ctx context.Context, tx pgx.Tx, e Event) error {
	if e.WorkspaceID == "" || e.ProjectID == "" || e.ID == "" || e.Type == "" {
		return errors.New("missing event scope, ID or type")
	}
	if e.Version == 0 {
		e.Version = 1
	}
	if e.OccurredAt.IsZero() {
		e.OccurredAt = time.Now()
	}
	e.OccurredAt = e.OccurredAt.UTC()
	payload, err := json.Marshal(e)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO events_event_outbox(workspace_id,project_id,event_id,event_type,payload)
 VALUES($1,$2,$3,$4,$5::jsonb)`, e.WorkspaceID, e.ProjectID, e.ID, e.Type, string(payload))
	return err
}

// published_at marks durable fan-out, including events with no subscribers.
const publishSQL = `WITH batch AS (
 SELECT workspace_id,project_id,event_id FROM events_event_outbox
 WHERE published_at IS NULL ORDER BY created_at LIMIT 100 FOR UPDATE SKIP LOCKED
), published AS (
 UPDATE events_event_outbox o SET published_at=now() FROM batch b
 WHERE (o.workspace_id,o.project_id,o.event_id)=(b.workspace_id,b.project_id,b.event_id)
 RETURNING o.workspace_id,o.project_id,o.event_id,o.event_type,o.payload
)
INSERT INTO events_event_deliveries(workspace_id,project_id,event_id,subscription_id)
SELECT workspace_id,project_id,event_id,subscription_id FROM published
 JOIN events_subscription_types t USING(workspace_id,project_id)
 JOIN events_event_subscriptions USING(workspace_id,project_id,subscription_id)
 WHERE enabled AND (t.event_type=published.event_type OR
 (published.event_type='task.updated' AND t.event_type=published.payload->'subject'->>'topic'))
 ON CONFLICT DO NOTHING`

// next_attempt_at doubles as a crash-recovery lease. Increment attempts
// under the lock so a late completion cannot overwrite a newer claim.
const claimSQL = `WITH batch AS (
 SELECT d.workspace_id,d.project_id,d.event_id,d.subscription_id,s.endpoint,s.secret_ref,o.payload,
  CASE WHEN s.secret_rotated_at>now()-interval '24 hours' THEN s.previous_secret_ref END AS previous_secret_ref
 FROM events_event_deliveries d
 JOIN events_event_subscriptions s USING(workspace_id,project_id,subscription_id)
 JOIN events_event_outbox o USING(workspace_id,project_id,event_id)
 WHERE d.delivered_at IS NULL AND d.next_attempt_at<=now() AND s.enabled
 ORDER BY d.next_attempt_at LIMIT $1 FOR UPDATE OF d SKIP LOCKED
)
UPDATE events_event_deliveries d SET attempts=d.attempts+1,next_attempt_at=now()+interval '1 minute'
 FROM batch b WHERE (d.workspace_id,d.project_id,d.event_id,d.subscription_id)=
 (b.workspace_id,b.project_id,b.event_id,b.subscription_id)
 RETURNING d.workspace_id,d.project_id,d.event_id,d.subscription_id,b.endpoint,b.secret_ref,coalesce(b.previous_secret_ref,''),b.payload,d.attempts,d.queued_at`

type delivery struct {
	Workspace, Project, EventID, Subscription, Endpoint string
	// PreviousRef is empty unless the key was rotated within the last day.
	SecretRef, PreviousRef string
	Payload                []byte
	Attempts               int
	Queued                 time.Time
}

func (s Store) claim(ctx context.Context, limit int) ([]delivery, error) {
	var jobs []delivery
	err := database.WithTx(ctx, s.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, publishSQL); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, claimSQL, limit)
		if err != nil {
			return err
		}
		jobs, err = pgx.CollectRows(rows, pgx.RowToStructByPos[delivery])
		return err
	})
	if err != nil {
		return nil, err
	}
	return jobs, nil
}

func (s Store) finish(ctx context.Context, d delivery, r result) error {
	_, err := s.Pool.Exec(ctx, `UPDATE events_event_deliveries SET
 delivered_at=CASE WHEN $6='' THEN now() END,last_error=nullif($6,''),last_status=coalesce(nullif($8::int,0),last_status),
 next_attempt_at=CASE WHEN $7::int=0 THEN 'infinity'::timestamptz ELSE now()+$7::int*interval '1 second' END
 WHERE workspace_id=$1 AND project_id=$2 AND event_id=$3 AND subscription_id=$4 AND attempts=$5 AND delivered_at IS NULL`,
		d.Workspace, d.Project, d.EventID, d.Subscription, d.Attempts, r.failure, int(r.delay/time.Second), r.status)
	return err
}
