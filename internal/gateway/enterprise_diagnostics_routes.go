package gateway

import (
	"encoding/json"
	"fmt"
	"log"
)

func (g *Gateway) enterpriseDiagnosticsRoutes() {
	g.route("GET /v1/admin/tasks/{id}/diagnostics", adminTaskRead, "", getTaskDiagnostics, workbenchWorkspaceRoute(workbenchSettingsRead, RoleOperator))
	g.route("GET /v1/admin/tasks/{id}/agent-configuration", RoleProjectAdmin, "", getTaskAgentConfiguration, workbenchWorkspaceRoute(workbenchSettingsRead, RoleProjectAdmin))
	g.route("GET /v1/admin/audit/events", adminAuditRead, "", listEnterpriseAudit, workbenchWorkspaceRoute(workbenchAuditRead, RoleAuditor))
	export := workbenchWorkspaceRoute(PermissionAuditExport, RoleAuditor)
	g.route("POST /v1/admin/audit/exports", adminAuditExport, "", createAuditExport, export)
	g.route("GET /v1/admin/audit/exports/{checkpoint_id}", adminAuditExport, "", getAuditExport, export)
	g.route("POST /v1/admin/audit/exports/{checkpoint_id}/ack", adminAuditExport, "", acknowledgeAuditExport, export)
	g.route("POST /v1/admin/retention/purge", RolePlatformAdmin, "", purgeEnterpriseRetention)
}

func getTaskDiagnostics(op *operation) (reply, error) {
	q, err := eventQueryValues(op.request.URL.RawQuery, "project_id", "workspace_id", "workbench_project_id", "workbench_workspace_id", "cursor", "limit")
	if err != nil {
		return reply{}, err
	}
	scope, err := op.operationsReadScope(q, workbenchSettingsRead)
	if err != nil {
		return reply{}, err
	}
	limit, err := eventPageLimit(q)
	if err != nil {
		return reply{}, err
	}
	position, err := decodeEventPosition(q.Get("cursor"))
	if err != nil {
		return reply{}, err
	}
	id := op.request.PathValue("id")
	if !validID(id) {
		return reply{}, errNotFound
	}
	args := []any{id, scope.ProjectID, scope.WorkspaceID}
	access := op.reportScopeFilter("t.project_id", "t.workspace_id", &args)
	t, err := scanAdminTask(op.row(op.adminTaskSelect()+` WHERE t.id=$1
		AND ($2='' OR t.project_id=$2) AND ($3='' OR t.workspace_id=$3) AND (`+access+`)`, args...))
	if err != nil {
		return reply{}, err
	}
	if op.authorize(Scope{t.ProjectID, t.WorkspaceID}, RolePlatformAdmin, RoleProjectAdmin) != nil {
		t.UserID = ""
	}
	diagnostic, err := op.taskDiagnostics(t, position, limit)
	return respond(200, diagnostic), err
}

func listEnterpriseAudit(op *operation) (reply, error) {
	q, err := eventQueryValues(op.request.URL.RawQuery, "project_id", "workspace_id", "action", "outcome",
		"reason_code", "task_id", "attempt_id", "from", "before", "q", "cursor", "limit", "workbench_workspace_id", "workbench_project_id")
	if err != nil {
		return reply{}, err
	}
	var scope Scope
	var selection *workbenchAuditSelection
	canonical, err := workbenchQueryScope(q)
	if err != nil {
		return reply{}, err
	}
	if canonical != nil {
		decision, err := op.authorizeWorkbench(workbenchAuditRead, *canonical)
		if err != nil {
			return reply{}, err
		}
		selected, err := op.workbenchAuditSelection(decision.Scope)
		if err != nil {
			return reply{}, err
		}
		selection = &selected
	} else {
		scope, err = op.queryScope()
		if err != nil {
			return reply{}, err
		}
	}
	filters, err := eventFiltersFromQuery(q)
	if err != nil {
		return reply{}, err
	}
	filterJSON, err := filters.databaseJSON()
	if err != nil {
		return reply{}, err
	}
	keyword, err := auditKeyword(q.Get("q"))
	if err != nil {
		return reply{}, err
	}
	limit, err := eventPageLimit(q)
	if err != nil {
		return reply{}, err
	}
	cursor, err := decodeEventPosition(q.Get("cursor"))
	if err != nil {
		return reply{}, err
	}
	var at, id any
	if cursor != nil {
		at, id = cursor.at, cursor.id
	}
	args := []any{filterJSON, scope.ProjectID, scope.WorkspaceID, keyword, at, id, limit + 1}
	var access string
	if selection != nil {
		encoded, err := json.Marshal(selection)
		if err != nil {
			return reply{}, err
		}
		args = append(args, string(encoded))
		access = workbenchAuditPredicate(fmt.Sprintf("$%d::jsonb", len(args)))
	} else {
		access = op.scopeFilter("e.project_id", "e.workspace_id", &args)
	}
	page, err := op.readAuditEventPage(args, access, limit)
	return respond(200, page), err
}

