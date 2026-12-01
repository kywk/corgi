CREATE TABLE gateway_agent_resource_upgrades (
    preview_id text PRIMARY KEY,
    actor_kind text NOT NULL,
    actor_id text NOT NULL,
    resource_id text NOT NULL REFERENCES gateway_agent_resources(id),
    from_revision bigint NOT NULL CHECK (from_revision > 0),
    to_revision bigint NOT NULL CHECK (to_revision > 0),
    expires_at timestamptz NOT NULL,
    superseded boolean NOT NULL DEFAULT false,
    idempotency_key text,
    results jsonb NOT NULL CHECK (jsonb_typeof(results) = 'array' AND jsonb_array_length(results) BETWEEN 1 AND 50),
    CHECK (from_revision <> to_revision),
    UNIQUE (actor_kind, actor_id, resource_id, idempotency_key)
);

CREATE UNIQUE INDEX gateway_agent_resource_current_upgrade ON gateway_agent_resource_upgrades
    (actor_kind, actor_id, resource_id) WHERE NOT superseded;
