package gateway

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/lib/pq"
)

const (
	RoleOperator Role = "operator"
	RoleAuditor  Role = "auditor"

	PermissionAuditExport        = "audit.export"
	PermissionKeyLeakReport      = "key.leak.report"
	PermissionWorkflowApprove    = "workflow.approve"
	PermissionAgentLifecycleRead = "agent.lifecycle.read"
	PermissionAgentLifecycleEdit = "agent.lifecycle.edit"
	PermissionEvaluationRead     = "agent.evaluation.read"
	PermissionEvaluationRun      = "agent.evaluation.run"

	adminSession     Role = "admin.session"
	adminScopeRead   Role = "admin.scope.read"
	adminTaskRead    Role = "admin.task.read"
	adminAuditRead   Role = "admin.audit.read"
	adminAuditExport Role = "admin.audit.export"
	adminCostRead    Role = "admin.cost.read"
)

type Actor struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Role Role   `json:"role,omitempty"`
}

type Scope struct {
	ProjectID   string `json:"project_id,omitempty"`
	WorkspaceID string `json:"workspace_id,omitempty"`
}

func (s Scope) valid() bool {
	return (s.ProjectID == "" && s.WorkspaceID == "") ||
		(validID(s.ProjectID) && (s.WorkspaceID == "" || validID(s.WorkspaceID)))
}

func (s Scope) covers(target Scope) bool {
	return s.ProjectID == "" || s.ProjectID == target.ProjectID &&
		(s.WorkspaceID == "" || s.WorkspaceID == target.WorkspaceID)
}

type Grant struct {
	Role        Role     `json:"role"`
	Scope       Scope    `json:"scope"`
	Permissions []string `json:"permissions,omitempty"`
	workbench   bool
}

type AdminIdentity struct {
	Actor  Actor   `json:"actor"`
	Grants []Grant `json:"grants"`
}

// AdminIdentityProvider returns a trusted actor and its current grants on each request.
// An empty identity defers to the v1 host identity provider.
type AdminIdentityProvider func(*http.Request) (AdminIdentity, error)

var adminRoles = []Role{RolePlatformAdmin, RoleProjectAdmin, RoleOperator, RoleAuditor}

func rolesForGate(gate Role) []Role {
	switch gate {
	case adminSession, adminScopeRead:
		return adminRoles
	case adminTaskRead:
		return []Role{RolePlatformAdmin, RoleProjectAdmin, RoleOperator}
	case adminAuditRead, adminAuditExport:
		return []Role{RolePlatformAdmin, RoleProjectAdmin, RoleAuditor}
	case RoleProjectAdmin, adminCostRead:
		return []Role{RolePlatformAdmin, RoleProjectAdmin}
	case RolePlatformAdmin:
		return []Role{RolePlatformAdmin}
	}
	return nil
}

func validGrant(g Grant) bool {
	if !slices.Contains(adminRoles, g.Role) || !g.Scope.valid() ||
		g.Role == RoleProjectAdmin && g.Scope.ProjectID == "" {
		return false
	}
	for _, permission := range g.Permissions {
		var gate Role
		switch permission {
		case PermissionAuditExport:
			gate = adminAuditRead
		case PermissionKeyLeakReport:
			if g.Role != RoleAuditor {
				return false
			}
			continue
		case PermissionWorkflowApprove:
			gate = RoleProjectAdmin
		case PermissionAgentLifecycleRead:
			if g.Role != RolePlatformAdmin && g.Role != RoleAuditor {
				return false
			}
			continue
		case PermissionAgentLifecycleEdit, PermissionEvaluationRead, PermissionEvaluationRun:
			gate = RolePlatformAdmin
		}
		if !slices.Contains(rolesForGate(gate), g.Role) {
			return false
		}
	}
	return true
}

func mergeGrants(grants []Grant) []Grant {
	merged := make([]Grant, 0, len(grants))
	type grantKey struct {
		Role
		Scope
	}
	indices := make(map[grantKey]int, len(grants))
	for _, g := range grants {
		key := grantKey{g.Role, g.Scope}
		i, found := indices[key]
		if !found {
			i = len(merged)
			indices[key] = i
			merged = append(merged, Grant{Role: g.Role, Scope: g.Scope})
		}
		for _, permission := range g.Permissions {
			if !slices.Contains(merged[i].Permissions, permission) {
				merged[i].Permissions = append(merged[i].Permissions, permission)
			}
		}
	}
	slices.SortFunc(merged, func(a, b Grant) int {
		if order := slices.Index(adminRoles, a.Role) - slices.Index(adminRoles, b.Role); order != 0 {
			return order
		}
		if order := strings.Compare(a.Scope.ProjectID, b.Scope.ProjectID); order != 0 {
			return order
		}
		return strings.Compare(a.Scope.WorkspaceID, b.Scope.WorkspaceID)
	})
	return merged
}

func firstAdminRole(grants []Grant) Role {
	if len(grants) == 0 {
		return ""
	}
	return grants[0].Role
}

