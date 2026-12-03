package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

var errAuditCursorExpired = &apiError{410, "cursor_expired", "Cursor is outside the retained event window"}

type auditCheckpoint struct {
	ID             string          `json:"checkpoint_id"`
	Scope          *Scope          `json:"scope,omitempty"`
	WorkbenchScope *workbenchScope `json:"workbench_scope,omitempty"`
	Cursor         string          `json:"cursor"`
	Snapshot       bool            `json:"snapshot,omitempty"`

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

const checkpointWorkbenchSelection = `COALESCE(c.workbench_selection,c.filters->'_snapshot_selection')`

var checkpointScopePredicate = `(CASE WHEN ` + checkpointWorkbenchSelection + ` IS NULL THEN
	COALESCE(c.filters->'_snapshot_scope'->>'project_id',c.project_id) IN ('',e.project_id)
	AND COALESCE(c.filters->'_snapshot_scope'->>'workspace_id',c.workspace_id) IN ('',e.workspace_id)
	ELSE ` + workbenchAuditPredicate(checkpointWorkbenchSelection) + ` END)`

const checkpointSnapshotPredicate = `((c.filters->>'_through_id') IS NULL OR e.id<=(c.filters->>'_through_id')::bigint)`

type workbenchAuditSelection struct {
	Scope   workbenchScope `json:"scope"`
	Global  bool           `json:"global,omitempty"`
	Members []Scope        `json:"members"`
}

func workbenchAuditPredicate(selection string) string {
	return fmt.Sprintf(`((%[1]s->>'global')::boolean IS TRUE OR EXISTS (
		SELECT 1 FROM jsonb_to_recordset(%[1]s->'members') AS member(project_id text,workspace_id text)
		WHERE e.project_id=COALESCE(member.project_id,'') AND e.workspace_id=COALESCE(member.workspace_id,'')
	))`, selection)
}

func (op *operation) workbenchAuditSelection(scope workbenchScope) (workbenchAuditSelection, error) {
	selection := workbenchAuditSelection{Scope: scope, Global: scope == (workbenchScope{}), Members: []Scope{}}
	if selection.Global {
		return selection, nil
	}
	rows, err := op.rows(`SELECT legacy_project_id,legacy_workspace_id FROM gateway_workbench_scope_mappings
		WHERE workspace_id=$1 AND ($2='' OR project_id=$2) ORDER BY legacy_project_id,legacy_workspace_id`, scope.WorkspaceID, scope.ProjectID)
	if err != nil {
		return selection, err
	}
	selection.Members, err = collect(rows, func(row scanner) (Scope, error) {
		var s Scope
		err := row.Scan(&s.ProjectID, &s.WorkspaceID)
		return s, err
	})
	if scope.ProjectID == "" {
		selection.Members = append(selection.Members, Scope{WorkspaceID: scope.WorkspaceID})
	}
	return selection, err
}

func (op *operation) createAuditCheckpoint(scope *Scope, selection *workbenchAuditSelection, filters eventFilters, snapshot bool) (auditCheckpoint, error) {
	var c auditCheckpoint
	var err error
	c.Scope, c.Snapshot = scope, snapshot
	var projectID, workspaceID string
	var selected any
	if selection != nil {
		c.WorkbenchScope = &selection.Scope
		// Older instances cannot read a canonical checkpoint as a legacy global export.
		projectID = "@workbench"
		encoded, err := json.Marshal(selection)
		if err != nil {
			return c, err
		}
		selected = string(encoded)
	} else {
		projectID, workspaceID = scope.ProjectID, scope.WorkspaceID
	}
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
	var originalScope any
	if snapshot {
		if scope != nil {
			original, err := json.Marshal(map[string]string{"project_id": scope.ProjectID, "workspace_id": scope.WorkspaceID})
			if err != nil {
				return c, err
			}
			originalScope = string(original)
		}
		// Builds without snapshot support see an unmatched legacy scope.
		projectID, workspaceID = "@snapshot", ""
	}
	_, err = op.exec(`INSERT INTO gateway_audit_checkpoints (id,project_id,workspace_id,filters,cursor,workbench_selection)
		VALUES ($1,$2,$3, CASE WHEN $7::boolean THEN $4::jsonb || jsonb_strip_nulls(jsonb_build_object(
			'_through_id',(SELECT COALESCE(MAX(id),0) FROM gateway_audit),
			'_snapshot_scope',$8::jsonb,'_snapshot_selection',$6::jsonb)) ELSE $4::jsonb END,
			$5,CASE WHEN $7::boolean THEN NULL ELSE $6::jsonb END)`,
		c.ID, projectID, workspaceID, filterJSON, c.Cursor, selected, snapshot, originalScope)
	return c, err
}

func (op *operation) auditCheckpoint(id string) (auditCheckpoint, error) {
	var c auditCheckpoint
	c.ID = id
	var scope Scope
	var canonical, snapshotScope []byte
	err := op.row(`SELECT project_id,workspace_id,`+checkpointWorkbenchSelection+`->'scope',
		filters->'_snapshot_scope',filters ? '_through_id',acknowledged_id,cursor,delivered_id,delivery_cursor,expired_at
		FROM gateway_audit_checkpoints c WHERE id=$1 FOR UPDATE`, id).
		Scan(&scope.ProjectID, &scope.WorkspaceID, &canonical, &snapshotScope, &c.Snapshot, &c.acknowledgedID, &c.Cursor,
			&c.deliveredID, &c.deliveryCursor, &c.expiredAt)
	if err != nil {
		return c, missing(err)
	}
	if len(canonical) == 0 {
		if len(snapshotScope) != 0 {
			// The stored columns identify a snapshot to older builds.
			scope = Scope{}
			if err := json.Unmarshal(snapshotScope, &scope); err != nil {
				return c, err
			}
		}
		c.Scope = &scope
	} else {
		err = json.Unmarshal(canonical, &c.WorkbenchScope)
	}
	return c, err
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
