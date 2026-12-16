package gateway

import "strings"

// Ordinary projects may also be suspended. Check the projection flag.
func (op *operation) isSubproject(workspaceID, projectID string) (bool, error) {
	var child bool
	err := op.row(`SELECT EXISTS (SELECT FROM gateway_projects
		WHERE workspace_id=$1 AND id=$2 AND is_subproject)`, workspaceID, projectID).Scan(&child)
	return child, err
}

// The caller holds the parent row lock shared with subproject creation.
func (op *operation) checkParentArchive(p Project) error {
	var open bool
	if err := op.row(`SELECT EXISTS (SELECT FROM gateway_subprojects
		WHERE parent_workspace_id=$1 AND parent_project_id=$2 AND archived_at IS NULL)`,
		p.WorkspaceID, p.ID).Scan(&open); err != nil {
		return err
	}
	if open {
		return errState
	}
	return nil
}

// Match registered routes, never user-supplied URL prefixes. A local release
// can be prepared while suspended. Only a separate approval binds it to a
// requirement. Ordinary registration, setup and execution remain closed.
func (op *operation) subprojectResourceWrite(w string) bool {
	if !op.namedReleaseActor() {
		return false
	}
	_, path, ok := strings.Cut(op.request.Pattern, " /v1/admin/workspaces/{workspace_id}/projects/{project_id}/")
	if !ok {
		return false
	}
	manage := spAdminCanWrite(op, w) || op.can(workbenchPlatformPolicyWrite, Scope{})
	switch path {
	case "policy":
		return manage
	case "agents/{agent_id}":
		// Platform policy owners grant the local catalog entry. Workspace
		// administrators may customize only entries granted to this project.
		return manage
	case "subproject", "subproject/archive", "subproject-access", "subproject-access/{grantId}",
		"availability", "publications/{alias}/availability":
		return spAdminCanWrite(op, w)
	}
	return op.gate == workbenchPublish && manage &&
		(strings.HasPrefix(path, "agents/{agent_id}/drafts") || strings.HasPrefix(path, "publication/drafts"))
}

// The destination may not have a local projection yet. Check the exact
// Workspace role and project revocations without requiring that projection.
func (op *operation) canManageTransfer(w, p string) bool {
	return spAdminCanWrite(op, w) && !op.revokedAction(op.gate.actions(), Scope{WorkspaceID: w, ProjectID: p})
}