func (op *operation) adminGrants(permission string, roles ...Role) []Grant {
	if op.gate == adminAuditExport && permission == "" {
		permission = PermissionAuditExport
	}
	allowed := rolesForGate(op.gate)
	var grants []Grant
	add := func(g Grant) {
		if len(roles) != 0 && !slices.Contains(roles, g.Role) {
			return
		}
		if permission != "" && !slices.Contains(g.Permissions, permission) {
			return
		}
		grants = append(grants, g)
	}
	for _, grant := range op.actor.Grants {
		if grant.Role == RolePlatformAdmin && slices.Contains(allowed, grant.Role) {
			add(grant)
		}
	}
	if op.hasWorkbenchAction(workbenchAssign) && slices.Contains(allowed, RolePlatformAdmin) {
		add(Grant{Role: RolePlatformAdmin, workbench: true, Permissions: []string{
			PermissionAuditExport, PermissionWorkflowApprove, PermissionAgentLifecycleRead, PermissionAgentLifecycleEdit,
			PermissionEvaluationRead, PermissionEvaluationRun,
		}})
	}
	for _, grant := range op.actor.Grants {
		if grant.Role != RolePlatformAdmin && slices.Contains(allowed, grant.Role) {
			add(grant)
		}
	}
	for _, grant := range op.workbenchGrants {
		add(grant)
	}
	return grants
}

func (op *operation) authorize(scope Scope, roles ...Role) error {
	return op.authorizePermission("", scope, roles...)
}

func (op *operation) authorizePermission(permission string, scope Scope, roles ...Role) error {
	grants := op.adminGrants(permission, roles...)
	if len(grants) == 0 {
		if len(roles) == 0 && op.hasWorkbenchRouteAction() {
			return errNotFound
		}
		return errForbidden
	}
	if scope.ProjectID == "" && scope.WorkspaceID != "" {
		return errNotFound
	}
	for _, g := range grants {
		if g.Scope.covers(scope) {
			return nil
		}
	}
	return errNotFound
}

func (op *operation) projectVisible(id string) bool {
	for _, g := range op.adminGrants("") {
		if g.Scope.ProjectID == "" || g.Scope.ProjectID == id {
			return true
		}
	}
	return false
}

func (op *operation) authorizeAdminPath() error {
	if op.gate != RolePlatformAdmin && op.gate != RoleProjectAdmin {
		return nil
	}
	scope := Scope{op.request.PathValue("project_id"), op.request.PathValue("workspace_id")}
	if scope.ProjectID == "" && op.gate == RoleProjectAdmin {
		// A project-admin route using a resource ID instead of an explicit scope
		// must authorize the stored scope in its handler.
		return nil
	}
	if err := op.authorize(scope); err != nil {
		if op.workbenchAccess.action == workbenchKeyIssue && slices.ContainsFunc(op.workbenchGrants, func(g Grant) bool { return g.Scope.ProjectID == scope.ProjectID }) {
			return nil // Key handlers recheck every stored or requested allowlist member.
		}
		return err
	}
	for _, g := range op.adminGrants("") {
		if g.Scope.covers(scope) {
			op.actor.Role = g.Role
			op.actor.Actor.Role = g.Role
			break
		}
	}
	return nil
}

// scopeFilter restricts rows before search, pagination or aggregation. Column
// names are SQL expressions owned by the caller. Scope values are parameters.
// An empty workspace column selects projects visible through any of their workspaces.
func (op *operation) scopeFilter(projectColumn, workspaceColumn string, args *[]any, roles ...Role) string {
	projects, workspaces := []string{}, []string{}
	for _, g := range op.adminGrants("", roles...) {
		if g.Scope.ProjectID == "" {
			return "TRUE"
		}
		projects = append(projects, g.Scope.ProjectID)
		workspaces = append(workspaces, g.Scope.WorkspaceID)
	}
	if len(projects) == 0 {
		return "FALSE"
	}
	*args = append(*args, pq.Array(projects))
	if workspaceColumn == "" {
		return fmt.Sprintf("%s=ANY($%d::text[])", projectColumn, len(*args))
	}
	*args = append(*args, pq.Array(workspaces))
	return fmt.Sprintf(`EXISTS (SELECT 1 FROM unnest($%d::text[],$%d::text[]) AS grant_scope(grant_project,grant_workspace)
		WHERE grant_project=%s AND (grant_workspace='' OR grant_workspace=%s))`,
		len(*args)-1, len(*args), projectColumn, workspaceColumn)
}

func (op *operation) projectFilter() (string, error) {
	id := op.request.URL.Query().Get("project_id")
	if id == "" {
		return "", nil
	}
	if !op.projectVisible(id) {
		return "", errNotFound
	}
	if !validID(id) {
		return "", invalid("Invalid project_id")
	}
	return id, nil
}

func (op *operation) queryScope() (Scope, error) {
	project, err := op.projectFilter()
	if err != nil {
		return Scope{}, err
	}
	scope := Scope{project, op.request.URL.Query().Get("workspace_id")}
	if !scope.valid() {
		return Scope{}, invalid("workspace_id requires a valid project_id")
	}
	if scope.WorkspaceID != "" {
		return scope, op.authorize(scope)
	}
	return scope, nil
}

func (op *operation) requireExistingScope(scope Scope) error {
	if scope.ProjectID == "" {
		return nil
	}
	var exists bool
	if err := op.row(`SELECT EXISTS (SELECT 1 FROM gateway_projects p WHERE p.id=$1 AND
		($2='' OR EXISTS (SELECT 1 FROM gateway_workspaces w WHERE w.project_id=p.id AND w.id=$2)))`,
		scope.ProjectID, scope.WorkspaceID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return errNotFound
	}
	return nil
}
