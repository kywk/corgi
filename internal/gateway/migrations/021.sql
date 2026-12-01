CREATE TABLE gateway_agent_resource_blobs (
    sha256 text PRIMARY KEY CHECK (sha256 ~ '^[0-9a-f]{64}$'),
    size_bytes integer NOT NULL CHECK (size_bytes BETWEEN 1 AND 8388608),
    content bytea NOT NULL,
    CHECK (octet_length(content) = size_bytes),
    CHECK (encode(sha256(content), 'hex') = sha256)
);

CREATE TABLE gateway_agent_resource_draft_attachments (
    resource_id text NOT NULL REFERENCES gateway_agent_resource_drafts(resource_id) ON DELETE CASCADE,
    sha256 text NOT NULL REFERENCES gateway_agent_resource_blobs(sha256),
    PRIMARY KEY (resource_id, sha256)
);

CREATE TABLE gateway_agent_resource_version_attachments (
    resource_id text NOT NULL,
    revision bigint NOT NULL,
    sha256 text NOT NULL REFERENCES gateway_agent_resource_blobs(sha256),
    PRIMARY KEY (resource_id, revision, sha256),
    FOREIGN KEY (resource_id, revision) REFERENCES gateway_agent_resource_versions(resource_id, revision)
);

CREATE TABLE gateway_agent_resource_attempt_assets (
    asset_id text PRIMARY KEY,
    attempt_id text NOT NULL REFERENCES gateway_attempts(id) ON DELETE CASCADE,
    lease_version bigint NOT NULL CHECK (lease_version > 0),
    entry_index integer NOT NULL CHECK (entry_index BETWEEN 0 AND 127),
    attachment_index integer NOT NULL CHECK (attachment_index BETWEEN 0 AND 15),
    resource_id text NOT NULL,
    revision bigint NOT NULL,
    sha256 text NOT NULL,
    UNIQUE (attempt_id, lease_version, entry_index, attachment_index),
    FOREIGN KEY (resource_id, revision, sha256)
        REFERENCES gateway_agent_resource_version_attachments(resource_id, revision, sha256) ON DELETE CASCADE
);

CREATE INDEX gateway_agent_resource_attempt_assets_by_attachment
    ON gateway_agent_resource_attempt_assets (resource_id, revision, sha256);
