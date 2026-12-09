package gateway

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"

	"github.com/lib/pq"
)

// workbenchScope contains canonical IDs, with Workspace as the parent. Scope
// continues to represent the v1 Project/Workspace pair on existing routes.
type workbenchScope struct {
	WorkspaceID string `json:"workspace_id,omitempty"`
	ProjectID   string `json:"project_id,omitempty"`
}

func (s workbenchScope) valid() bool {
	return (s.WorkspaceID == "" || validID(s.WorkspaceID)) && (s.ProjectID == "" || validID(s.ProjectID))
}

const (
	workbenchSuperadmin       = "superadmin"
	workbenchAIManager        = "ai manager"
	workbenchWorkspaceAdmin   = "workspace admin"
	workbenchWorkspaceManager = "workspace manager"
	workbenchBusinessManager  = "business manager"
	workbenchAudit            = "audit"

	workbenchAssign       = "roles.assign"
	workbenchSession      = "session.revoke"
	workbenchProviderRead = "provider.read"
	workbenchProjectWrite = "project.write"
	workbenchAgentWrite   = "agent.write"
	workbenchHarnessWrite = "harness.write"
	workbenchSkillWrite   = "skill.write"
	workbenchPublish      = "release.publish"
	workbenchEvaluate     = "evaluation.run"
	workbenchKeyIssue     = "key.issue"
	workbenchBudgetWrite  = "budget.write"
	workbenchStatistics   = "statistics.read"
	workbenchCostRead     = "cost.read"
	workbenchSettingsRead = "settings.read"
	workbenchAuditRead    = "audit.read"

	workbenchGovernanceSettingsWrite = "governance.settings.write"
	workbenchKeyApprove              = "key.approve"
	workbenchKeySuspend              = "key.suspend"
	workbenchKeyReview               = "key.review"
)

var workbenchRoleActions = map[string][]string{
	workbenchSuperadmin: {
		workbenchAssign, workbenchSession, "platform.policy.write", workbenchProviderRead, "provider.settings.write",
		"provider.grant.write", workbenchProjectWrite, workbenchAgentWrite, "group.write", workbenchHarnessWrite,
		workbenchSkillWrite, workbenchPublish, workbenchEvaluate, workbenchKeyIssue, workbenchBudgetWrite,
		"model.price.write", workbenchStatistics, workbenchCostRead, workbenchSettingsRead, workbenchAuditRead, PermissionAuditExport,
		rudyDiagnoseModel, PermissionKeyLeakReport, workbenchGovernanceSettingsWrite, workbenchKeyApprove, workbenchKeySuspend, workbenchKeyReview,
	},
	workbenchAIManager: {workbenchProviderRead, "provider.grant.write", rudyDiagnoseModel},
	workbenchWorkspaceAdmin: {
		workbenchProjectWrite, workbenchAgentWrite, "group.write", workbenchHarnessWrite, workbenchSkillWrite,
		workbenchPublish, workbenchEvaluate, workbenchKeyIssue, workbenchBudgetWrite, workbenchStatistics, workbenchCostRead, workbenchSettingsRead,
		rudyDiagnoseModel, workbenchKeyApprove, workbenchKeySuspend, workbenchKeyReview,
	},
	workbenchWorkspaceManager: {workbenchAgentWrite, "group.write", workbenchHarnessWrite, workbenchSkillWrite, workbenchPublish, workbenchEvaluate, rudyDiagnoseModel},
	workbenchBusinessManager:  {workbenchStatistics, workbenchCostRead, workbenchSettingsRead, rudyDiagnoseModel},
	workbenchAudit:            {workbenchAuditRead},
}

func (a workbenchAssignment) allows(action string) bool {
	return slices.Contains(workbenchRoleActions[a.Role], action) || slices.Contains(a.Permissions, action)
}

func (a workbenchAssignment) covers(scope workbenchScope) bool {
	return a.Scope.WorkspaceID == "" || a.Scope.WorkspaceID == scope.WorkspaceID
}

func (op *operation) resolveWorkbenchScope(scope workbenchScope) (workbenchScope, error) {
	if scope == (workbenchScope{}) {
		return scope, nil
	}
	if !scope.valid() || !op.gateway.workbenchScopes {
		return scope, errNotFound
	}
	if scope.ProjectID != "" {
		err := op.row(`SELECT workspace_id FROM gateway_workbench_projects
			WHERE id=$1 AND ($2='' OR workspace_id=$2)`, scope.ProjectID, scope.WorkspaceID).Scan(&scope.WorkspaceID)
		return scope, missing(err)
	}
	var id string
	err := op.row(`SELECT id FROM gateway_workbench_workspaces WHERE id=$1`, scope.WorkspaceID).Scan(&id)
	return scope, missing(err)
}

