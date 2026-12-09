package gateway

import (
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/lib/pq"
)

type AuditEvent struct {
	ID                   int64                 `json:"id"`
	At                   time.Time             `json:"at"`
	Action               string                `json:"action"`
	Outcome              string                `json:"outcome"`
	ProjectID            string                `json:"project_id,omitempty"`
	WorkspaceID          string                `json:"workspace_id,omitempty"`
	UserID               string                `json:"user_id,omitempty"`
	TaskID               string                `json:"task_id,omitempty"`
	AttemptID            string                `json:"attempt_id,omitempty"`
	NodeID               string                `json:"node_id,omitempty"`
	ToolID               string                `json:"tool_id,omitempty"`
	PolicyVersion        int64                 `json:"policy_version,omitempty"`
	RequestID            string                `json:"request_id,omitempty"`
	ModelRoute           string                `json:"model_route,omitempty"`
	AgentID              string                `json:"agent_id,omitempty"`
	ResourceID           string                `json:"resource_id,omitempty"`
	Actor                *Actor                `json:"actor,omitempty"`
	CredentialID         string                `json:"credential_id,omitempty"`
	TargetActorID        string                `json:"target_actor_id,omitempty"`
	ReasonCode           string                `json:"reason_code,omitempty"`
	Reason               string                `json:"reason,omitempty"`
	DraftID              string                `json:"draft_id,omitempty"`
	DraftVersion         int64                 `json:"draft_version,omitempty"`
	ChangeReasonCode     string                `json:"change_reason_code,omitempty"`
	Revision             int64                 `json:"revision,omitempty"`
	PreviousRevision     int64                 `json:"previous_revision,omitempty"`
	RestoredFromRevision int64                 `json:"restored_from_revision,omitempty"`
	LifecycleChange      *AgentLifecycleChange `json:"lifecycle_change,omitempty"`
}

const auditFields = `at,action,outcome,project_id,workspace_id,user_id,task_id,attempt_id,node_id,tool_id,policy_version`
const modelAuditFields = auditFields + `,request_id,model_route`
const auditEventFields = modelAuditFields + `,agent_id`
const identityAuditFields = auditEventFields + `,actor_kind,actor_id,actor_role,credential_id,target_actor_id,reason_code,reason`
const auditRecordFields = identityAuditFields + `,draft_id,draft_version,change_reason_code,revision,previous_revision,restored_from_revision,lifecycle_change,resource_id`

// The existing audit export projects this action, resource ID and reason code.
const auditKeyReview = "key_review"

func (op *operation) audit(e AuditEvent) error {
	var actor Actor
	if e.Actor != nil {
		actor = *e.Actor
	}
	var lifecycle []byte
	if e.Outcome == "ok" && e.LifecycleChange != nil {
		var err error
		lifecycle, err = json.Marshal(e.LifecycleChange)
		if err != nil {
			return err
		}
	}
	var id int64
	err := op.row("INSERT INTO gateway_audit ("+auditRecordFields+
		") VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28,$29) RETURNING id",
		e.At, e.Action, e.Outcome, e.ProjectID, e.WorkspaceID, e.UserID, e.TaskID, e.AttemptID,
		e.NodeID, e.ToolID, e.PolicyVersion, e.RequestID, e.ModelRoute, e.AgentID,
		actor.Kind, actor.ID, actor.Role, e.CredentialID, e.TargetActorID, e.ReasonCode, e.Reason,
		e.DraftID, e.DraftVersion, e.ChangeReasonCode, e.Revision, e.PreviousRevision, e.RestoredFromRevision,
		nullableReleaseJSON(lifecycle), e.ResourceID).Scan(&id)
	if err != nil {
		return err
	}
	return op.recordTaskEventDetails(id, e)
}

