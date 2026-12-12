-- One reviewed deployment binding per managed assignment and tool. Revocation
-- keeps the row so omitting the digest cannot turn it into a callback tool.
CREATE TABLE gateway_mcp_tools (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    agent_id text NOT NULL,
    kind text NOT NULL DEFAULT 'managed' CHECK (kind = 'managed'),
    tool_id text NOT NULL CHECK (btrim(tool_id) <> ''),
    binding_sha256 text NOT NULL CHECK (binding_sha256 ~ '^[0-9a-f]{64}$'),
    approved_by text NOT NULL CHECK (btrim(approved_by) <> ''),
    approved_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    revoked_at timestamptz,
    PRIMARY KEY (workspace_id, project_id, agent_id, tool_id),
    FOREIGN KEY (workspace_id, project_id, agent_id, kind)
        REFERENCES gateway_project_agents(workspace_id, project_id, agent_id, kind) ON DELETE CASCADE
);

-- Keep review evidence with the existing attempt/call receipt even if the
-- assignment is removed or a different binding is approved later.
ALTER TABLE gateway_tool_grants
    ADD COLUMN mcp_binding_sha256 text,
    ADD COLUMN mcp_approved_by text,
    ADD CONSTRAINT gateway_mcp_receipt CHECK (
        (mcp_binding_sha256 IS NULL AND mcp_approved_by IS NULL) OR
        (used_at IS NOT NULL AND mcp_binding_sha256 IS NOT NULL AND
         mcp_binding_sha256 ~ '^[0-9a-f]{64}$' AND mcp_approved_by IS NOT NULL)
    );