// Only v1 global grants bridge into canonical actions. Finer v1 grants retain
// their original entry points and boundaries, including project-wide exports.
func (op *operation) legacyGlobalWorkbenchAction(action string) bool {
	for _, grant := range op.actor.Grants {
		if grant.Scope != (Scope{}) {
			continue
		}
		switch action {
		case workbenchAuditRead, PermissionAuditExport:
			if slices.Contains(rolesForGate(adminAuditRead), grant.Role) &&
				(action != PermissionAuditExport || slices.Contains(grant.Permissions, PermissionAuditExport)) {
				return true
			}
		case workbenchEvaluate:
			if grant.Role == RolePlatformAdmin && slices.Contains(grant.Permissions, PermissionEvaluationRead) &&
				slices.Contains(grant.Permissions, PermissionEvaluationRun) {
				return true
			}
		default:
			if grant.Role == RolePlatformAdmin && slices.Contains(workbenchRoleActions[workbenchSuperadmin], action) {
				return true
			}
		}
	}
	return false
}

type workbenchDecision struct {
	Action        string         `json:"action"`
	Scope         workbenchScope `json:"scope"`
	AssignmentIDs []string       `json:"assignment_ids"`
	ReasonCode    string         `json:"reason_code"`
}

func (op *operation) authorizeWorkbench(action string, scope workbenchScope) (workbenchDecision, error) {
	return decideWorkbench(op.actor.workbenchAssignments, action, scope, op.legacyGlobalWorkbenchAction(action), op.resolveWorkbenchScope)
}

func decideWorkbench(assignments []workbenchAssignment, action string, scope workbenchScope, legacy bool,
	resolve func(workbenchScope) (workbenchScope, error)) (workbenchDecision, error) {
	decision := workbenchDecision{Action: action, Scope: scope, AssignmentIDs: []string{}}
	if !legacy && !slices.ContainsFunc(assignments, func(a workbenchAssignment) bool { return a.allows(action) }) {
		return decision, errForbidden
	}
	resolved, err := resolve(scope)
	if err != nil {
		return decision, err
	}
	decision.Scope = resolved
	for _, assignment := range assignments {
		if assignment.allows(action) && assignment.covers(resolved) {
			decision.AssignmentIDs = append(decision.AssignmentIDs, assignment.ID)
		}
	}
	if len(decision.AssignmentIDs) != 0 {
		decision.ReasonCode = "role_assignment"
	} else if legacy {
		decision.ReasonCode = "legacy_global_grant"
	} else {
		return decision, errNotFound
	}
	return decision, nil
}

func getWorkbenchEffectivePermission(op *operation) (reply, error) {
	q, err := eventQueryValues(op.request.URL.RawQuery, "action", "workspace_id", "project_id")
	if err != nil {
		return reply{}, err
	}
	action := q.Get("action")
	scope := workbenchScope{WorkspaceID: q.Get("workspace_id"), ProjectID: q.Get("project_id")}
	if !validID(action) || !scope.valid() || q.Has("workspace_id") && scope.WorkspaceID == "" || q.Has("project_id") && scope.ProjectID == "" {
		return reply{}, invalid("An action and valid scope are required")
	}
	decision, err := op.authorizeWorkbench(action, scope)
	return respond(http.StatusOK, decision), err
}

func workbenchQueryScope(q url.Values) (*workbenchScope, error) {
	if !q.Has("workbench_workspace_id") && !q.Has("workbench_project_id") {
		return nil, nil
	}
	scope := workbenchScope{WorkspaceID: q.Get("workbench_workspace_id"), ProjectID: q.Get("workbench_project_id")}
	if !scope.valid() || q.Has("project_id") || q.Has("workspace_id") ||
		q.Has("workbench_workspace_id") && (scope.WorkspaceID == "" || len(q["workbench_workspace_id"]) != 1) ||
		q.Has("workbench_project_id") && (scope.ProjectID == "" || len(q["workbench_project_id"]) != 1) {
		return nil, invalid("Provide one valid scope")
	}
	return &scope, nil
}

func (op *operation) reportScope(q url.Values, action string) (Scope, error) {
	canonical, err := workbenchQueryScope(q)
	if err != nil {
		return Scope{}, err
	}
	if canonical != nil {
		decision, err := op.authorizeWorkbench(action, *canonical)
		if err != nil {
			return Scope{}, err
		}
		op.workbenchReportScope = &decision.Scope
		return Scope{}, nil
	}
	scope, err := op.queryScope()
	if err != nil {
		return scope, err
	}
	return scope, op.requireExistingScope(scope)
}

func (op *operation) reportScopeFilter(projectColumn, workspaceColumn string, args *[]any) string {
	if op.workbenchReportScope == nil {
		return op.scopeFilter(projectColumn, workspaceColumn, args)
	}
	*args = append(*args, op.workbenchReportScope.WorkspaceID, op.workbenchReportScope.ProjectID)
	return fmt.Sprintf(`EXISTS (SELECT 1 FROM gateway_workbench_scope_mappings m
		WHERE m.legacy_project_id=%s AND m.legacy_workspace_id=%s AND m.workspace_id=$%d
		AND ($%d='' OR m.project_id=$%d))`, projectColumn, workspaceColumn, len(*args)-1, len(*args), len(*args))
}

