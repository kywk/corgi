package gateway

import (
	"context"
	"encoding/json"
	"time"
)

var errAuditCursorExpired = &apiError{410, "cursor_expired", "Cursor is outside the retained event window"}

type auditCheckpoint struct {
	ID       string `json:"checkpoint_id"`
	Scope    Scope  `json:"scope"`
	Cursor   string `json:"cursor"`
	Snapshot bool   `json:"snapshot,omitempty"`

	acknowledgedID int64
	deliveredID    *int64
	deliveryCursor *string
	expiredAt      *time.Time
}

type auditDelivery struct {
	Cursor         string            `json:"cursor"`
	DeliveryCursor string            `json:"delivery_cursor,omitempty"`
	Events         []enterpriseEvent `json:"events"`
}

// Count pending deliveries across active checkpoints. A delivered event
// remains pending until ACK advances the checkpoint, and two subscriptions
// to the same event have two independent deliveries.
func (g *Gateway) exportBacklog(ctx context.Context) (int64, error) {
	var count int64
	err := g.db.QueryRowContext(ctx, `SELECT count(*)
		FROM gateway_audit_checkpoints c
		JOIN gateway_diagnostic_events e ON e.id>c.acknowledged_id
		CROSS JOIN LATERAL jsonb_to_record(c.filters)`+eventFilterRecord+`
		WHERE c.expired_at IS NULL AND e.export_retained
		AND `+checkpointScopePredicate+` AND `+checkpointSnapshotPredicate+` AND `+eventFilterPredicate).Scan(&count)
	return count, err
}

const checkpointScopePredicate = `
	(COALESCE(c.filters->'_snapshot_scope'->>'project_id',c.project_id) IN ('',e.project_id))
	AND (COALESCE(c.filters->'_snapshot_scope'->>'workspace_id',c.workspace_id) IN ('',e.workspace_id))`

const checkpointSnapshotPredicate = `((c.filters->>'_through_id') IS NULL OR e.id<=(c.filters->>'_through_id')::bigint)`

func (op *operation) createAuditCheckpoint(scope Scope, filters eventFilters, snapshot bool) (auditCheckpoint, error) {
	var c auditCheckpoint
	var err error
	c.Scope, c.Snapshot = scope, snapshot
	c.ID, err = randomID("export-")
	if err != nil {
		return c, err
	}
	c.Cursor, err = randomID("cursor-")
	if err != nil {
		return c, err
	}
	filterJSON, err := filters.databaseJSON()
	if err != nil {
		return c, err
	}
	if snapshot {
		// An older instance sees an unmatched scope instead of streaming
		// events beyond the boundary it cannot interpret.
		_, err = op.exec(`INSERT INTO gateway_audit_checkpoints (id,project_id,workspace_id,filters,cursor)
			VALUES ($1,'@snapshot','',$4::jsonb || jsonb_build_object(
				'_snapshot_scope',jsonb_build_object('project_id',$2::text,'workspace_id',$3::text),
				'_through_id',(SELECT COALESCE(MAX(id),0) FROM gateway_audit)), $5)`,
			c.ID, scope.ProjectID, scope.WorkspaceID, filterJSON, c.Cursor)
	} else {
		_, err = op.exec(`INSERT INTO gateway_audit_checkpoints (id,project_id,workspace_id,filters,cursor)
			VALUES ($1,$2,$3,$4,$5)`, c.ID, scope.ProjectID, scope.WorkspaceID, filterJSON, c.Cursor)
	}
	return c, err
}

func (op *operation) auditCheckpoint(id string) (auditCheckpoint, error) {
	var c auditCheckpoint
	c.ID = id
	var snapshotScope []byte
	err := op.row(`SELECT project_id,workspace_id,filters->'_snapshot_scope',acknowledged_id,cursor,delivered_id,delivery_cursor,expired_at
		FROM gateway_audit_checkpoints WHERE id=$1 FOR UPDATE`, id).
		Scan(&c.Scope.ProjectID, &c.Scope.WorkspaceID, &snapshotScope, &c.acknowledgedID, &c.Cursor,
			&c.deliveredID, &c.deliveryCursor, &c.expiredAt)
	if err == nil && len(snapshotScope) != 0 {
		c.Snapshot = true
		err = json.Unmarshal(snapshotScope, &c.Scope)
	}
	return c, missing(err)
}

func (op *operation) deliverAuditPage(c auditCheckpoint, cursor string, limit int) (auditDelivery, error) {
	if cursor != "" && cursor != c.Cursor {
		return auditDelivery{}, invalid("Cursor does not match the checkpoint")
	}
	if c.expiredAt != nil {
		return auditDelivery{}, errAuditCursorExpired
	}
	rows, err := op.rows(`SELECT `+enterpriseEventColumns+op.lifecycleAuditColumn()+` FROM gateway_audit_checkpoints c
		JOIN gateway_diagnostic_events e ON e.id>c.acknowledged_id AND (c.delivered_id IS NULL OR e.id<=c.delivered_id)
		CROSS JOIN LATERAL jsonb_to_record(c.filters)`+eventFilterRecord+`
		WHERE c.id=$1 AND e.export_retained AND `+checkpointScopePredicate+` AND `+checkpointSnapshotPredicate+`
		AND `+eventFilterPredicate+`
		ORDER BY e.id LIMIT CASE WHEN $2::bigint IS NULL THEN $3::integer END`, c.ID, c.deliveredID, limit)
	if err != nil {
		return auditDelivery{}, err
	}
	events, err := collect(rows, scanEnterpriseEvent)
	if err != nil {
		return auditDelivery{}, err
	}
	page := auditDelivery{Cursor: c.Cursor, Events: make([]enterpriseEvent, 0, len(events))}
	if len(events) == 0 {
		return page, nil
	}
	for _, event := range events {
		page.Events = append(page.Events, event.enterpriseEvent)
	}
	if c.deliveryCursor != nil {
		page.DeliveryCursor = *c.deliveryCursor
		return page, nil
	}
	page.DeliveryCursor, err = randomID("cursor-")
	if err != nil {
		return auditDelivery{}, err
	}
	_, err = op.exec(`UPDATE gateway_audit_checkpoints SET delivered_id=$2,delivery_cursor=$3 WHERE id=$1`,
		c.ID, events[len(events)-1].sequence, page.DeliveryCursor)
	return page, err
}

func (op *operation) acknowledgeAuditPage(c auditCheckpoint, cursor string) (auditCheckpoint, error) {
	if cursor == "" || (cursor != c.Cursor && (c.deliveryCursor == nil || cursor != *c.deliveryCursor)) {
		return c, invalid("Cursor does not match the checkpoint")
	}
	if c.expiredAt != nil {
		return c, errAuditCursorExpired
	}
	if cursor == c.Cursor {
		return c, nil
	}
	_, err := op.exec(`UPDATE gateway_audit_checkpoints SET acknowledged_id=delivered_id,cursor=delivery_cursor,
		delivered_id=NULL,delivery_cursor=NULL WHERE id=$1`, c.ID)
	c.Cursor = cursor
	return c, err
}
