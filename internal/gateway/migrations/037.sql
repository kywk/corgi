-- OS09: outbound inference providers (node-sessions v1).
-- Only adds columns, tables and a view definition; older Gateways keep working.

ALTER TABLE gateway_workbench_providers
    ADD COLUMN IF NOT EXISTS connection_mode text NOT NULL DEFAULT 'inbound' CHECK (connection_mode IN ('inbound','outbound')),
    ADD COLUMN IF NOT EXISTS session_transport text CHECK (session_transport IN ('websocket','long_poll')),
    ADD COLUMN IF NOT EXISTS last_seen_at timestamptz,
    ADD COLUMN IF NOT EXISTS session_epoch bigint CHECK (session_epoch > 0);

-- An outbound provider has no stored upstream credential; its availability
-- comes from the session heartbeat that keeps available_until in the future.
CREATE OR REPLACE VIEW gateway_workbench_provider_availability AS
SELECT id AS provider_id,available_until FROM gateway_workbench_providers
WHERE enabled AND (credential IS NOT NULL OR connection_mode='outbound') AND catalog_verified
    AND (kind='openai_compatible' OR (sync_status='succeeded' AND available_until IS NOT NULL));

-- Credentials that let an outbound provider open sessions. Only hashes are
-- stored. credential_type 'mtls' and mtls_fingerprint are reserved (D7).
CREATE TABLE IF NOT EXISTS gateway_provider_credentials (
    credential_id text PRIMARY KEY,
    provider_id text NOT NULL REFERENCES gateway_workbench_providers(id),
    credential_type text NOT NULL DEFAULT 'bearer' CHECK (credential_type IN ('bearer','mtls')),
    token_hash bytea,
    mtls_fingerprint text,
    created_at timestamptz NOT NULL,
    expires_at timestamptz,
    revoked_at timestamptz,
    CHECK (credential_type<>'bearer' OR token_hash IS NOT NULL)
);
CREATE UNIQUE INDEX IF NOT EXISTS gateway_provider_credentials_token ON gateway_provider_credentials(token_hash)
    WHERE token_hash IS NOT NULL;
CREATE INDEX IF NOT EXISTS gateway_provider_credentials_provider ON gateway_provider_credentials(provider_id);

CREATE TABLE IF NOT EXISTS gateway_model_provider_sessions (
    session_id text PRIMARY KEY,
    provider_id text NOT NULL REFERENCES gateway_workbench_providers(id),
    epoch bigint NOT NULL CHECK (epoch > 0),
    credential_id text NOT NULL REFERENCES gateway_provider_credentials(credential_id),
    protocol_version integer NOT NULL,
    transport text CHECK (transport IN ('websocket','long_poll')),
    client_name text NOT NULL,
    client_version text NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    max_workers bigint NOT NULL CHECK (max_workers > 0),
    busy_workers bigint NOT NULL CHECK (busy_workers >= 0),
    free_slots bigint NOT NULL CHECK (free_slots >= 0),
    opened_at timestamptz NOT NULL,
    last_seen_at timestamptz NOT NULL,
    closed_at timestamptz,
    close_reason text CHECK (close_reason IN ('superseded','expired','closed','revoked')),
    CHECK ((closed_at IS NULL) = (close_reason IS NULL))
);
CREATE UNIQUE INDEX IF NOT EXISTS gateway_model_provider_sessions_open ON gateway_model_provider_sessions(provider_id)
    WHERE closed_at IS NULL;
CREATE INDEX IF NOT EXISTS gateway_model_provider_sessions_closed ON gateway_model_provider_sessions(closed_at)
    WHERE closed_at IS NOT NULL;

-- One row per outbound inference call. request_ciphertext and result_ciphertext
-- hold the in-flight bodies sealed with the Gateway key; they are cleared as
-- soon as the call is terminal and collected. Metadata stays for 7 days (D8).
CREATE TABLE IF NOT EXISTS gateway_model_provider_calls (
    call_id text PRIMARY KEY,
    provider_id text NOT NULL REFERENCES gateway_workbench_providers(id),
    attempt_id text NOT NULL,
    request_id text NOT NULL,
    state text NOT NULL CHECK (state IN ('queued','offered','accepted','succeeded','failed','unknown','not_sent')),
    reason text NOT NULL DEFAULT '',
    session_id text,
    epoch bigint,
    request_ciphertext bytea,
    result_ciphertext bytea,
    result_hash bytea,
    error_code text NOT NULL DEFAULT '',
    offer_count integer NOT NULL DEFAULT 0,
    deadline timestamptz NOT NULL,
    created_at timestamptz NOT NULL,
    queued_at timestamptz NOT NULL,
    offered_at timestamptz,
    accepted_at timestamptz,
    finished_at timestamptz,
    UNIQUE (attempt_id, request_id),
    CHECK (state IN ('queued','offered','accepted') OR request_ciphertext IS NULL),
    CHECK (state='succeeded' OR result_ciphertext IS NULL),
    CHECK ((finished_at IS NULL) = (state IN ('queued','offered','accepted')))
);
CREATE INDEX IF NOT EXISTS gateway_model_provider_calls_open ON gateway_model_provider_calls(provider_id, state)
    WHERE state IN ('queued','offered','accepted');
CREATE INDEX IF NOT EXISTS gateway_model_provider_calls_finished ON gateway_model_provider_calls(finished_at)
    WHERE finished_at IS NOT NULL;
