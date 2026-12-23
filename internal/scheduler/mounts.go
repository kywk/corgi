package scheduler

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/whippet/corgi/internal/mount"
)

// Execution is one attempt of a task by one Agent of the published revision.
type Execution struct {
	TaskKey
	PublicationProjectID, Alias string
	Revision                    int64
	AgentID, AttemptID          string
}

type executor interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

// RecordMounts keeps which versions an attempt was given. Call it in the
// transaction that creates the attempt.
func RecordMounts(ctx context.Context, tx pgx.Tx, run Execution, list []mount.Resource) error {
	if len(list) == 0 {
		return nil
	}
	raw, err := json.Marshal(mount.Loading(list))
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO scheduler_task_resources
 (workspace_id,project_id,task_id,attempt_id,agent_id,resource_project_id,position,resource_id,resource_version,sha256)
 SELECT $1,$2,$3,$4,$5,$6,item.position,item.value->>'resourceId',(item.value->>'revision')::bigint,item.value->>'sha256'
 FROM jsonb_array_elements($7::jsonb) WITH ORDINALITY item(value,position)`,
		run.WorkspaceID, run.ProjectID, run.TaskID, run.AttemptID, run.AgentID, run.PublicationProjectID, string(raw))
	return err
}

// CopyMounts repeats the record of the previous attempt. It serves an upstream
// that continued a paused task without receiving a new message.
func CopyMounts(ctx context.Context, tx pgx.Tx, run Execution) error {
	_, err := tx.Exec(ctx, `INSERT INTO scheduler_task_resources
 (workspace_id,project_id,task_id,attempt_id,agent_id,resource_project_id,position,resource_id,resource_version,sha256,confirmed_at)
 SELECT r.workspace_id,r.project_id,r.task_id,$4,r.agent_id,r.resource_project_id,r.position,r.resource_id,r.resource_version,r.sha256,r.confirmed_at
 FROM scheduler_task_resources r WHERE r.workspace_id=$1 AND r.project_id=$2 AND r.task_id=$3 AND r.agent_id=$5 AND r.attempt_id=(
  SELECT a.attempt_id FROM scheduler_task_attempts a WHERE a.workspace_id=$1 AND a.project_id=$2 AND a.task_id=$3 AND a.attempt_id<>$4
  ORDER BY a.created_at DESC LIMIT 1)`, run.WorkspaceID, run.ProjectID, run.TaskID, run.AttemptID, run.AgentID)
	return err
}

const confirmSQL = `UPDATE scheduler_task_resources r SET confirmed_at=clock_timestamp()
 FROM jsonb_to_recordset($6::jsonb) AS loaded("resourceId" text,revision bigint,sha256 text), scheduler_task_attempts a
 WHERE r.workspace_id=$1 AND r.project_id=$2 AND r.task_id=$3 AND r.attempt_id=$4 AND r.agent_id=$5 AND r.confirmed_at IS NULL
 AND (r.resource_id,r.resource_version,r.sha256)=(loaded."resourceId",loaded.revision,loaded.sha256)
 AND (a.workspace_id,a.project_id,a.task_id,a.attempt_id)=(r.workspace_id,r.project_id,r.task_id,r.attempt_id)`

// ConfirmMounts marks the versions that the Agent reported with the recorded
// digest. Anything else in the report changes nothing.
func ConfirmMounts(ctx context.Context, db executor, run Execution, loaded []mount.Loaded) error {
	return confirm(ctx, db, confirmSQL, run, loaded)
}

// ConfirmLoaded is ConfirmMounts for a report that arrives on its own. It
// ignores attempts that already ended.
func (e *Engine) ConfirmLoaded(ctx context.Context, run Execution, loaded []mount.Loaded) error {
	return confirm(ctx, e.DB, confirmSQL+" AND a.finished_at IS NULL", run, loaded)
}

func confirm(ctx context.Context, db executor, sql string, run Execution, loaded []mount.Loaded) error {
	if len(loaded) == 0 {
		return nil
	}
	raw, err := json.Marshal(loaded)
	if err != nil {
		return err
	}
	_, err = db.Exec(ctx, sql, run.WorkspaceID, run.ProjectID, run.TaskID, run.AttemptID, run.AgentID, string(raw))
	return err
}

// MountActivity is when an Agent was last given a version and when it last
// confirmed one. Both are nil when it never happened.
type MountActivity struct{ Assigned, Confirmed *time.Time }

// MountActivities reports on the given versions only.
func (e *Engine) MountActivities(ctx context.Context, agent AgentKey, refs []mount.Ref) (map[mount.Ref]MountActivity, error) {
	raw, err := json.Marshal(refs)
	if err != nil {
		return nil, err
	}
	const latest = `FROM scheduler_task_resources r WHERE r.workspace_id=$1 AND r.resource_project_id=$2 AND r.agent_id=$3
 AND r.resource_id=ref."resourceId" AND r.resource_version=ref.revision`
	rows, err := e.DB.Query(ctx, `SELECT ref."resourceId",ref.revision,(SELECT max(r.assigned_at) `+latest+`),(SELECT max(r.confirmed_at) `+latest+` AND r.confirmed_at IS NOT NULL)
 FROM jsonb_to_recordset($4::jsonb) AS ref("resourceId" text,revision bigint)`, agent.WorkspaceID, agent.ProjectID, agent.AgentID, string(raw))
	if err != nil {
		return nil, err
	}
	out := map[mount.Ref]MountActivity{}
	var ref mount.Ref
	var at MountActivity
	_, err = pgx.ForEachRow(rows, []any{&ref.ResourceID, &ref.Revision, &at.Assigned, &at.Confirmed}, func() error {
		out[ref] = at
		return nil
	})
	return out, err
}
