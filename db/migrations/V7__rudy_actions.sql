ALTER TABLE gateway_cost_budgets ADD COLUMN version bigint NOT NULL DEFAULT 1 CHECK (version > 0);

CREATE TABLE gateway_rudy_action_previews (
    id text PRIMARY KEY,
    actor_id text NOT NULL,
    sealed_preview bytea NOT NULL,
    input_digest bytea NOT NULL CHECK (octet_length(input_digest) = 32),
    expires_at timestamptz NOT NULL,
    request_id text,
    result_version bigint CHECK (result_version > 0),
    applied_at timestamptz,
    UNIQUE (actor_id, request_id),
    CHECK ((request_id IS NULL) = (result_version IS NULL)
       AND (request_id IS NULL) = (applied_at IS NULL)),
    CHECK (applied_at < expires_at)
);
