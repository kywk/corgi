CREATE TABLE gateway_agent_resource_policy_migration_previews (
    id text PRIMARY KEY,
    project_id text NOT NULL REFERENCES gateway_projects(id),
    expires_at timestamptz NOT NULL,
    preview jsonb NOT NULL,
    author_authority jsonb NOT NULL,
    activation_actor_id text,
    activation_key text,
    activation_request_hash bytea CHECK (octet_length(activation_request_hash) = 32),
    activation jsonb,
    UNIQUE (project_id, activation_actor_id, activation_key),
    CHECK (num_nonnulls(activation_actor_id, activation_key, activation_request_hash, activation) IN (0, 4))
);
CREATE INDEX gateway_agent_resource_policy_migration_previews_expiry
    ON gateway_agent_resource_policy_migration_previews (project_id, expires_at);
