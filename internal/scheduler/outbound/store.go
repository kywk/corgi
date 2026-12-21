package outbound

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/whippet/corgi/internal/events"
	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/scheduler"
)

type OutboundCandidate struct {
	PublicationProjectID string
	AgentID              string
}

// TaskStore isolates PostgreSQL persistence helpers outside HTTP/WS handlers.
type TaskStore interface {
	ResolveOutboundCandidates(ctx context.Context, key scheduler.TaskKey) ([]OutboundCandidate, error)
	FindPendingTaskForAgent(ctx context.Context, agent scheduler.AgentKey) (scheduler.TaskKey, bool, error)
	ResetAttemptToSubmitted(ctx context.Context, att scheduler.Attempt) error
	RecordFileArtifact(ctx context.Context, key scheduler.TaskKey, artifactID, objectKey, sha256Hex, mediaType string) error
}

// ResumeChecker reports whether a task is resuming after a prior input-required pause.
type ResumeChecker interface {
	HasPriorInputRequired(ctx context.Context, key scheduler.TaskKey, currentAttemptID string) (bool, error)
}

type pgTaskStore struct {
	pool *pgxpool.Pool
}

func (s pgTaskStore) HasPriorInputRequired(ctx context.Context, key scheduler.TaskKey, currentAttemptID string) (bool, error) {
	var resumed bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (
 SELECT 1 FROM scheduler_task_attempts
 WHERE workspace_id=$1 AND project_id=$2 AND task_id=$3
   AND attempt_id<>$4 AND finished_at IS NOT NULL
) AND EXISTS (
 SELECT 1 FROM scheduler_task_messages
 WHERE workspace_id=$1 AND project_id=$2 AND task_id=$3
   AND role='agent'
)`, key.WorkspaceID, key.ProjectID, key.TaskID, currentAttemptID).Scan(&resumed)
	return resumed, err
}

func (s pgTaskStore) ResolveOutboundCandidates(ctx context.Context, key scheduler.TaskKey) ([]OutboundCandidate, error) {
	rows, err := s.pool.Query(ctx, `SELECT t.publication_project_id, m.agent_id
 FROM scheduler_tasks t
 JOIN catalog_published_targets pt
   ON (pt.workspace_id, pt.project_id, pt.alias) = (t.workspace_id, t.publication_project_id, t.alias)
 JOIN catalog_publication_members m
   ON (m.workspace_id, m.project_id, m.alias, m.revision) = (t.workspace_id, t.publication_project_id, t.alias, t.revision)
 JOIN catalog_upstream_agents a
   ON (a.workspace_id, a.project_id, a.agent_id) = (m.workspace_id, m.project_id, m.agent_id)
 LEFT JOIN catalog_agent_group_members gm
   ON (gm.workspace_id, gm.project_id, gm.group_id, gm.agent_id) = (pt.workspace_id, pt.project_id, pt.group_id, m.agent_id)
 WHERE t.workspace_id=$1 AND t.project_id=$2 AND t.task_id=$3
   AND t.status='submitted' AND a.connection_mode='outbound' AND a.enabled
 ORDER BY coalesce(gm.priority, 0) ASC, m.agent_id ASC`,
		key.WorkspaceID, key.ProjectID, key.TaskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OutboundCandidate
	for rows.Next() {
		var c OutboundCandidate
		if err := rows.Scan(&c.PublicationProjectID, &c.AgentID); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s pgTaskStore) FindPendingTaskForAgent(ctx context.Context, agent scheduler.AgentKey) (scheduler.TaskKey, bool, error) {
	var k scheduler.TaskKey
	err := s.pool.QueryRow(ctx, `SELECT t.workspace_id, t.project_id, t.task_id
 FROM scheduler_tasks t
 JOIN catalog_publication_members m
   ON (m.workspace_id, m.project_id, m.alias, m.revision) = (t.workspace_id, t.publication_project_id, t.alias, t.revision)
 WHERE t.workspace_id=$1 AND t.publication_project_id=$2 AND m.agent_id=$3 AND t.status='submitted'
   AND NOT EXISTS (
     SELECT 1 FROM scheduler_task_requirements r
     WHERE r.workspace_id=t.workspace_id AND r.project_id=t.project_id AND r.task_id=t.task_id
   )
 ORDER BY t.created_at ASC, t.task_id ASC LIMIT 1`,
		agent.WorkspaceID, agent.ProjectID, agent.AgentID).Scan(&k.WorkspaceID, &k.ProjectID, &k.TaskID)
	if errors.Is(err, pgx.ErrNoRows) {
		return scheduler.TaskKey{}, false, nil
	}
	if err != nil {
		return scheduler.TaskKey{}, false, err
	}
	return k, true, nil
}

func (s pgTaskStore) ResetAttemptToSubmitted(ctx context.Context, att scheduler.Attempt) error {
	return database.WithTx(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE scheduler_tasks SET status='submitted', version=version+1, updated_at=clock_timestamp()
 WHERE workspace_id=$1 AND project_id=$2 AND task_id=$3 AND version=$4 AND status='working'`,
			att.WorkspaceID, att.ProjectID, att.TaskID, att.Version)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return scheduler.ErrConflict
		}
		if _, err := tx.Exec(ctx, `UPDATE scheduler_task_attempts SET finished_at=clock_timestamp()
 WHERE workspace_id=$1 AND project_id=$2 AND task_id=$3 AND attempt_id=$4 AND agent_id=$5 AND finished_at IS NULL`,
			att.WorkspaceID, att.ProjectID, att.TaskID, att.AttemptID, att.AgentID); err != nil {
			return err
		}
		return events.TaskChanged(ctx, tx, att.WorkspaceID, att.ProjectID, att.TaskID, string(scheduler.Submitted))
	})
}

func (s pgTaskStore) RecordFileArtifact(ctx context.Context, key scheduler.TaskKey, artifactID, objectKey, sha256Hex, mediaType string) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO scheduler_task_artifacts
 (workspace_id, project_id, task_id, artifact_id, part_kind, object_key, sha256, media_type)
 VALUES ($1, $2, $3, $4, 'file', $5, $6, nullif($7, ''))`,
		key.WorkspaceID, key.ProjectID, key.TaskID, artifactID, objectKey, sha256Hex, mediaType)
	return err
}
