-- Outbound node sessions (OS03). One row per node holds the newest session;
-- epoch only grows, so an older session can be told apart from an unknown one.
-- Every statement is idempotent so the file can run again without harm.
CREATE TABLE IF NOT EXISTS gateway_node_sessions (
    node_id text PRIMARY KEY REFERENCES gateway_nodes(id) ON DELETE CASCADE,
    session_id text NOT NULL,
    epoch bigint NOT NULL CHECK (epoch > 0),
    protocol_version integer NOT NULL,
    transport text CHECK (transport IS NULL OR transport IN ('websocket','long_poll')),
    client_name text NOT NULL,
    client_version text NOT NULL,
    opened_at timestamptz NOT NULL,
    last_seen_at timestamptz NOT NULL,
    closed_at timestamptz,
    credential_id text,
    model_accounting boolean NOT NULL DEFAULT false
);
CREATE UNIQUE INDEX IF NOT EXISTS gateway_node_sessions_session_id_idx ON gateway_node_sessions (session_id);
