package gateway

import (
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/lib/pq"
)

type workbenchAssignment struct {
	ID          string         `json:"id"`
	Role        string         `json:"role"`
	Scope       workbenchScope `json:"scope"`
	ActorID     string         `json:"actor_id,omitempty"`
	GroupID     string         `json:"group_id,omitempty"`
	Issuer      string         `json:"issuer,omitempty"`
	Permissions []string       `json:"permissions,omitempty"`
	Revision    int64          `json:"revision"`
	RevokedAt   *time.Time     `json:"revoked_at,omitempty"`
}

const workbenchAssignmentFields = `a.id,a.role,a.workspace_id,COALESCE(a.actor_id,''),COALESCE(a.group_id,''),
	COALESCE(a.issuer,''),a.audit_export,a.key_leak_report,a.revision,a.revoked_at`

func scanWorkbenchAssignment(row scanner) (workbenchAssignment, error) {
	var a workbenchAssignment
	var export, report bool
	err := row.Scan(&a.ID, &a.Role, &a.Scope.WorkspaceID, &a.ActorID, &a.GroupID, &a.Issuer, &export, &report, &a.Revision, &a.RevokedAt)
	if export {
		a.Permissions = append(a.Permissions, PermissionAuditExport)
	}
	if report {
		a.Permissions = append(a.Permissions, PermissionKeyLeakReport)
	}
	asUTC(a.RevokedAt)
	return a, missing(err)
}

func (g *Gateway) workbenchRoutes() {
	g.route("GET /v1/admin/workbench/role-assignments", RolePlatformAdmin, "", listWorkbenchAssignments)
	g.route("PUT /v1/admin/workbench/role-assignments/{assignment_id}", RolePlatformAdmin, "auth.assignment.put", putWorkbenchAssignment)
	g.route("POST /v1/admin/workbench/role-assignments/{assignment_id}/revoke", RolePlatformAdmin, "auth.assignment.revoke", revokeWorkbenchAssignment)
	g.route("PUT /v1/admin/workbench/actors/{actor_id}/role-assignments/{assignment_id}/revocation", RolePlatformAdmin, "auth.assignment.actor", setWorkbenchActorRevocation)
	g.route("GET /v1/admin/workbench/effective-permissions", adminSession, "", getWorkbenchEffectivePermission)
}

func (op *operation) workbenchAssignment(id string) (workbenchAssignment, error) {
	return scanWorkbenchAssignment(op.row(`SELECT `+workbenchAssignmentFields+`
		FROM gateway_workbench_role_assignments a WHERE a.id=$1`, id))
}

func listWorkbenchAssignments(op *operation) (reply, error) {
	rows, err := op.rows(`SELECT ` + workbenchAssignmentFields + ` FROM gateway_workbench_role_assignments a ORDER BY a.id`)
	if err != nil {
		return reply{}, err
	}
	assignments, err := collect(rows, scanWorkbenchAssignment)
	return respond(http.StatusOK, map[string][]workbenchAssignment{"assignments": assignments}), err
}

// Workbench group mappings are tied to the signed issuer and the most recent
// verified group observation. A cookie can only use groups approved at login.
func (op *operation) currentWorkbenchAssignments(actorID string, sessionGroups []string, requireSessionGroup bool) ([]workbenchAssignment, error) {
	if op.gateway.oidc == nil {
		return nil, nil
	}
	rows, err := op.rows(`SELECT `+workbenchAssignmentFields+`
		FROM gateway_admin_actors u JOIN gateway_workbench_role_assignments a ON (
			a.actor_id=u.id OR (a.issuer=u.issuer AND a.group_id=ANY(u.workbench_groups) AND u.workbench_client_id=$3
			AND (NOT $4 OR a.group_id=ANY($5::text[])))
		) WHERE u.id=$1 AND u.issuer=$2 AND a.revoked_at IS NULL AND NOT EXISTS (
			SELECT 1 FROM gateway_workbench_assignment_revocations r WHERE r.assignment_id=a.id AND r.actor_id=u.id
		) ORDER BY a.id`, actorID, op.gateway.oidc.issuer, op.gateway.oidc.oauth.ClientID, requireSessionGroup, pq.Array(sessionGroups))
	if err != nil {
		return nil, err
	}
	return collect(rows, scanWorkbenchAssignment)
}

func (op *operation) workbenchHasVerifiedAdmin() (bool, error) {
	if op.gateway.oidc == nil {
		return false, nil
	}
	var exists bool
	err := op.row(`SELECT EXISTS (
		SELECT 1 FROM gateway_admin_actors u JOIN gateway_workbench_role_assignments a ON (
			a.actor_id=u.id OR (a.issuer=u.issuer AND a.group_id=ANY(u.workbench_groups) AND u.workbench_client_id=$2)
		) WHERE u.issuer=$1 AND NOT u.workbench_pending_identity AND a.role='superadmin' AND a.revoked_at IS NULL
		AND NOT EXISTS (SELECT 1 FROM gateway_workbench_assignment_revocations r WHERE r.assignment_id=a.id AND r.actor_id=u.id)
	)`, op.gateway.oidc.issuer, op.gateway.oidc.oauth.ClientID).Scan(&exists)
	return exists, err
}

