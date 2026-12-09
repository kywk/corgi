package gateway

import (
	"context"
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

const checkpointScopePredicate = `(c.workspace_id='' OR c.workspace_id=e.workspace_id)
	AND (c.project_id='' OR c.project_id=e.project_id)`

const checkpointSnapshotPredicate = `(c.through_id IS NULL OR e.id<=c.through_id)`

func (op *operation) createAuditCheckpoint(scope Scope, filters eventFilters, snapshot bool) (auditCheckpoint, error) {
	c := auditCheckpoint{Scope: scope, Snapshot: snapshot}
	var err error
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
	_, err = op.exec(`INSERT INTO gateway_audit_checkpoints (id,workspace_id,project_id,filters,cursor,through_id)
		VALUES ($1,$2,$3,$4,$5,CASE WHEN $6::boolean THEN (SELECT COALESCE(MAX(id),0) FROM gateway_audit) END)`,
		c.ID, scope.WorkspaceID, scope.ProjectID, filterJSON, c.Cursor, snapshot)
	return c, err
}

func (op *operation) auditCheckpoint(id string) (auditCheckpoint, error) {
	c := auditCheckpoint{ID: id}
	err := op.row(`SELECT workspace_id,project_id,through_id IS NOT NULL,acknowledged_id,cursor,delivered_id,delivery_cursor,expired_at
		FROM gateway_audit_checkpoints WHERE id=$1 FOR UPDATE`, id).
		Scan(&c.Scope.WorkspaceID, &c.Scope.ProjectID, &c.Snapshot, &c.acknowledgedID, &c.Cursor,
			&c.deliveredID, &c.deliveryCursor, &c.expiredAt)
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
		WHERE c.id=$1 AND e.export_retained AND `+checkpointScopePredicate+` AND `+checkpointSnapshotPredicate+` AND `+eventFilterPredicate+`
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