func listAudit(op *operation) (reply, error) {
	query, err := eventQueryValues(op.request.URL.RawQuery, "workspace_id", "project_id", "after_id", "limit")
	if err != nil {
		return reply{}, err
	}
	scope, err := op.reportScope(query, workbenchAuditRead)
	if err != nil {
		return reply{}, err
	}
	var after int64
	limit := int64(50)
	if raw := query.Get("after_id"); raw != "" {
		after, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || after < 0 {
			return reply{}, invalid("Invalid after_id")
		}
	}
	if raw := query.Get("limit"); raw != "" {
		limit, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || limit < 1 || limit > 200 {
			return reply{}, invalid("Invalid limit")
		}
	}
	args := []any{after, scope.ProjectID, scope.WorkspaceID, limit}
	allowed := op.reportRowFilter(workbenchAuditRead, &args, "workspace_id", "project_id")
	rows, err := op.rows("SELECT id,"+auditRecordFields+` FROM gateway_audit
		WHERE audit_retained AND id>$1 AND ($2='' OR project_id=$2) AND ($3='' OR workspace_id=$3)
		AND `+allowed+" ORDER BY id LIMIT $4", args...)
	if err != nil {
		return reply{}, err
	}
	lifecycleRead := op.canReadAgentLifecycle()
	events, err := collect(rows, func(row scanner) (AuditEvent, error) {
		var e AuditEvent
		var actor Actor
		var lifecycle []byte
		err := row.Scan(&e.ID, &e.At, &e.Action, &e.Outcome, &e.ProjectID, &e.WorkspaceID, &e.UserID,
			&e.TaskID, &e.AttemptID, &e.NodeID, &e.ToolID, &e.PolicyVersion, &e.RequestID, &e.ModelRoute, &e.AgentID,
			&actor.Kind, &actor.ID, &actor.Role, &e.CredentialID, &e.TargetActorID, &e.ReasonCode, &e.Reason,
			&e.DraftID, &e.DraftVersion, &e.ChangeReasonCode, &e.Revision, &e.PreviousRevision, &e.RestoredFromRevision, &lifecycle, &e.ResourceID)
		if actor.ID != "" {
			e.Actor = &actor
		}
		asUTC(&e.At)
		if err == nil && lifecycleRead && len(lifecycle) != 0 {
			err = json.Unmarshal(lifecycle, &e.LifecycleChange)
		}
		return e, err
	})
	if err != nil {
		return reply{}, err
	}
	for i := range events {
		e := &events[i]
		reasonScope := Scope{WorkspaceID: e.WorkspaceID, ProjectID: e.ProjectID}
		if e.Reason != "" && !op.can(workbenchPlatformPolicyWrite, reasonScope) {
			e.Reason = ""
		}
	}
	return respond(200, map[string][]AuditEvent{"events": events}), nil
}

func (op *operation) reportRowFilter(action Gate, args *[]any, workspaceColumn, projectColumn string) string {
	filter := op.scopeFilter(action, args, workspaceColumn, projectColumn)
	var workspaces, projects []string
	for _, r := range op.actor.actionRevocations {
		if r.Action == string(action) && r.Scope.ProjectID != "" {
			workspaces = append(workspaces, r.Scope.WorkspaceID)
			projects = append(projects, r.Scope.ProjectID)
		}
	}
	if len(projects) == 0 {
		return filter
	}
	*args = append(*args, pq.Array(workspaces), pq.Array(projects))
	return filter + fmt.Sprintf(` AND NOT EXISTS (
		SELECT 1 FROM unnest($%d::text[], $%d::text[]) AS denied(ws, project)
		WHERE denied.ws=%s AND denied.project=%s)`, len(*args)-1, len(*args), workspaceColumn, projectColumn)
}

// authorizeWholeScope requires the action throughout the target, including any
// child scopes covered by a persisted export or subscription.
func (op *operation) authorizeWholeScope(action Gate, scope Scope) error {
	if err := op.authorize(action, scope); err != nil {
		return err
	}
	for _, r := range op.actor.actionRevocations {
		if r.Action == string(action) && scope.covers(r.Scope) {
			return errForbidden
		}
	}
	return nil
}
