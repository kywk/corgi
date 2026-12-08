CREATE TABLE gateway_rudy_conversations (
    ordinal bigint GENERATED ALWAYS AS IDENTITY UNIQUE,
    id text PRIMARY KEY,
    workspace_id text NOT NULL REFERENCES gateway_workbench_workspaces(id),
    owner_id text NOT NULL,
    evidence jsonb,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE INDEX gateway_rudy_conversation_owner ON gateway_rudy_conversations (workspace_id, owner_id, ordinal DESC);

CREATE TABLE gateway_rudy_exchanges (
    ordinal bigint GENERATED ALWAYS AS IDENTITY UNIQUE,
    conversation_id text NOT NULL REFERENCES gateway_rudy_conversations(id) ON DELETE CASCADE,
    work_id text NOT NULL,
    ciphertext bytea NOT NULL,
    created_at timestamptz NOT NULL,
    PRIMARY KEY (conversation_id, work_id)
);

CREATE INDEX gateway_rudy_exchange_history ON gateway_rudy_exchanges (conversation_id, ordinal);

-- A confirmed handoff contains only the reference to official evidence.
CREATE TABLE gateway_rudy_handoffs (
    id text PRIMARY KEY,
    workspace_id text NOT NULL REFERENCES gateway_workbench_workspaces(id),
    evidence jsonb NOT NULL,
    created_at timestamptz NOT NULL
);
