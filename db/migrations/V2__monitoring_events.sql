SET LOCAL lock_timeout = '3s';

-- One immutable observation per task version. No locks or backfill on V1 tables.
CREATE TABLE monitoring_events (
    event_id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    task_id text NOT NULL,
    source_seq bigint NOT NULL,
    parent_task_id text,
    publication_project_id text NOT NULL,
    alias text NOT NULL,
    revision bigint NOT NULL,
    event_kind text NOT NULL,
    status text NOT NULL,
    reason text NOT NULL,
    attribution text NOT NULL,
    evidence text NOT NULL,
    accepted_at timestamptz NOT NULL,
    occurred_at timestamptz NOT NULL,
    received_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    processed_at timestamptz,
    attempt_id text,
    agent_id text,
    agent_version bigint,
    dispatched_at timestamptz,
    started_at timestamptz,
    finished_at timestamptz,
    UNIQUE (workspace_id, project_id, task_id, source_seq)
);
CREATE INDEX monitoring_events_pending_idx ON monitoring_events (event_id) WHERE processed_at IS NULL;
CREATE INDEX monitoring_events_scope_idx ON monitoring_events (workspace_id, project_id, occurred_at, event_id);
