package gateway

import (
	"net/http"
	"net/url"
	"slices"
)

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

	workbenchPlatformPolicyWrite     = "platform.policy.write"
	workbenchProviderSettingsWrite   = "provider.settings.write"
	workbenchProviderGrantWrite      = "provider.grant.write"
	workbenchGroupWrite              = "group.write"
	workbenchModelPriceWrite         = "model.price.write"
	workbenchWorkspaceWrite          = "workspace.write"
	workbenchEventSubscriptionWrite  = "event.subscription.write"
	workbenchWorkflowApprove         = "workflow.approve"
	workbenchGovernanceSettingsWrite = "governance.settings.write"
	workbenchKeyApprove              = "key.approve"
	workbenchKeySuspend              = "key.suspend"
	workbenchKeyReview               = "key.review"

	PermissionAuditExport   = "audit.export"
	PermissionKeyLeakReport = "key.leak.report"
)

// workbenchRoleActions is the single role-to-action table. It matches
// contracts/fixtures/project-workbench/rbac/workbench.json, which a contract
// test and TestRoleActionsMatchContract both replay.
var workbenchRoleActions = map[string][]string{
	workbenchSuperadmin: {
		workbenchAssign, workbenchSession, workbenchPlatformPolicyWrite, workbenchProviderRead, workbenchProviderSettingsWrite,
		workbenchProviderGrantWrite, workbenchProjectWrite, workbenchAgentWrite, workbenchGroupWrite, workbenchHarnessWrite,
		workbenchSkillWrite, workbenchPublish, workbenchEvaluate, workbenchKeyIssue, workbenchBudgetWrite,
		workbenchModelPriceWrite, workbenchStatistics, workbenchCostRead, workbenchSettingsRead, workbenchAuditRead, PermissionAuditExport,
		rudyDiagnoseModel, PermissionKeyLeakReport, workbenchWorkspaceWrite, workbenchKeyApprove, workbenchKeySuspend, workbenchKeyReview,
		workbenchEventSubscriptionWrite, workbenchGovernanceSettingsWrite, workbenchWorkflowApprove,
		"registration.read", "registration.preview", "registration.test", "instance.read", "registration.decide", "binding.manage", "resource.manage", "binding.export", "resource.export",
	},
	workbenchAIManager: {workbenchProviderRead, workbenchProviderGrantWrite, rudyDiagnoseModel},
	workbenchWorkspaceAdmin: {
		workbenchProjectWrite, workbenchAgentWrite, workbenchGroupWrite, workbenchHarnessWrite, workbenchSkillWrite,
		workbenchPublish, workbenchEvaluate, workbenchKeyIssue, workbenchBudgetWrite, workbenchStatistics, workbenchCostRead, workbenchSettingsRead,
		rudyDiagnoseModel, workbenchKeyApprove, workbenchKeySuspend, workbenchKeyReview, workbenchWorkflowApprove,
		"registration.read", "registration.preview", "registration.test", "instance.read", "registration.decide", "binding.manage", "resource.manage", "binding.export", "resource.export",
	},
	workbenchWorkspaceManager: {workbenchAgentWrite, workbenchGroupWrite, workbenchHarnessWrite, workbenchSkillWrite, workbenchPublish, workbenchEvaluate, rudyDiagnoseModel,
		"registration.read", "registration.preview", "registration.test", "instance.read"},
	workbenchBusinessManager: {workbenchStatistics, workbenchCostRead, workbenchSettingsRead, rudyDiagnoseModel},
	workbenchAudit:           {workbenchAuditRead, workbenchKeyReview},
}

type workbenchDecision struct {
	Action        string   `json:"action"`
	Scope         Scope    `json:"scope"`
	AssignmentIDs []string `json:"assignment_ids"`
	ReasonCode    string   `json:"reason_code"`
}

// Historical tasks and costs keep their original project FK. Use this relation
// only for current management views, before counting or paginating rows.
const managedProjectRows = `(SELECT p.* FROM gateway_projects p
 WHERE NOT p.is_subproject OR EXISTS (
 SELECT FROM gateway_subprojects s JOIN gateway_subproject_epochs e USING(project_id,workspace_id,epoch)
 WHERE s.workspace_id=p.workspace_id AND s.project_id=p.id AND e.ended_at IS NULL))`

