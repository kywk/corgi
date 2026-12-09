package gateway

import "slices"

type workbenchSessionView struct {
	Assignments []workbenchSessionAssignment `json:"assignments"`
	Workspaces  []workbenchSessionWorkspace  `json:"workspaces"`
}

type workbenchSessionAssignment struct {
	workbenchAssignment
	Actions []string `json:"actions"`
}

type workbenchSessionWorkspace struct {
	ID           string                    `json:"id"`
	ProjectIDs   []string                  `json:"project_ids"`
	LegacyScopes []workbenchSessionMapping `json:"legacy_scopes"`
}

type workbenchSessionMapping struct {
	ProjectID   string `json:"project_id"`
	LegacyScope Scope  `json:"legacy_scope"`
}

// The v1 role is a presentation hint for Workbench-only sessions. Only
// source grants ever participate in a request's authorization.
func workbenchSessionRole(assignments []workbenchAssignment) Role {
	for _, candidate := range []struct {
		role   string
		legacy Role
	}{
		{workbenchSuperadmin, RolePlatformAdmin},
		{workbenchWorkspaceAdmin, RoleProjectAdmin},
		{workbenchWorkspaceManager, RoleOperator},
		{workbenchAIManager, RoleOperator},
		{workbenchBusinessManager, RoleAuditor},
		{workbenchAudit, RoleAuditor},
	} {
		if slices.ContainsFunc(assignments, func(a workbenchAssignment) bool { return a.Role == candidate.role }) {
			return candidate.legacy
		}
	}
	return ""
}

func (op *operation) workbenchSession() (*workbenchSessionView, error) {
	view := &workbenchSessionView{Assignments: []workbenchSessionAssignment{}, Workspaces: []workbenchSessionWorkspace{}}
	for _, a := range op.actor.workbenchAssignments {
		actions := append(slices.Clone(workbenchRoleActions[a.Role]), a.Permissions...)
		view.Assignments = append(view.Assignments, workbenchSessionAssignment{a, actions})
	}
	if !op.gateway.workbenchScopes {
		return view, nil
	}
	rows, err := op.rows(`SELECT w.id,COALESCE(p.id,'')
		FROM gateway_workspaces w LEFT JOIN gateway_projects p ON p.workspace_id=w.id ORDER BY w.id,p.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var workspace, project string
		if err := rows.Scan(&workspace, &project); err != nil {
			return nil, err
		}
		visible := slices.ContainsFunc(op.actor.workbenchAssignments, func(a workbenchAssignment) bool {
			return a.covers(workbenchScope{WorkspaceID: workspace})
		}) || slices.ContainsFunc(op.actor.Grants, func(g Grant) bool { return g.Scope.covers(Scope{ProjectID: project, WorkspaceID: workspace}) })
		if !visible {
			continue
		}
		if len(view.Workspaces) == 0 || view.Workspaces[len(view.Workspaces)-1].ID != workspace {
			view.Workspaces = append(view.Workspaces, workbenchSessionWorkspace{
				ID: workspace, ProjectIDs: []string{}, LegacyScopes: []workbenchSessionMapping{},
			})
		}
		if project != "" {
			w := &view.Workspaces[len(view.Workspaces)-1]
			w.ProjectIDs = append(w.ProjectIDs, project)
		}
	}
	return view, rows.Err()
}
