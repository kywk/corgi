CREATE TABLE IF NOT EXISTS gateway_key_reviews (
    id text PRIMARY KEY,
    project_id text NOT NULL REFERENCES gateway_projects(id),
    lineage_id text NOT NULL REFERENCES gateway_keys(id),
    due_at timestamptz NOT NULL,
    reminded_at timestamptz,
    overdue_at timestamptz,
    attested_by text,
    attested_at timestamptz,
    outcome text CHECK (outcome IN ('keep', 'revoke')),
    note text,
    CHECK ((attested_at IS NULL AND attested_by IS NULL AND outcome IS NULL AND note IS NULL)
        OR (attested_at IS NOT NULL AND attested_by IS NOT NULL AND outcome IS NOT NULL AND note IS NOT NULL))
);

CREATE UNIQUE INDEX IF NOT EXISTS gateway_key_reviews_pending_lineage
    ON gateway_key_reviews(project_id, lineage_id) WHERE attested_at IS NULL;
CREATE INDEX IF NOT EXISTS gateway_key_reviews_lineage
    ON gateway_key_reviews(project_id, lineage_id);
CREATE INDEX IF NOT EXISTS gateway_key_reviews_pending_due
    ON gateway_key_reviews(due_at) WHERE attested_at IS NULL;
CREATE INDEX IF NOT EXISTS gateway_keys_review_lineage
    ON gateway_keys(project_id, (COALESCE(lineage_id, id)), created_at DESC, id DESC)
    WHERE role = 'project' AND revoked_at IS NULL;
