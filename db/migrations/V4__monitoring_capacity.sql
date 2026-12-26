SET LOCAL lock_timeout = '3s';

-- A zero-length row anchors a first observation. Never extend past the last sample.
CREATE TABLE monitoring_capacity_intervals (
    workspace_id text NOT NULL,
    source_project_id text NOT NULL,
    agent_id text NOT NULL,
    started_at timestamptz NOT NULL,
    ended_at timestamptz NOT NULL,
    online boolean NOT NULL,
    slots integer NOT NULL CHECK (slots >= 0),
    occupied integer NOT NULL CHECK (occupied >= 0),
    complete boolean NOT NULL,
    PRIMARY KEY (workspace_id, source_project_id, agent_id, started_at),
    CHECK (started_at <= ended_at),
    CHECK (NOT complete OR (slots > 0 AND occupied <= slots))
);

CREATE INDEX monitoring_capacity_end_idx ON monitoring_capacity_intervals
    (workspace_id, source_project_id, agent_id, ended_at);
