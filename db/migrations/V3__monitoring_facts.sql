SET LOCAL lock_timeout = '3s';

CREATE TABLE monitoring_task_facts (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    task_id text NOT NULL,
    source_project_id text NOT NULL,
    parent_task_id text,
    target text NOT NULL,
    revision text NOT NULL,
    group_id text,
    status text NOT NULL,
    accepted_at timestamptz NOT NULL,
    completed_at timestamptz,
    queued_at timestamptz,
    deadline timestamptz,
    queue_ms bigint CHECK (queue_ms >= 0),
    waiting_ms bigint CHECK (waiting_ms >= 0),
    outcome text NOT NULL,
    reason text NOT NULL,
    attribution text NOT NULL,
    evidence text NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, project_id, task_id)
);
CREATE INDEX ON monitoring_task_facts (workspace_id, project_id, accepted_at);
CREATE INDEX monitoring_open_tasks ON monitoring_task_facts (workspace_id, project_id, accepted_at)
    INCLUDE (task_id)
    WHERE completed_at IS NULL AND status IN ('submitted','working','input-required','auth-required');
CREATE INDEX ON monitoring_task_facts (workspace_id, project_id, completed_at)
    WHERE completed_at IS NOT NULL;
CREATE INDEX ON monitoring_task_facts (workspace_id, project_id, parent_task_id)
    WHERE parent_task_id IS NOT NULL;

CREATE TABLE monitoring_attempt_facts (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    task_id text NOT NULL,
    attempt_id text NOT NULL,
    source_project_id text NOT NULL,
    agent_id text NOT NULL,
    agent_version text,
    skill_version text,
    harness_version text,
    dispatched_at timestamptz NOT NULL,
    started_at timestamptz,
    ended_at timestamptz,
    outcome text NOT NULL,
    reason text NOT NULL,
    attribution text NOT NULL,
    evidence text NOT NULL,
    is_first boolean NOT NULL,
    retry boolean NOT NULL,
    reassigned boolean NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, project_id, task_id, attempt_id)
);
CREATE INDEX ON monitoring_attempt_facts (workspace_id, project_id, dispatched_at);
CREATE INDEX monitoring_open_attempts ON monitoring_attempt_facts (workspace_id, project_id, dispatched_at)
    INCLUDE (task_id) WHERE ended_at IS NULL;
CREATE INDEX ON monitoring_attempt_facts (workspace_id, project_id, ended_at)
    WHERE ended_at IS NOT NULL;
CREATE INDEX ON monitoring_attempt_facts (workspace_id, source_project_id, agent_id, ended_at);