type workbenchRouteAccess struct {
	action       string
	role         Role
	projectWide  bool
	alternatives []string
}

func workbenchWorkspaceRoute(action string, role Role, alternatives ...string) workbenchRouteAccess {
	return workbenchRouteAccess{action: action, role: role, alternatives: alternatives}
}

func workbenchProjectRoute(action string, role Role, alternatives ...string) workbenchRouteAccess {
	return workbenchRouteAccess{action: action, role: role, projectWide: true, alternatives: alternatives}
}

func (access workbenchRouteAccess) allows(a workbenchAssignment) bool {
	return a.allows(access.action) || slices.ContainsFunc(access.alternatives, a.allows)
}

// A Workbench grant can enter an opted-in v1 handler only as the exact mapped
// legacy pair. A handler affecting an entire legacy Project needs all its
// pairs, including configured Workspace IDs that have yet to be mapped.
func (op *operation) workbenchLegacyGrants(access workbenchRouteAccess, projectID string) ([]Grant, error) {
	if !op.gateway.workbenchScopes || access.action == "" {
		return nil, nil
	}
	var workspaceIDs []string
	global := false
	for _, assignment := range op.actor.workbenchAssignments {
		if !access.allows(assignment) {
			continue
		}
		if assignment.Scope.WorkspaceID == "" {
			global = true
			break
		}
		workspaceIDs = append(workspaceIDs, assignment.Scope.WorkspaceID)
	}
	if !global && len(workspaceIDs) == 0 {
		return nil, nil
	}
	if global && (access.action == workbenchAuditRead || access.action == PermissionAuditExport) {
		grant := Grant{Role: RoleAuditor, workbench: true}
		if access.action == PermissionAuditExport {
			grant.Permissions = []string{PermissionAuditExport}
		}
		return []Grant{grant}, nil
	}
	const allowedMappings = `WITH allowed AS (
		SELECT legacy_project_id, legacy_workspace_id FROM gateway_workbench_scope_mappings
		WHERE ($1 OR workspace_id=ANY($2::text[])) AND ($3='' OR legacy_project_id=$3)
	) `
	query := allowedMappings + `SELECT legacy_project_id, legacy_workspace_id FROM allowed`
	if access.projectWide {
		query = allowedMappings + `SELECT p.id, '' FROM gateway_projects p
		WHERE EXISTS (SELECT 1 FROM allowed a WHERE a.legacy_project_id=p.id)
		AND NOT EXISTS (
			SELECT 1 FROM (
				SELECT w.id FROM gateway_workspaces w WHERE w.project_id=p.id
				UNION SELECT jsonb_array_elements_text(NULLIF(p.limits->'workspace_ids','null'::jsonb))
			) AS w(id) WHERE NOT EXISTS (
				SELECT 1 FROM allowed a WHERE a.legacy_project_id=p.id AND a.legacy_workspace_id=w.id
			)
		)`
	}
	rows, err := op.rows(query, global, pq.Array(workspaceIDs), projectID)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (Grant, error) {
		grant := Grant{Role: access.role, workbench: true}
		switch access.action {
		case PermissionAuditExport:
			grant.Permissions = []string{PermissionAuditExport}
		case workbenchEvaluate:
			grant.Permissions = []string{PermissionEvaluationRead, PermissionEvaluationRun}
		}
		err := row.Scan(&grant.Scope.ProjectID, &grant.Scope.WorkspaceID)
		return grant, err
	})
}

func (op *operation) hasWorkbenchAction(action string) bool {
	return slices.ContainsFunc(op.actor.workbenchAssignments, func(a workbenchAssignment) bool { return a.allows(action) })
}

func (op *operation) hasWorkbenchRouteAction() bool {
	return slices.ContainsFunc(op.actor.workbenchAssignments, op.workbenchAccess.allows)
}

func (op *operation) workbenchReviewAuthorized(actorID string, scope Scope, access workbenchRouteAccess) (bool, error) {
	assignments, err := op.currentWorkbenchAssignments(actorID, nil, false)
	if err != nil {
		return false, err
	}
	if access.role == RolePlatformAdmin {
		return slices.ContainsFunc(assignments, func(a workbenchAssignment) bool { return a.Role == workbenchSuperadmin }), nil
	}
	reviewer := *op
	reviewer.actor.workbenchAssignments = assignments
	grants, err := reviewer.workbenchLegacyGrants(access, scope.ProjectID)
	return slices.ContainsFunc(grants, func(grant Grant) bool { return grant.Scope.covers(scope) }), err
}
