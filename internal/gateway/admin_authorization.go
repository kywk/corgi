package gateway

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/lib/pq"
)

// Gate is the authorization argument of g.route. It is empty (no credential),
// gateSession (any named or bootstrap administrator), gateConsumer (Project
// Key), gateNode (node credential) or a role action such as workbenchKeyIssue.
// An action gate may list alternatives joined by " or ".
type Gate string

const (
	gateSession  Gate = "admin.session"
	gateConsumer Gate = "consumer"
	gateNode     Gate = "node"
)

func (g Gate) admin() bool { return g != "" && g != gateConsumer && g != gateNode }

func (g Gate) actions() []string {
	if g == "" || g == gateSession || !g.admin() {
		return nil
	}
	return strings.Split(string(g), " or ")
}

type Actor struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Role string `json:"role,omitempty"`
}

// Scope is (workspace_id, project_id). The zero value is global and a
// Workspace-only scope covers every Project in that Workspace.
type Scope struct {
	WorkspaceID string   `json:"workspace_id,omitempty"`
	ProjectID   string   `json:"project_id,omitempty"`
	_           struct{} // keyed literals only: the v1 pair was (project, workspace)
}

func (s Scope) valid() bool {
	return (s.WorkspaceID == "" || validID(s.WorkspaceID)) && (s.ProjectID == "" || validID(s.ProjectID) && s.WorkspaceID != "")
}

// covers reports whether an assignment scope s contains a target scope.
func (s Scope) covers(target Scope) bool {
	return s.WorkspaceID == "" || s.WorkspaceID == target.WorkspaceID && (s.ProjectID == "" || s.ProjectID == target.ProjectID)
}

// RoleAssignment is a role, its scope and any extra permissions, from a
// stored assignment or a host-supplied admin identity.
type RoleAssignment struct {
	ID          string     `json:"id"`
	Role        string     `json:"role"`
	Scope       Scope      `json:"scope"`
	ActorID     string     `json:"actor_id,omitempty"`
	GroupID     string     `json:"group_id,omitempty"`
	Issuer      string     `json:"issuer,omitempty"`
	Permissions []string   `json:"permissions,omitempty"`
	Revision    int64      `json:"revision"`
	RevokedAt   *time.Time `json:"revoked_at,omitempty"`
}

type AdminIdentity struct {
	Actor       Actor            `json:"actor"`
	Assignments []RoleAssignment `json:"assignments"`
}

// AdminIdentityProvider returns a trusted actor and its current role
// assignments on each request. An empty identity defers to Gateway credentials.
type AdminIdentityProvider func(*http.Request) (AdminIdentity, error)

func (a RoleAssignment) allows(action string) bool {
	return slices.Contains(workbenchRoleActions[a.Role], action) || slices.Contains(a.Permissions, action)
}

func (a RoleAssignment) allowsAny(actions []string) bool {
	return slices.ContainsFunc(actions, a.allows)
}

func validAssignment(a RoleAssignment) bool {
	if len(workbenchRoleActions[a.Role]) == 0 || !a.Scope.valid() || a.Scope.ProjectID != "" {
		return false
	}
	if a.Role == workbenchSuperadmin && a.Scope.WorkspaceID != "" ||
		(a.Role == workbenchWorkspaceAdmin || a.Role == workbenchWorkspaceManager) && a.Scope.WorkspaceID == "" {
		return false
	}
	for _, permission := range a.Permissions {
		if a.Role != workbenchAudit || permission != PermissionAuditExport && permission != PermissionKeyLeakReport {
			return false
		}
	}
	return true
}

// displayRole is the highest-ranking role of an actor, for audit and session views.
func displayRole(assignments []RoleAssignment) string {
	for _, role := range []string{workbenchSuperadmin, workbenchAIManager, workbenchWorkspaceAdmin,
		workbenchWorkspaceManager, workbenchBusinessManager, workbenchAudit} {
		if slices.ContainsFunc(assignments, func(a RoleAssignment) bool { return a.Role == role }) {
			return role
		}
	}
	return ""
}

