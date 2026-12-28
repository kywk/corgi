package reader

import (
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	m "github.com/whippet/corgi/internal/monitoring"
)

// Keep each time predicate independently indexable. UNION deduplicates only
// narrow task IDs within one consumer before expanding full dispatch history.
const windowSQL = `WITH keys AS (
 SELECT p.workspace_id,p.project_id,k.task_id
 FROM unnest($1::text[],$2::text[]) p(workspace_id,project_id)
 CROSS JOIN LATERAL (`

const windowKeys = `
 SELECT task_id FROM monitoring_task_facts
 WHERE workspace_id=p.workspace_id AND project_id=p.project_id AND accepted_at >= $3 AND accepted_at < $4
 UNION
 SELECT task_id FROM monitoring_task_facts
 WHERE workspace_id=p.workspace_id AND project_id=p.project_id AND completed_at >= $3 AND completed_at < $4
 UNION
 SELECT task_id FROM monitoring_attempt_facts
 WHERE workspace_id=p.workspace_id AND project_id=p.project_id AND dispatched_at >= $3 AND dispatched_at < $4
 UNION
 SELECT task_id FROM monitoring_attempt_facts
 WHERE workspace_id=p.workspace_id AND project_id=p.project_id AND ended_at >= $3 AND ended_at < $4`

const activeStatuses = `('submitted','working','input-required','auth-required')`

const activeKeys = `
 UNION
 SELECT task_id FROM monitoring_task_facts
 WHERE workspace_id=p.workspace_id AND project_id=p.project_id AND completed_at IS NULL
 AND status IN ` + activeStatuses + ` AND accepted_at < $3
 UNION
 SELECT task_id FROM monitoring_attempt_facts
 WHERE workspace_id=p.workspace_id AND project_id=p.project_id AND ended_at IS NULL AND dispatched_at < $3`

const windowFilter = `
WHERE ($5='' OR t.source_project_id=$5) AND ($6='' OR t.group_id=$6)` + factOrder

// Anchor all relatives to an existing, authorized root. A missing root must
// not disclose children pointing at an arbitrary ID.
const detailSQL = `WITH root AS (
 SELECT task_id,parent_task_id FROM monitoring_task_facts
 WHERE workspace_id=$1 AND project_id=$2 AND task_id=$3
), keys AS (
 SELECT $1::text workspace_id,$2::text project_id,task_id FROM root
 UNION SELECT $1,$2,parent_task_id FROM root
 UNION SELECT $1,$2,c.task_id FROM root r JOIN monitoring_task_facts c
 ON c.workspace_id=$1 AND c.project_id=$2 AND c.parent_task_id=r.task_id
)` + factsSQL + factOrder

const factsSQL = factColumns + "t.deadline" + factRows

// Match ExpiryReaper's lifetime clock, including queueing and retries.
// Only probe scheduler rows for active facts within the authorized keys.
const liveDeadline = `coalesce(t.deadline, CASE WHEN t.completed_at IS NULL AND t.status IN ` + activeStatuses + ` THEN (
 SELECT s.created_at + $7::bigint * interval '1 microsecond'
 FROM scheduler_tasks s
 WHERE (s.workspace_id,s.project_id,s.task_id,s.publication_project_id)
     = (t.workspace_id,t.project_id,t.task_id,t.source_project_id)
 AND s.status IN ('submitted','working','input-required')
) END)`

const factColumns = `
SELECT t.workspace_id,t.project_id,t.task_id,t.source_project_id,coalesce(t.parent_task_id,''),
 t.target,t.revision,coalesce(t.group_id,''),t.accepted_at,t.completed_at,t.status NOT IN ` + activeStatuses + `,t.outcome,t.queue_ms,
 t.queued_at,`

const factRows = `,greatest(t.updated_at,a.updated_at),
 coalesce(a.attempt_id,''),coalesce(a.agent_id,''),coalesce(a.agent_version,''),
 coalesce(a.skill_version,''),coalesce(a.harness_version,''),a.dispatched_at,a.started_at,a.ended_at,
 coalesce(a.outcome,''),coalesce(a.reason,''),coalesce(a.is_first,false),coalesce(a.retry,false),coalesce(a.reassigned,false)` + factFrom

const factFrom = `
FROM keys JOIN monitoring_task_facts t USING(workspace_id,project_id,task_id)
LEFT JOIN monitoring_attempt_facts a USING(workspace_id,project_id,task_id,source_project_id)
`

const factOrder = ` ORDER BY t.workspace_id,t.project_id,t.task_id,a.dispatched_at,a.attempt_id`

// push doubles capacity. append grows large slices by a quarter, which copies
// long histories several times.
func push[T any](s []T, v T) []T {
	if len(s) == cap(s) {
		s = slices.Grow(s, max(64, len(s)))
	}
	return append(s, v)
}

func (r *Result) loadFacts(ctx context.Context, tx pgx.Tx, sql string, args ...any) error {
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	f := &r.Facts
	for rows.Next() {
		var t m.TaskFact
		var a m.AttemptFact
		var completed, queued, deadline, dispatch, start, end pgtype.Timestamptz
		var updated time.Time
		if err := rows.Scan(&t.WorkspaceID, &t.ProjectID, &t.TaskID, &t.SourceProjectID, &t.ParentTaskID,
			&t.Target, &t.Revision, &t.GroupID, &t.AcceptedAt, &completed, &t.Inactive, &t.Outcome, &t.QueueMS, &queued, &deadline, &updated,
			&a.AttemptID, &a.Agent.AgentID, &a.Versions.Agent, &a.Versions.Skill, &a.Versions.Harness,
			&dispatch, &start, &end, &a.Outcome, &a.Reason, &a.First, &a.Retry, &a.Reassigned); err != nil {
			return err
		}
		if updated.After(f.UpdatedAt) {
			f.UpdatedAt = updated
		}
		if n := len(f.Tasks); n == 0 || f.Tasks[n-1].TaskKey != t.TaskKey {
			t.CompletedAt, t.QueuedAt, t.Deadline = completed.Time, queued.Time, deadline.Time
			f.Tasks = push(f.Tasks, t)
		}
		if dispatch.Valid {
			a.TaskKey = t.TaskKey
			a.Agent.WorkspaceID, a.Agent.SourceProjectID = t.WorkspaceID, t.SourceProjectID
			a.DispatchedAt, a.StartedAt, a.EndedAt = dispatch.Time, start.Time, end.Time
			f.Attempts = push(f.Attempts, a)
		}
	}
	return rows.Err()
}
