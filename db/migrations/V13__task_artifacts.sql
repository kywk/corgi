-- Only the artifact module owns these payloads. Events carry task/artifact IDs.
CREATE TABLE gateway_artifacts (
    task_id text NOT NULL REFERENCES gateway_tasks(id),
    artifact_id text NOT NULL CHECK (artifact_id <> ''),
    contract_digest text NOT NULL CHECK (contract_digest ~ '^[0-9a-f]{64}$'),
    validated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    retention text NOT NULL CHECK (retention IN ('metadata','timed','persistent')),
    expires_at timestamptz,
    purged_at timestamptz,
    PRIMARY KEY (task_id, artifact_id),
    CHECK ((retention = 'persistent') = (expires_at IS NULL))
);
CREATE INDEX gateway_artifacts_expiry ON gateway_artifacts(expires_at, task_id, artifact_id)
    WHERE purged_at IS NULL AND expires_at IS NOT NULL;

CREATE UNIQUE INDEX gateway_tasks_artifact_scope ON gateway_tasks(workspace_id, project_id, id);

-- Insert before uploading, independent of the terminal task transaction.
CREATE TABLE gateway_artifact_objects (
    id text PRIMARY KEY CHECK (id ~ '^[0-9a-f]{64}$'),
    task_id text NOT NULL,
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    backend text NOT NULL CHECK (backend IN ('local','s3')),
    state text NOT NULL DEFAULT 'staged' CHECK (state IN ('staged','ready','deleting','deleted')),
    expires_at timestamptz,
    deleted_at timestamptz,
    UNIQUE (task_id, id),
    FOREIGN KEY (workspace_id, project_id, task_id) REFERENCES gateway_tasks(workspace_id, project_id, id),
    CHECK ((state = 'deleted') = (deleted_at IS NOT NULL)),
    CHECK (state <> 'staged' OR expires_at IS NOT NULL)
);
CREATE INDEX gateway_artifact_objects_expiry ON gateway_artifact_objects(expires_at, id)
    WHERE state IN ('staged','ready','deleting');

CREATE TABLE gateway_artifact_parts (
    task_id text NOT NULL,
    artifact_id text NOT NULL,
    part_no integer NOT NULL CHECK (part_no >= 0),
    kind text NOT NULL CHECK (kind IN ('text','data','file')),
    media_type text NOT NULL,
    byte_count bigint NOT NULL CHECK (byte_count >= 0),
    sha256 text NOT NULL CHECK (sha256 ~ '^[0-9a-f]{64}$'),
    inline_body bytea,
    object_id text UNIQUE,
    delivered_at timestamptz,
    purged_at timestamptz,
    PRIMARY KEY (task_id, artifact_id, part_no),
    FOREIGN KEY (task_id, artifact_id) REFERENCES gateway_artifacts(task_id, artifact_id),
    FOREIGN KEY (task_id, object_id) REFERENCES gateway_artifact_objects(task_id, id),
    CHECK (object_id IS NULL OR kind = 'file'),
    CHECK (inline_body IS NULL OR (object_id IS NULL AND octet_length(inline_body) = byte_count)),
    CHECK ((inline_body IS NOT NULL OR object_id IS NOT NULL OR purged_at IS NOT NULL)
           AND (purged_at IS NULL OR inline_body IS NULL))
);