// bootstrapAssignment is what a bootstrap or emergency credential carries: the
// whole superadmin action set, globally.
func bootstrapAssignment() RoleAssignment {
	return RoleAssignment{ID: "bootstrap", Role: workbenchSuperadmin, Revision: 1}
}

func (op *operation) hasAction(action string) bool {
	actions := strings.Split(action, " or ")
	return slices.ContainsFunc(op.actor.Assignments, func(a RoleAssignment) bool { return a.allowsAny(actions) })
}

// revokedAction reports a per-action revocation (grant-revocations) of any of
// the actions covering the target scope.
func (op *operation) revokedAction(actions []string, scope Scope) bool {
	return slices.ContainsFunc(op.actor.actionRevocations, func(r actionRevocation) bool {
		return slices.Contains(actions, r.Action) && r.Scope.covers(scope)
	})
}

// assignmentsFor lists the assignments granting any of the actions on the target scope.
func (op *operation) assignmentsFor(actions []string, scope Scope) []RoleAssignment {
	if op.revokedAction(actions, scope) {
		return nil
	}
	var out []RoleAssignment
	for _, a := range op.actor.Assignments {
		if a.allowsAny(actions) && a.Scope.covers(scope) {
			out = append(out, a)
		}
	}
	return out
}

// authorize checks the action on a target scope. A missing action is 403; an
// action granted elsewhere, or a target that does not exist, is 404.
func (op *operation) authorize(gate Gate, scope Scope) error {
	_, err := op.decide(gate, scope)
	return err
}

func (op *operation) can(gate Gate, scope Scope) bool { return op.authorize(gate, scope) == nil }

// authorizeAdminPath applies an action gate to the Workspace and Project in the route path.
func (op *operation) authorizeAdminPath() error {
	if !op.gate.admin() || op.gate == gateSession {
		return nil
	}
	scope := Scope{WorkspaceID: op.request.PathValue("workspace_id"), ProjectID: op.request.PathValue("project_id")}
	// Only a scoped receipt can outlive the current projection. The transfer
	// handler independently checks the named admin, project denial and owner.
	if op.request.Pattern == "POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/transfers" {
		scope.ProjectID = ""
	}
	if scope == (Scope{}) {
		return nil
	}
	if err := op.authorize(op.gate, scope); err != nil {
		return err
	}
	if scope.ProjectID != "" && op.request.Method != http.MethodGet && op.request.Method != http.MethodHead {
		child, err := op.isSubproject(scope.WorkspaceID, scope.ProjectID)
		if err != nil {
			return err
		}
		if child && !op.subprojectResourceWrite(scope.WorkspaceID) {
			return errState
		}
	}
	return nil
}