func createAuditExport(op *operation) (reply, error) {
	if _, err := eventQueryValues(op.request.URL.RawQuery); err != nil {
		return reply{}, err
	}
	var body struct {
		Scope          *Scope          `json:"scope"`
		WorkbenchScope *workbenchScope `json:"workbench_scope"`
		Query          eventFilters    `json:"query"`
		Snapshot       bool            `json:"snapshot"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if (body.Scope == nil) == (body.WorkbenchScope == nil) || body.Scope != nil && !body.Scope.valid() ||
		body.WorkbenchScope != nil && !body.WorkbenchScope.valid() {
		return reply{}, invalid("Provide one valid scope for audit export")
	}
	var selection *workbenchAuditSelection
	var eventScope Scope
	actor := op.actor.Actor
	if body.WorkbenchScope != nil {
		decision, err := op.authorizeWorkbench(PermissionAuditExport, *body.WorkbenchScope)
		if err != nil {
			return reply{}, err
		}
		selected, err := op.workbenchAuditSelection(decision.Scope)
		if err != nil {
			return reply{}, err
		}
		selection = &selected
		eventScope.WorkspaceID = decision.Scope.WorkspaceID
		if len(decision.AssignmentIDs) != 0 {
			actor.Role = RoleAuditor
			if op.hasWorkbenchAction(workbenchAssign) {
				actor.Role = RolePlatformAdmin
			}
		}
	} else {
		if err := op.authorize(*body.Scope); err != nil {
			return reply{}, err
		}
		eventScope = *body.Scope
		for _, grant := range op.adminGrants("") {
			if grant.Scope.covers(eventScope) {
				actor.Role = grant.Role
				break
			}
		}
	}
	if err := body.Query.validate(); err != nil {
		return reply{}, err
	}
	c, err := op.createAuditCheckpoint(body.Scope, selection, body.Query, body.Snapshot)
	if err != nil {
		return reply{}, err
	}
	_, err = op.exec(`INSERT INTO gateway_audit
		(at,action,outcome,project_id,workspace_id,user_id,task_id,attempt_id,node_id,tool_id,policy_version,
		 actor_kind,actor_id,actor_role,batch_id,window_start_at,cutoff_at)
		VALUES ($1,'audit.export','ok',$2,$3,'','','','','',0,$4,$5,$6,$7,$8,$9)`,
		op.now, eventScope.ProjectID, eventScope.WorkspaceID, actor.Kind, actor.ID, actor.Role, c.ID, body.Query.From, body.Query.Before)
	return respond(201, c), err
}

func (op *operation) authorizedCheckpoint() (auditCheckpoint, error) {
	id := op.request.PathValue("checkpoint_id")
	if !validID(id) {
		return auditCheckpoint{}, errNotFound
	}
	checkpoint, err := op.auditCheckpoint(id)
	if err != nil {
		return auditCheckpoint{}, err
	}
	if checkpoint.WorkbenchScope != nil {
		_, err := op.authorizeWorkbench(PermissionAuditExport, *checkpoint.WorkbenchScope)
		return checkpoint, err
	}
	return checkpoint, op.authorize(*checkpoint.Scope)
}

func getAuditExport(op *operation) (reply, error) {
	checkpoint, err := op.authorizedCheckpoint()
	if err != nil {
		return reply{}, err
	}
	q, err := eventQueryValues(op.request.URL.RawQuery, "limit", "cursor")
	if err != nil {
		return reply{}, err
	}
	limit, err := eventPageLimit(q)
	if err != nil {
		return reply{}, err
	}
	delivery, err := op.deliverAuditPage(checkpoint, q.Get("cursor"), limit)
	return respond(200, delivery), err
}

func acknowledgeAuditExport(op *operation) (reply, error) {
	checkpoint, err := op.authorizedCheckpoint()
	if err != nil {
		return reply{}, err
	}
	if _, err := eventQueryValues(op.request.URL.RawQuery); err != nil {
		return reply{}, err
	}
	var body struct {
		Cursor string `json:"cursor"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	checkpoint, err = op.acknowledgeAuditPage(checkpoint, body.Cursor)
	return respond(200, checkpoint), err
}

func purgeEnterpriseRetention(op *operation) (reply, error) {
	if err := op.authorize(Scope{}, RolePlatformAdmin); err != nil {
		return reply{}, err
	}
	if _, err := eventQueryValues(op.request.URL.RawQuery); err != nil {
		return reply{}, err
	}
	var body struct {
		Scope *Scope `json:"scope"`
		retentionCutoffs
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if body.Scope == nil || !body.Scope.valid() {
		return reply{}, invalid("A valid retention scope is required")
	}
	classes, err := body.retentionCutoffs.classes(op.now)
	if err != nil {
		return reply{}, err
	}
	id, err := randomID("purge-")
	if err != nil {
		return reply{}, err
	}
	report := retentionReport{BatchID: id, Scope: *body.Scope, Results: classes}
	actor := op.actor.Actor
	projectedActor := eventActor{Kind: actor.Kind, ID: actor.ID, Role: string(actor.Role)}
	if _, err := op.exec("SAVEPOINT gateway_retention"); err != nil {
		return reply{}, err
	}
	if err := op.purgeRetention(&report, body.Limit); err != nil {
		if _, rollbackErr := op.exec("ROLLBACK TO SAVEPOINT gateway_retention"); rollbackErr != nil {
			return reply{}, rollbackErr
		}
		if recordErr := op.recordRetention(report, projectedActor, "failed"); recordErr != nil {
			return reply{}, recordErr
		}
		log.Printf("gateway: retention batch %s could not complete (%T)", report.BatchID, err)
		return respond(500, map[string]*apiError{"error": errInternal}), nil
	}
	return respond(200, report), op.recordRetention(report, projectedActor, "expired")
}