var errLastWorkbenchAdmin = &apiError{http.StatusConflict, "last_superadmin", "At least one verified Workbench superadmin must remain"}

// The Gateway transaction serializes this check with changes from other
// Gateway instances. Without verified membership, a group is not a fallback.
func (op *operation) preserveWorkbenchAdmin(previouslyAvailable bool) error {
	if !previouslyAvailable {
		return nil
	}
	available, err := op.workbenchHasVerifiedAdmin()
	if err == nil && !available {
		return errLastWorkbenchAdmin
	}
	return err
}

func (op *operation) auditWorkbenchAssignment(a workbenchAssignment, actorID, reason, code string) {
	op.event.WorkspaceID = a.Scope.WorkspaceID
	op.event.ResourceID, op.event.TargetActorID = a.ID, actorID
	op.event.Revision, op.event.PreviousRevision = a.Revision, a.Revision-1
	op.event.Reason, op.event.ReasonCode = reason, code
}

func putWorkbenchAssignment(op *operation) (reply, error) {
	id := op.request.PathValue("assignment_id")
	var body struct {
		Role        string          `json:"role"`
		Scope       *workbenchScope `json:"scope"`
		ActorID     string          `json:"actor_id"`
		Subject     string          `json:"subject"`
		GroupID     string          `json:"group_id"`
		Permissions []string        `json:"permissions"`
		Reason      string          `json:"reason"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	reason := strings.TrimSpace(body.Reason)
	if !validID(id) || !validLabel(reason, 512) || body.Scope == nil || !body.Scope.valid() || body.Scope.ProjectID != "" ||
		len(workbenchRoleActions[body.Role]) == 0 || body.Role == workbenchSuperadmin && body.Scope.WorkspaceID != "" ||
		(body.Role == workbenchWorkspaceAdmin || body.Role == workbenchWorkspaceManager) && body.Scope.WorkspaceID == "" {
		return reply{}, invalid("A valid assignment ID, role, scope and reason are required")
	}
	permissions, err := ids(body.Permissions)
	if err != nil || len(permissions) != len(body.Permissions) || len(permissions) != 0 &&
		(body.Role != workbenchAudit || !subset(permissions, []string{PermissionAuditExport, PermissionKeyLeakReport})) {
		return reply{}, invalid("Only audit assignments accept audit.export and key.leak.report")
	}
	sources := 0
	for _, source := range []string{body.ActorID, body.Subject, body.GroupID} {
		if source != "" {
			sources++
		}
	}
	if sources != 1 || body.ActorID != "" && !validID(body.ActorID) || body.GroupID != "" && !validLabel(body.GroupID, 512) ||
		body.Subject != "" && !validLabel(body.Subject, 255) {
		return reply{}, invalid("Provide exactly one actor_id, OIDC subject or group_id")
	}
	if _, err := op.resolveWorkbenchScope(*body.Scope); err != nil {
		return reply{}, err
	}
	if op.gateway.oidc == nil {
		return reply{}, errState
	}
	a := workbenchAssignment{ID: id, Role: body.Role, Scope: *body.Scope, ActorID: body.ActorID, GroupID: body.GroupID,
		Permissions: permissions, Revision: 1}
	if body.GroupID != "" {
		a.Issuer = op.gateway.oidc.issuer
	} else if body.Subject != "" {
		actorID, err := op.upsertOIDCActor(body.Subject, true)
		if err != nil {
			return reply{}, err
		}
		a.ActorID = actorID
	} else if err := op.row(`SELECT id FROM gateway_admin_actors WHERE id=$1 AND issuer=$2`,
		a.ActorID, op.gateway.oidc.issuer).Scan(&a.ActorID); err != nil {
		return reply{}, missing(err)
	}
	old, err := op.workbenchAssignment(id)
	switch err {
	case nil:
		if old.Role != a.Role || old.Scope != a.Scope || old.ActorID != a.ActorID || old.GroupID != a.GroupID || old.Issuer != a.Issuer ||
			!slices.Equal(old.Permissions, a.Permissions) {
			return reply{}, errConflict
		}
		if old.RevokedAt == nil {
			op.event.Action = ""
			return respond(http.StatusOK, old), nil
		}
		a.Revision = old.Revision + 1
		op.auditWorkbenchAssignment(a, a.ActorID, reason, "restored")
		_, err = op.exec(`UPDATE gateway_workbench_role_assignments SET revoked_at=NULL,revision=$2 WHERE id=$1`, id, a.Revision)
		return respond(http.StatusOK, a), err
	case errNotFound:
		op.auditWorkbenchAssignment(a, a.ActorID, reason, "assigned")
		_, err = op.exec(`INSERT INTO gateway_workbench_role_assignments (id,role,actor_id,issuer,group_id,workspace_id,audit_export,key_leak_report)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, a.ID, a.Role, nilID(a.ActorID), nilID(a.Issuer), nilID(a.GroupID), a.Scope.WorkspaceID,
			slices.Contains(a.Permissions, PermissionAuditExport), slices.Contains(a.Permissions, PermissionKeyLeakReport))
		return respond(http.StatusCreated, a), err
	default:
		return reply{}, err
	}
}