// scopeFilter restricts rows before search, pagination or aggregation to the
// scopes on which the actor holds the action, intersected with any scope chosen
// by reportScope. The caller supplies SQL expressions for the two scope columns.
func (op *operation) scopeFilter(gate Gate, args *[]any, workspaceColumn, projectColumn string) string {
	actions := gate.actions()
	if gate == gateSession {
		actions = allActions
	}
	global, allowed := op.allowedWorkspaces(actions)
	var denied, projectWorkspaces, deniedProjects []string
	for _, r := range op.actor.actionRevocations {
		if !slices.Contains(actions, r.Action) {
			continue
		}
		if r.Scope.WorkspaceID == "" {
			return "FALSE"
		}
		if r.Scope.ProjectID == "" {
			denied = append(denied, r.Scope.WorkspaceID)
		} else {
			projectWorkspaces = append(projectWorkspaces, r.Scope.WorkspaceID)
			deniedProjects = append(deniedProjects, r.Scope.ProjectID)
		}
	}
	clauses := []string{}
	switch {
	case global:
		if len(denied) != 0 {
			*args = append(*args, pq.Array(denied))
			clauses = append(clauses, fmt.Sprintf("%s<>ALL($%d::text[])", workspaceColumn, len(*args)))
		}
	case len(allowed) == 0:
		return "FALSE"
	default:
		allowed = slices.DeleteFunc(allowed, func(id string) bool { return slices.Contains(denied, id) })
		*args = append(*args, pq.Array(allowed))
		clauses = append(clauses, fmt.Sprintf("%s=ANY($%d::text[])", workspaceColumn, len(*args)))
	}
	if len(deniedProjects) != 0 {
		*args = append(*args, pq.Array(projectWorkspaces), pq.Array(deniedProjects))
		clauses = append(clauses, fmt.Sprintf(`NOT EXISTS (
			SELECT 1 FROM unnest($%d::text[], $%d::text[]) AS denied(scope_workspace, scope_project)
			WHERE denied.scope_workspace=%s AND denied.scope_project=%s)`,
			len(*args)-1, len(*args), workspaceColumn, projectColumn))
	}
	if sel := op.selectedScope; sel != nil {
		if sel.WorkspaceID != "" {
			*args = append(*args, sel.WorkspaceID)
			clauses = append(clauses, fmt.Sprintf("%s=$%d", workspaceColumn, len(*args)))
		}
		if sel.ProjectID != "" {
			*args = append(*args, sel.ProjectID)
			clauses = append(clauses, fmt.Sprintf("%s=$%d", projectColumn, len(*args)))
		}
	}
	if len(clauses) == 0 {
		return "TRUE"
	}
	return strings.Join(clauses, " AND ")
}

// assignmentsWithRole lists the actor's assignments of the given roles, or
// all of them without roles.
func (op *operation) assignmentsWithRole(roles ...string) []RoleAssignment {
	var out []RoleAssignment
	for _, a := range op.actor.Assignments {
		if len(roles) == 0 || slices.Contains(roles, a.Role) {
			out = append(out, a)
		}
	}
	return out
}

// allowedWorkspaces reports whether any of the actions is held globally or, if
// not, the Workspaces on which it is held.
func (op *operation) allowedWorkspaces(actions []string) (bool, []string) {
	var ids []string
	for _, a := range op.actor.Assignments {
		if !a.allowsAny(actions) {
			continue
		}
		if a.Scope.WorkspaceID == "" {
			return true, nil
		}
		if !slices.Contains(ids, a.Scope.WorkspaceID) {
			ids = append(ids, a.Scope.WorkspaceID)
		}
	}
	return false, ids
}

// actorRevoked reports whether a named actor has lost any of the actions on
// the scope through a per-action revocation. It re-reads the table so that a
// stored review is checked against the present state.
func (op *operation) actorRevoked(actorID string, actions []string, scope Scope) (bool, error) {
	revocations, err := op.actionRevocations(actorID)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(revocations, func(r actionRevocation) bool {
		return slices.Contains(actions, r.Action) && r.Scope.covers(scope)
	}), nil
}

// reviewAuthorityActive re-verifies that a stored approver still holds the
// action on the scope through the credential or LDAP session that approved.
func (op *operation) reviewAuthorityActive(actorID string, action Gate, scope Scope, credentialID, configID string, groups []string) (bool, error) {
	revoked, err := op.actorRevoked(actorID, action.actions(), scope)
	if err != nil || revoked {
		return false, err
	}
	if credentialID != "" {
		var hash []byte
		err := op.row(`SELECT token_hash FROM gateway_bootstrap_credentials WHERE id=$1 AND actor_id=$2
			AND purpose='emergency' AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>$3)`,
			credentialID, actorID, op.now).Scan(&hash)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return err == nil && op.gateway.configuredCredential(hash, "emergency"), err
	}
	if configID == "" {
		return true, nil
	}
	ldap := op.gateway.ldap
	if ldap == nil || configID != ldap.configID {
		return false, nil
	}
	assignments, err := op.currentAssignments(actorID, groups, true)
	return slices.ContainsFunc(assignments, func(a RoleAssignment) bool {
		return a.allowsAny(action.actions()) && a.Scope.covers(scope)
	}), err
}
