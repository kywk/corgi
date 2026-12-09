CREATE TABLE IF NOT EXISTS gateway_key_requests (
    id text PRIMARY KEY,
    project_id text NOT NULL REFERENCES gateway_projects(id),
    workspace_ids text[] NOT NULL CHECK (cardinality(workspace_ids) > 0),
    name text NOT NULL,
    owner_actor_id text NOT NULL,
    owning_team text NOT NULL,
    description text NOT NULL,
    expires_at timestamptz,
    replaces_lineage_id text REFERENCES gateway_keys(id),
    status text NOT NULL CHECK (status IN ('pending', 'approved', 'rejected', 'expired', 'issued')),
    requested_by text NOT NULL,
    requester_kind text NOT NULL,
    requested_at timestamptz NOT NULL,
    decided_by text,
    decided_at timestamptz,
    reason text,
    request_expires_at timestamptz NOT NULL,
    key_id text UNIQUE REFERENCES gateway_keys(id),
    CHECK ((status = 'issued') = (key_id IS NOT NULL))
);

CREATE INDEX IF NOT EXISTS gateway_key_requests_project
    ON gateway_key_requests (project_id, requested_at DESC, id);
CREATE INDEX IF NOT EXISTS gateway_key_requests_due
    ON gateway_key_requests (request_expires_at)
    WHERE status IN ('pending', 'approved');
