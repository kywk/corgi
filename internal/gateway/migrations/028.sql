CREATE TABLE gateway_workbench_workspaces (
    id text PRIMARY KEY CHECK (id <> '')
);

CREATE TABLE gateway_workbench_projects (
    id text PRIMARY KEY CHECK (id <> ''),
    workspace_id text NOT NULL REFERENCES gateway_workbench_workspaces(id),
    UNIQUE (workspace_id, id)
);

CREATE TABLE gateway_workbench_scope_mappings (
    legacy_project_id text NOT NULL,
    legacy_workspace_id text NOT NULL,
    workspace_id text NOT NULL,
    project_id text NOT NULL UNIQUE,
    source text NOT NULL CHECK (btrim(source) <> ''),
    confirmed_by text NOT NULL CHECK (btrim(confirmed_by) <> ''),
    PRIMARY KEY (legacy_project_id, legacy_workspace_id),
    FOREIGN KEY (legacy_project_id, legacy_workspace_id) REFERENCES gateway_workspaces(project_id, id),
    FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_workbench_projects(workspace_id, id)
);

-- Source references for Project-bound replacements. Authentication must still
-- check credential lifetime, the current Workspace policy, and task ownership.
CREATE VIEW gateway_workbench_consumer_key_sources AS
SELECT k.id AS key_id, m.legacy_project_id, m.legacy_workspace_id, m.workspace_id, m.project_id,
    k.expires_at, k.revoked_at
FROM gateway_keys k
JOIN gateway_workbench_scope_mappings m ON m.legacy_project_id=k.project_id
    AND m.legacy_workspace_id=ANY(k.workspace_ids)
WHERE k.role='project' AND NOT EXISTS (
    SELECT 1 FROM unnest(k.workspace_ids) AS member(id)
    WHERE NOT EXISTS (
        SELECT 1 FROM gateway_workbench_scope_mappings other
        WHERE other.legacy_project_id=k.project_id AND other.legacy_workspace_id=member.id
    )
);
