CREATE TABLE gateway_rudy_gateway_verifications (
    ordinal bigint GENERATED ALWAYS AS IDENTITY UNIQUE,
    id text PRIMARY KEY,
    idempotency_key text NOT NULL UNIQUE,
    provider_id text NOT NULL,
    model_id text NOT NULL,
    draft_version bigint NOT NULL CHECK (draft_version > 0),
    connection_version bigint NOT NULL CHECK (connection_version > 0),
    previous_work_id text NOT NULL,
    accept_unknown_usage boolean NOT NULL,
    status text NOT NULL CHECK (status IN ('running','succeeded','failed')),
    error_code text NOT NULL DEFAULT '',
    usage_status text NOT NULL CHECK (usage_status IN ('reserved','measured','unknown','not_sent')),
    input_tokens bigint CHECK (input_tokens >= 0),
    output_tokens bigint CHECK (output_tokens >= 0),
    hard_limit_tokens bigint NOT NULL CHECK (hard_limit_tokens > 0),
    accounted_tokens bigint NOT NULL CHECK (accounted_tokens >= 0),
    started_at timestamptz NOT NULL,
    deadline timestamptz NOT NULL,
    finished_at timestamptz
);

CREATE INDEX gateway_rudy_verifications_target
    ON gateway_rudy_gateway_verifications (connection_version,model_id,ordinal DESC);
CREATE INDEX gateway_rudy_verifications_started ON gateway_rudy_gateway_verifications (started_at);
CREATE INDEX gateway_rudy_verifications_deadline ON gateway_rudy_gateway_verifications (deadline) WHERE status='running';

CREATE TABLE gateway_rudy_gateway_draft (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    provider_id text NOT NULL,
    name text NOT NULL,
    endpoint text NOT NULL,
    credential bytea,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    connection_version bigint NOT NULL DEFAULT 1 CHECK (connection_version > 0),
    discovery_sequence bigint NOT NULL DEFAULT 0,
    discovery_status text NOT NULL DEFAULT 'pending' CHECK (discovery_status IN ('pending','succeeded','failed')),
    discovery_error_code text NOT NULL DEFAULT '',
    discovered_at timestamptz,
    models text[] NOT NULL DEFAULT ARRAY[]::text[],
    activation_work_id text REFERENCES gateway_rudy_gateway_verifications(id),
    activated_by text,
    activated_at timestamptz,
    CHECK ((activation_work_id IS NULL AND activated_by IS NULL AND activated_at IS NULL) OR
        (activation_work_id IS NOT NULL AND activated_by IS NOT NULL AND activated_at IS NOT NULL AND credential IS NULL))
);
