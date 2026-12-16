package gateway

import "slices"

// adminSessionView is GET /v1/admin/session: the named actor, the role
// assignments in force with their actions, and the Workspaces visible to them.
type adminSessionView struct {
	Actor       Actor               `json:"actor"`
	Assignments []sessionAssignment `json:"assignments"`
	Workspaces  []sessionWorkspace  `json:"workspaces"`
}

type sessionAssignment struct {
	RoleAssignment
	Actions []string `json:"actions"`
}

type sessionWorkspace struct {
	ID         string   `json:"id"`
	ProjectIDs []string `json:"project_ids"`
}

func (op *operation) adminSessionView() (adminSessionView, error) {
	actor := op.actor.Actor
	actor.Role = displayRole(op.actor.Assignments)
	view := adminSessionView{Actor: actor, Assignments: []sessionAssignment{}, Workspaces: []sessionWorkspace{}}
	for _, a := range op.actor.Assignments {
		actions := slices.Clone(workbenchRoleActions[a.Role])
		for _, permission := range a.Permissions {
			if !slices.Contains(actions, permission) {
				actions = append(actions, permission)
			}
		}
		view.Assignments = append(view.Assignments, sessionAssignment{a, actions})
	}
	rows, err := op.rows(`SELECT w.id,COALESCE(p.id,'') FROM gateway_workspaces w
		LEFT JOIN ` + managedProjectRows + ` p ON p.workspace_id=w.id ORDER BY w.id,p.id`)
	if err != nil {
		return view, err
	}
	defer rows.Close()
	for rows.Next() {
		var workspace, project string
		if err := rows.Scan(&workspace, &project); err != nil {
			return view, err
		}
		if !slices.ContainsFunc(op.actor.Assignments, func(a RoleAssignment) bool { return a.Scope.covers(Scope{WorkspaceID: workspace}) }) {
			continue
		}
		if len(view.Workspaces) == 0 || view.Workspaces[len(view.Workspaces)-1].ID != workspace {
			view.Workspaces = append(view.Workspaces, sessionWorkspace{ID: workspace, ProjectIDs: []string{}})
		}
		if project != "" && !op.revokedAction([]string{workbenchSettingsRead}, Scope{WorkspaceID: workspace, ProjectID: project}) {
			w := &view.Workspaces[len(view.Workspaces)-1]
			w.ProjectIDs = append(w.ProjectIDs, project)
		}
	}
	return view, rows.Err()
}
