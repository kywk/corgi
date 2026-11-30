CREATE TABLE gateway_admin_actors (
    id text PRIMARY KEY,
    issuer text NOT NULL,
    subject text NOT NULL,
    UNIQUE (issuer, subject)
);

CREATE TABLE gateway_admin_grant_revocations (
    actor_id text NOT NULL REFERENCES gateway_admin_actors(id),
    role text NOT NULL CHECK (role IN ('platform_admin', 'project_admin', 'operator', 'auditor')),
    project_id text NOT NULL,
    workspace_id text NOT NULL,
    permission text NOT NULL CHECK (permission IN ('', 'audit.export')),
    PRIMARY KEY (actor_id, role, project_id, workspace_id, permission),
    CHECK (workspace_id = '' OR project_id <> '')
);

ALTER TABLE gateway_sessions
    ALTER COLUMN bootstrap_hash DROP NOT NULL,
    ADD COLUMN source text NOT NULL DEFAULT 'bootstrap',
    ADD COLUMN actor_id text NOT NULL DEFAULT '',
    ADD COLUMN oidc_client_id text NOT NULL DEFAULT '',
    ADD COLUMN approved_groups text[] NOT NULL DEFAULT '{}',
    ADD CONSTRAINT gateway_session_identity CHECK (
        (source = 'bootstrap' AND actor_id = '' AND bootstrap_hash IS NOT NULL) OR
        (source = 'emergency' AND actor_id <> '' AND bootstrap_hash IS NOT NULL) OR
        (source = 'oidc' AND actor_id <> '' AND oidc_client_id <> '' AND bootstrap_hash IS NULL)
    );
CREATE INDEX gateway_sessions_actor ON gateway_sessions(actor_id) WHERE actor_id <> '';

CREATE TABLE gateway_oidc_transactions (
    state_hash bytea PRIMARY KEY,
    browser_hash bytea NOT NULL,
    nonce text NOT NULL,
    verifier text NOT NULL,
    return_to text NOT NULL,
    expires_at timestamptz NOT NULL
);
CREATE INDEX gateway_oidc_transactions_expiry ON gateway_oidc_transactions(expires_at);

ALTER TABLE gateway_keys
    ADD COLUMN purpose text GENERATED ALWAYS AS
        (CASE role WHEN 'project' THEN 'consumer' ELSE 'project_admin' END) STORED,
    ADD COLUMN expires_at timestamptz,
    ADD COLUMN last_used_at timestamptz;

CREATE TABLE gateway_node_credentials (
    id text PRIMARY KEY,
    node_id text NOT NULL REFERENCES gateway_nodes(id),
    purpose text NOT NULL DEFAULT 'node' CHECK (purpose = 'node'),
    token_hash bytea NOT NULL UNIQUE,
    issued_at timestamptz,
    expires_at timestamptz,
    revoked_at timestamptz,
    last_used_at timestamptz
);
CREATE INDEX gateway_node_credentials_node ON gateway_node_credentials(node_id, issued_at, id);
CREATE SEQUENCE gateway_node_credential_ids;
INSERT INTO gateway_node_credentials (id, node_id, token_hash)
    SELECT 'node-v1-' || nextval('gateway_node_credential_ids'), id, token_hash FROM gateway_nodes;

-- Older instances can still create a node after this migration has run.
CREATE FUNCTION gateway_import_node_credential() RETURNS trigger
    LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    INSERT INTO gateway_node_credentials (id, node_id, token_hash)
        VALUES ('node-v1-' || nextval('gateway_node_credential_ids'), NEW.id, NEW.token_hash);
    RETURN NEW;
END;
$$;
CREATE TRIGGER gateway_nodes_import_credential
    AFTER INSERT ON gateway_nodes FOR EACH ROW EXECUTE FUNCTION gateway_import_node_credential();

CREATE TABLE gateway_bootstrap_credentials (
    id text PRIMARY KEY,
    purpose text NOT NULL CHECK (purpose IN ('bootstrap', 'emergency')),
    actor_id text NOT NULL,
    token_hash bytea NOT NULL UNIQUE,
    issued_at timestamptz NOT NULL,
    expires_at timestamptz,
    revoked_at timestamptz,
    last_used_at timestamptz
);

ALTER TABLE gateway_audit
    ADD COLUMN actor_kind text NOT NULL DEFAULT '',
    ADD COLUMN actor_id text NOT NULL DEFAULT '',
    ADD COLUMN actor_role text NOT NULL DEFAULT '',
    ADD COLUMN credential_id text NOT NULL DEFAULT '',
    ADD COLUMN target_actor_id text NOT NULL DEFAULT '',
    ADD COLUMN reason_code text NOT NULL DEFAULT '',
    ADD COLUMN reason text NOT NULL DEFAULT '';
