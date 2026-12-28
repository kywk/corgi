package reader

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// The freshness stamp describes the whole window, as it does for other reports.
const updatedSQL = windowSQL + windowKeys + `) k)
SELECT max(greatest(t.updated_at,a.updated_at))` + factFrom + `
WHERE ($5='' OR t.source_project_id=$5) AND ($6='' OR t.group_id=$6)`

// Ties sort by byte order, matching Go string comparison in the report.
func pageSQL(p Page) string {
	clock, direction := "accepted_at", ""
	if p.Completed {
		clock = "completed_at"
	}
	if p.Descending {
		direction = " DESC"
	}
	return windowSQL + `
 SELECT task_id FROM monitoring_task_facts
 WHERE workspace_id=p.workspace_id AND project_id=p.project_id AND ` + clock + ` >= $3 AND ` + clock + ` < $4
 AND ($5='' OR source_project_id=$5) AND ($6='' OR group_id=$6)
 AND ($7='' OR target=$7) AND ($8='' OR outcome=$8)
 ORDER BY ` + clock + direction + `,task_id COLLATE "C" LIMIT $9) k)` + factsSQL + factOrder
}

func (r *Result) loadPage(ctx context.Context, tx pgx.Tx, p projects, q Query) error {
	args := []any{p.workspaces, p.ids, q.Range.Start, q.Range.End, q.SourceProjectID, q.GroupID}
	var updated pgtype.Timestamptz
	if err := tx.QueryRow(ctx, updatedSQL, args...).Scan(&updated); err != nil {
		return err
	}
	if err := r.loadFacts(ctx, tx, pageSQL(*q.Page), append(args, q.Page.Target, q.Page.Outcome, q.Page.Limit)...); err != nil {
		return err
	}
	r.Facts.UpdatedAt = updated.Time
	return nil
}
