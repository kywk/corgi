package identity

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// Assignments lists the roles of one administrator in active workspaces.
func (s *Store) Assignments(ctx context.Context, user string) ([]Assignment, error) {
	rows, err := s.pool.Query(ctx, `SELECT workspace_id,project_id,role FROM (
 SELECT workspace_id,'' AS project_id,role FROM identity_workspace_members WHERE user_id=$1
 UNION ALL SELECT workspace_id,project_id,role FROM identity_project_roles WHERE user_id=$1) a
 JOIN identity_workspaces w USING(workspace_id) WHERE w.enabled ORDER BY 1,2`, user)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Assignment, error) {
		var a Assignment
		return a, row.Scan(&a.WorkspaceID, &a.ProjectID, &a.Role)
	})
}
