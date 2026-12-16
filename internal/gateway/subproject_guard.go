package gateway

// SP1 permits subproject access only through the parent. Suspended ordinary
// projects can still be managed, so status alone cannot identify a child.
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
