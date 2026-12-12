-- Provisioned by the operator, never by a consumer. A new endpoint or
-- validity window requires a new approval ID. No bearer secrets in URLs.
CREATE TABLE gateway_push_destinations (
    id text PRIMARY KEY DEFAULT gen_random_uuid()::text CHECK (btrim(id) <> ''),
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    consumer_id text NOT NULL,
    publication_id text NOT NULL,
    url text NOT NULL CHECK (url ~ '^https://[^@?#[:space:]]+$' AND octet_length(url) <= 2048),
    expires_at timestamptz NOT NULL CHECK (isfinite(expires_at)),
    enabled boolean NOT NULL DEFAULT false,
    FOREIGN KEY (workspace_id, project_id, consumer_id) REFERENCES gateway_consumers(workspace_id, project_id, id),
    FOREIGN KEY (workspace_id, project_id, publication_id) REFERENCES gateway_publications
);
CREATE TRIGGER gateway_push_binding BEFORE UPDATE OF id, workspace_id, project_id,
    consumer_id, publication_id, url, expires_at OR DELETE ON gateway_push_destinations
    FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();
CREATE UNIQUE INDEX gateway_push_approved ON gateway_push_destinations
    (consumer_id, publication_id, url) WHERE enabled;

ALTER TABLE gateway_task_subscriptions
    ADD COLUMN push_key_id text,
    ADD COLUMN expires_at timestamptz NOT NULL DEFAULT (clock_timestamp() + interval '24 hours'),
    ADD FOREIGN KEY (workspace_id, project_id, consumer_id, push_key_id)
        REFERENCES gateway_keys(workspace_id, project_id, consumer_id, id);

-- A subscription cannot change target when a destination is retired.
CREATE VIEW gateway_active_push AS
SELECT s.*, d.url, d.publication_id
FROM gateway_task_subscriptions s
JOIN gateway_push_destinations d ON (d.workspace_id,d.project_id,d.consumer_id,d.id)
    = (s.workspace_id,s.project_id,s.consumer_id,s.destination_id)
WHERE s.cancelled_at IS NULL AND s.expires_at > clock_timestamp()
    AND d.enabled AND d.expires_at > clock_timestamp()
    AND (s.push_key_id IS NULL OR EXISTS (
        SELECT FROM gateway_keys k WHERE k.id=s.push_key_id AND k.consumer_id=s.consumer_id
        AND k.lineage_id=s.consumer_id AND k.suspended_at IS NULL AND k.revoked_at IS NULL
        AND k.expires_at>clock_timestamp() AND (k.revoke_after IS NULL OR k.revoke_after>clock_timestamp())
    ));