func revokeWorkbenchAssignment(op *operation) (reply, error) {
	var body struct {
		Reason string `json:"reason"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	reason := strings.TrimSpace(body.Reason)
	if !validLabel(reason, 512) {
		return reply{}, invalid("A revocation reason is required")
	}
	a, err := op.workbenchAssignment(op.request.PathValue("assignment_id"))
	if err != nil {
		return reply{}, err
	}
	if a.RevokedAt != nil {
		op.event.Action = ""
		return respond(http.StatusNoContent, nil), nil
	}
	available := false
	if a.Role == workbenchSuperadmin {
		available, err = op.workbenchHasVerifiedAdmin()
		if err != nil {
			return reply{}, err
		}
	}
	if _, err := op.exec(`UPDATE gateway_workbench_role_assignments SET revoked_at=$2,revision=revision+1 WHERE id=$1`, a.ID, op.now); err != nil {
		return reply{}, err
	}
	if err := op.preserveWorkbenchAdmin(available); err != nil {
		return reply{}, err
	}
	a.Revision++
	op.auditWorkbenchAssignment(a, a.ActorID, reason, "revoked")
	return respond(http.StatusNoContent, nil), nil
}

func setWorkbenchActorRevocation(op *operation) (reply, error) {
	actorID := op.request.PathValue("actor_id")
	var body struct {
		Revoked *bool  `json:"revoked"`
		Reason  string `json:"reason"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	reason := strings.TrimSpace(body.Reason)
	if body.Revoked == nil || !validLabel(reason, 512) {
		return reply{}, invalid("revoked and a reason are required")
	}
	a, err := op.workbenchAssignment(op.request.PathValue("assignment_id"))
	if err != nil {
		return reply{}, err
	}
	if a.GroupID == "" {
		return reply{}, errNotFound
	}
	if err := op.row(`SELECT id FROM gateway_admin_actors WHERE id=$1 AND issuer=$2`, actorID, a.Issuer).Scan(&actorID); err != nil {
		return reply{}, missing(err)
	}
	available := false
	if *body.Revoked && a.Role == workbenchSuperadmin {
		available, err = op.workbenchHasVerifiedAdmin()
		if err != nil {
			return reply{}, err
		}
	}
	code := "restored"
	query := `DELETE FROM gateway_workbench_assignment_revocations WHERE assignment_id=$1 AND actor_id=$2`
	if *body.Revoked {
		code = "revoked"
		query = `INSERT INTO gateway_workbench_assignment_revocations (assignment_id,actor_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`
	}
	result, err := op.exec(query, a.ID, actorID)
	if err != nil {
		return reply{}, err
	}
	if changed, _ := result.RowsAffected(); changed == 0 {
		op.event.Action = ""
		return respond(http.StatusNoContent, nil), nil
	}
	if err := op.preserveWorkbenchAdmin(available); err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`UPDATE gateway_workbench_role_assignments SET revision=revision+1 WHERE id=$1`, a.ID); err != nil {
		return reply{}, err
	}
	a.Revision++
	op.auditWorkbenchAssignment(a, actorID, reason, code)
	return respond(http.StatusNoContent, nil), nil
}

func (op *operation) upsertOIDCActor(subject string, provisioned bool) (string, error) {
	id, err := randomID("actor-oidc-")
	if err != nil {
		return "", err
	}
	err = op.row(`INSERT INTO gateway_admin_actors (id,issuer,subject,workbench_pending_identity) VALUES ($1,$2,$3,$4)
		ON CONFLICT (issuer,subject) DO UPDATE SET subject=excluded.subject RETURNING id`,
		id, op.gateway.oidc.issuer, subject, provisioned).Scan(&id)
	return id, err
}

func (op *operation) approvedOIDCGroups(claims []string) ([]string, error) {
	approved := []string{}
	if len(claims) == 0 {
		return approved, nil
	}
	rows, err := op.rows(`SELECT DISTINCT group_id FROM gateway_workbench_role_assignments
		WHERE issuer=$1 AND group_id=ANY($2::text[])`, op.gateway.oidc.issuer, pq.Array(claims))
	if err != nil {
		return nil, err
	}
	groups, err := collect(rows, func(row scanner) (string, error) {
		var id string
		err := row.Scan(&id)
		return id, err
	})
	if err != nil {
		return nil, err
	}
	for _, group := range claims {
		if len(op.gateway.oidc.groups[group]) > 0 || slices.Contains(groups, group) {
			approved = append(approved, group)
		}
	}
	return approved, nil
}

func (op *operation) identifyOIDCActor(subject string, approved []string) (string, bool, error) {
	var id string
	err := op.row(`SELECT id FROM gateway_admin_actors WHERE issuer=$1 AND subject=$2`, op.gateway.oidc.issuer, subject).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		if len(approved) == 0 {
			return "", false, errForbidden
		}
		id, err = op.upsertOIDCActor(subject, false)
		return id, false, err
	}
	return id, err == nil, err
}