// resolveScope checks that the Workspace, or Workspace and Project, exists.
// The Workspace and Project APIs own creation; this is only a read.
func (op *operation) resolveScope(scope Scope) (Scope, error) {
	if scope == (Scope{}) {
		return scope, nil
	}
	if !scope.valid() {
		return scope, errNotFound
	}
	var found bool
	var err error
	if scope.ProjectID != "" {
		projects := managedProjectRows
		// Task endpoints authorize the original Workspace even after a transfer.
		// Their row filters still enforce current assignments and revocations.
		if op.request != nil {
			switch op.request.Pattern {
			case "GET /v1/admin/tasks", "GET /v1/admin/tasks/{id}", "GET /v1/admin/tasks/{id}/diagnostics", "GET /v1/admin/tasks/{id}/agent-configuration":
				projects = "gateway_projects"
			}
		}
		err = op.row(`SELECT EXISTS (SELECT 1 FROM `+projects+` p WHERE workspace_id=$1 AND id=$2)`, scope.WorkspaceID, scope.ProjectID).Scan(&found)
	} else {
		err = op.row(`SELECT EXISTS (SELECT 1 FROM gateway_workspaces WHERE id=$1)`, scope.WorkspaceID).Scan(&found)
	}
	if err != nil {
		return scope, err
	}
	if !found {
		return scope, errNotFound
	}
	return scope, nil
}

// decide is the one authorization decision: the action must be held by some
// assignment (otherwise 403); the target must exist and be covered by an
// assignment holding it and not be revoked for the actor (otherwise 404).
func (op *operation) decide(gate Gate, scope Scope) (workbenchDecision, error) {
	actions := gate.actions()
	decision := workbenchDecision{Action: string(gate), Scope: scope, AssignmentIDs: []string{}}
	if gate == gateSession {
		// Any role assignment: the caller narrows by the scope alone.
		actions = allActions
	} else if len(actions) == 0 || !op.hasAction(string(gate)) {
		return decision, errForbidden
	}
	if len(op.actor.Assignments) == 0 {
		return decision, errForbidden
	}
	resolved, err := op.resolveScope(scope)
	if err != nil {
		return decision, err
	}
	decision.Scope = resolved
	if op.revokedAction(actions, resolved) {
		// A per-action revocation takes the action away from the actor in this scope.
		return decision, errForbidden
	}
	covering := op.assignmentsFor(actions, resolved)
	if len(covering) == 0 {
		return decision, errNotFound
	}
	for _, a := range covering {
		decision.AssignmentIDs = append(decision.AssignmentIDs, a.ID)
	}
	decision.ReasonCode = "role_assignment"
	return decision, nil
}

func getEffectivePermission(op *operation) (reply, error) {
	q, err := eventQueryValues(op.request.URL.RawQuery, "action", "workspace_id", "project_id")
	if err != nil {
		return reply{}, err
	}
	action := q.Get("action")
	scope := Scope{WorkspaceID: q.Get("workspace_id"), ProjectID: q.Get("project_id")}
	if !validID(action) || !scope.valid() || q.Has("workspace_id") && scope.WorkspaceID == "" || q.Has("project_id") && scope.ProjectID == "" {
		return reply{}, invalid("An action and valid scope are required")
	}
	decision, err := op.decide(Gate(action), scope)
	return respond(http.StatusOK, decision), err
}

// reportScope reads the optional workspace_id and project_id query, authorizes
// the action on it and, once chosen, limits scopeFilter to it. Without a query
// scope the filter spans every Workspace holding the action.
func (op *operation) reportScope(q url.Values, gate Gate) (Scope, error) {
	scope := Scope{WorkspaceID: q.Get("workspace_id"), ProjectID: q.Get("project_id")}
	if q.Has("workspace_id") && (scope.WorkspaceID == "" || len(q["workspace_id"]) != 1) ||
		q.Has("project_id") && (scope.ProjectID == "" || len(q["project_id"]) != 1) || !scope.valid() {
		return Scope{}, invalid("Provide one valid workspace_id, and workspace_id with project_id")
	}
	if scope == (Scope{}) {
		if !op.hasAction(string(gate)) {
			return scope, errForbidden
		}
		return scope, nil
	}
	if err := op.authorize(gate, scope); err != nil {
		return Scope{}, err
	}
	op.selectedScope = &scope
	return scope, nil
}

// queryScope is reportScope on the request's own query.
func (op *operation) queryScope(gate Gate) (Scope, error) {
	return op.reportScope(op.request.URL.Query(), gate)
}

// actorMay reports whether a named actor, found by ID, holds the action on the
// scope today. Reviews and approvals use it for people other than the requester.
func (op *operation) actorMay(actorID string, gate Gate, scope Scope) (bool, error) {
	assignments, err := op.currentAssignments(actorID, nil, false)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(assignments, func(a RoleAssignment) bool {
		return a.allowsAny(gate.actions()) && a.Scope.covers(scope)
	}), nil
}

var allActions = func() []string {
	var all []string
	for _, actions := range workbenchRoleActions {
		for _, a := range actions {
			if !slices.Contains(all, a) {
				all = append(all, a)
			}
		}
	}
	return all
}()

func (op *operation) requireExistingScope(scope Scope) error {
	_, err := op.resolveScope(scope)
	return err
}
