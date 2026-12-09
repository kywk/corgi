package gateway

import "log"

func (g *Gateway) enterpriseDiagnosticsRoutes() {
	g.route("GET /v1/admin/tasks/{id}/diagnostics", workbenchSettingsRead, "", getTaskDiagnostics)
	g.route("GET /v1/admin/tasks/{id}/agent-configuration", workbenchSettingsRead, "", getTaskAgentConfiguration)
	g.route("GET /v1/admin/audit/events", workbenchAuditRead, "", listEnterpriseAudit)
	g.route("POST /v1/admin/audit/exports", PermissionAuditExport, "", createAuditExport)
	g.route("GET /v1/admin/audit/exports/{checkpoint_id}", PermissionAuditExport, "", getAuditExport)
	g.route("POST /v1/admin/audit/exports/{checkpoint_id}/ack", PermissionAuditExport, "", acknowledgeAuditExport)
	g.route("POST /v1/admin/retention/purge", workbenchPlatformPolicyWrite, "", purgeEnterpriseRetention)
}

func getTaskDiagnostics(op *operation) (reply, error) {
	q, err := eventQueryValues(op.request.URL.RawQuery, "project_id", "workspace_id", "cursor", "limit")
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
	t, err := op.readAdminTask(q)
	if err != nil {
		return reply{}, err
	}
	if !op.can(workbenchProjectWrite, Scope{WorkspaceID: t.WorkspaceID, ProjectID: t.ProjectID}) {
		t.UserID = ""
	}
	diagnostic, err := op.taskDiagnostics(t, position, limit)
	return respond(200, diagnostic), err
}

func listEnterpriseAudit(op *operation) (reply, error) {
	q, err := eventQueryValues(op.request.URL.RawQuery, "project_id", "workspace_id", "action", "outcome",
		"reason_code", "task_id", "attempt_id", "from", "before", "q", "cursor", "limit")
	if err != nil {
		return reply{}, err
	}
	scope, err := op.reportScope(q, workbenchAuditRead)
	if err != nil {
		return reply{}, err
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
	access := op.reportRowFilter(workbenchAuditRead, &args, "e.workspace_id", "e.project_id")
	page, err := op.readAuditEventPage(args, access, limit)
	return respond(200, page), err
}

func createAuditExport(op *operation) (reply, error) {
	if _, err := eventQueryValues(op.request.URL.RawQuery); err != nil {
		return reply{}, err
	}
	var body struct {
		Scope    *Scope       `json:"scope"`
		Query    eventFilters `json:"query"`
		Snapshot bool         `json:"snapshot"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if body.Scope == nil || !body.Scope.valid() {
		return reply{}, invalid("Provide a valid scope for audit export")
	}
	scope := *body.Scope
	if err := op.authorizeAuditExport(scope); err != nil {
		return reply{}, err
	}
	if err := body.Query.validate(); err != nil {
		return reply{}, err
	}
	c, err := op.createAuditCheckpoint(scope, body.Query, body.Snapshot)
	if err != nil {
		return reply{}, err
	}
	actor := op.actor.Actor
	_, err = op.exec(`INSERT INTO gateway_audit
		(at,action,outcome,project_id,workspace_id,user_id,task_id,attempt_id,node_id,tool_id,policy_version,
		 actor_kind,actor_id,actor_role,batch_id,window_start_at,cutoff_at)
		VALUES ($1,'audit.export','ok',$2,$3,'','','','','',0,$4,$5,$6,$7,$8,$9)`,
		op.now, scope.ProjectID, scope.WorkspaceID, actor.Kind, actor.ID, actor.Role, c.ID, body.Query.From, body.Query.Before)
	return respond(201, c), err
}

func (op *operation) authorizeAuditExport(scope Scope) error {
	if err := op.authorizeWholeScope(workbenchAuditRead, scope); err != nil {
		return err
	}
	return op.authorizeWholeScope(PermissionAuditExport, scope)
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
	return checkpoint, op.authorizeAuditExport(checkpoint.Scope)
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
	if err := op.authorize(workbenchPlatformPolicyWrite, Scope{}); err != nil {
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
	if err := op.requireExistingScope(*body.Scope); err != nil {
		return reply{}, err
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
