package scheduler

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// LastProjectTasks returns the most recent submission for each requested project.
func LastProjectTasks(ctx context.Context, db *pgxpool.Pool, workspace string, projects []string) (map[string]time.Time, error) {
	if len(projects) == 0 {
		return nil, nil
	}
	rows, err := db.Query(ctx, `SELECT project_id,max(created_at) FROM scheduler_tasks
 WHERE workspace_id=$1 AND project_id=ANY($2::text[]) GROUP BY project_id`, workspace, projects)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]time.Time)
	for rows.Next() {
		var id string
		var at time.Time
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		result[id] = at.UTC()
	}
	return result, rows.Err()
}
