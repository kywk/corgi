package gateway

import (
	"context"
	"database/sql"
	"log"
	"os"
	"time"

	"github.com/lib/pq"
)

const keyIdleReason = "idle"

// KeyLifecycleAction describes one event or suspension that the next sweep would apply.
type KeyLifecycleAction struct {
	ProjectID        string `json:"project_id"`
	KeyID            string `json:"key_id"`
	Action           string `json:"action"`
	DaysBeforeExpiry int    `json:"days_before_expiry,omitempty"`
}

type dueKeyLifecycleAction struct {
	KeyLifecycleAction
	lineageID     string
	workspaceIDs  []string
	lastUsedAt    *time.Time
	policyVersion int64
	referenceAt   time.Time
	suspendDays   int
}

func (g *Gateway) startKeyLifecycleSweep(ctx context.Context) {
	if os.Getenv("GATEWAY_KEY_LIFECYCLE_SWEEP") != "true" {
		return
	}
	g.background.Add(1)
	go func() {
		defer g.background.Done()
		ticker := time.NewTicker(g.heartbeat)
		defer ticker.Stop()
		for ctx.Err() == nil {
			if err := g.sweepKeyLifecycle(ctx); err != nil && ctx.Err() == nil {
				log.Print("gateway: Key lifecycle sweep could not commit")
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

func (g *Gateway) sweepKeyLifecycle(ctx context.Context) error {
	// Use the same transaction lock as Key authentication and management so
	// last_used_at, revocation, policy and rival sweeps cannot race this plan.
	tx, now, err := g.beginTransaction(ctx, true)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	op := operation{ctx: ctx, tx: tx, now: now, gateway: g}
	due, err := op.planKeyLifecycle()
	if err != nil {
		return err
	}
	for _, item := range due {
		if err := op.applyKeyLifecycleAction(item); err != nil {
			return err
		}
	}
	return op.commit()
}

// PreviewKeyLifecycle evaluates the same policy as the sweep in a read-only
// transaction. The database must already have the Gateway migrations applied.
func PreviewKeyLifecycle(ctx context.Context, db *sql.DB) ([]KeyLifecycleAction, error) {
	return previewKeyLifecycle(ctx, db, nil)
}

func previewKeyLifecycle(ctx context.Context, db *sql.DB, clock func() time.Time) ([]KeyLifecycleAction, error) {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	op := operation{ctx: ctx, tx: tx}
	if clock != nil {
		op.now = clock().UTC()
	} else if err := op.row(`SELECT transaction_timestamp()`).Scan(&op.now); err != nil {
		return nil, err
	}
	due, err := op.planKeyLifecycle()
	if err != nil {
		return nil, err
	}
	actions := make([]KeyLifecycleAction, 0, len(due))
	for _, item := range due {
		actions = append(actions, item.KeyLifecycleAction)
	}
	return actions, tx.Commit()
}

func (op *operation) planKeyLifecycle() ([]dueKeyLifecycleAction, error) {
	settings, err := op.loadGovernanceSettings()
	if err != nil {
		return nil, err
	}
	// The latest reached expiry milestone is the only one due. A shorter-lived
	// Key can enter at the 7- or 1-day window without backfilling earlier notices.
	// If thresholds are reversed, suspension still waits for the notice threshold.
	rows, err := op.rows(`WITH eligible AS (
		SELECT k.id,k.project_id,COALESCE(k.lineage_id,k.id) AS lineage_id,k.workspace_ids,
			k.expires_at,k.last_used_at,k.suspended_at IS NULL AS active,p.policy_version,
			COALESCE(k.last_used_at,k.created_at) AS activity_at,
			EXTRACT(EPOCH FROM ($1::timestamptz - COALESCE(k.last_used_at,k.created_at))) / 86400 AS idle_days,
			CASE WHEN k.environment='non_prod' THEN $2::bigint ELSE $3::bigint END AS notify_days,
			CASE WHEN k.environment='non_prod' THEN $4::bigint ELSE $5::bigint END AS suspend_days,
			CASE WHEN k.expires_at <= $1 + INTERVAL '24 hours' THEN 1
				WHEN k.expires_at <= $1 + INTERVAL '168 hours' THEN 7
				WHEN k.expires_at <= $1 + INTERVAL '720 hours' THEN 30 END AS expiry_milestone
		FROM gateway_keys k JOIN gateway_projects p ON p.id=k.project_id
		WHERE k.revoked_at IS NULL AND (k.expires_at IS NULL OR k.expires_at > $1)
			AND (k.revoke_after IS NULL OR k.revoke_after > $1)
	)
	SELECT k.project_id,k.id,a.action,a.milestone,k.lineage_id,k.workspace_ids,k.last_used_at,
		k.policy_version,a.reference_at,GREATEST(k.notify_days,k.suspend_days)
	FROM eligible k CROSS JOIN LATERAL (VALUES
		('key.idle', 0, k.activity_at, k.active AND k.idle_days >= k.notify_days, 1),
		('key.expiring', k.expiry_milestone, k.expires_at, k.expiry_milestone IS NOT NULL, 2),
		('key.suspended', 0, k.activity_at, k.active AND k.idle_days >= GREATEST(k.notify_days,k.suspend_days), 3)
	) a(action,milestone,reference_at,due,apply_order)
	WHERE a.due AND NOT EXISTS (
		SELECT 1 FROM gateway_key_lifecycle_actions done WHERE done.key_id=k.id AND done.action=a.action
			AND done.days_before_expiry=a.milestone AND done.reference_at=a.reference_at
	)
	ORDER BY k.project_id,k.id,a.apply_order`, op.now, settings.IdleNonProdNotifyDays, settings.IdleProdNotifyDays,
		settings.IdleNonProdSuspendDays, settings.IdleProdSuspendDays)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (dueKeyLifecycleAction, error) {
		var item dueKeyLifecycleAction
		err := row.Scan(&item.ProjectID, &item.KeyID, &item.Action, &item.DaysBeforeExpiry,
			&item.lineageID, pq.Array(&item.workspaceIDs), &item.lastUsedAt, &item.policyVersion, &item.referenceAt, &item.suspendDays)
		return item, err
	})
}

func (op *operation) applyKeyLifecycleAction(item dueKeyLifecycleAction) error {
	// The activity timestamp changes on successful Key use. Expiry milestones
	// use the expiration itself, so use does not resend an expiry notice.
	if _, err := op.exec(`INSERT INTO gateway_key_lifecycle_actions(key_id,action,days_before_expiry,reference_at)
		VALUES ($1,$2,$3,$4) ON CONFLICT (key_id,action,days_before_expiry)
		DO UPDATE SET reference_at=EXCLUDED.reference_at`, item.KeyID, item.Action, item.DaysBeforeExpiry, item.referenceAt); err != nil {
		return err
	}
	if item.Action == "key.suspended" {
		key, changed, err := op.suspendProjectKey(item.ProjectID, item.KeyID, keyIdleReason, "")
		if err != nil || !changed {
			return err
		}
		event := AuditEvent{At: op.now, Action: "key.suspend", Outcome: "ok", ReasonCode: keyIdleReason,
			ProjectID: key.ProjectID, PolicyVersion: item.policyVersion, CredentialID: key.ID,
			Actor: &Actor{Kind: "system", ID: "gateway"}}
		if len(key.WorkspaceIDs) == 1 {
			event.WorkspaceID = key.WorkspaceIDs[0]
		}
		return op.audit(event)
	}
	key := ProjectKey{ID: item.KeyID, ProjectID: item.ProjectID, LineageID: item.lineageID, WorkspaceIDs: item.workspaceIDs}
	if item.Action == "key.expiring" {
		return op.emit(key.governanceEvent(item.Action, map[string]string{"expires_at": item.referenceAt.UTC().Format(time.RFC3339Nano)}))
	}
	suspendAt, err := governanceDeadline(item.referenceAt.UTC(), item.suspendDays)
	if err != nil {
		return err
	}
	asUTC(item.lastUsedAt)
	event := key.governanceEvent(item.Action, nil)
	event.Data = struct {
		LastUsedAt *time.Time `json:"last_used_at"`
		SuspendAt  time.Time  `json:"suspend_at"`
	}{item.lastUsedAt, suspendAt}
	return op.emit(event)
}
