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
    UNIQUE (workspace_id, project_id, consumer_id, publication_id, id),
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
    ADD COLUMN publication_id text,
    ADD COLUMN push_lineage_id text,
    ADD CHECK ((push_lineage_id IS NULL) = (push_key_id IS NULL)),
    ADD FOREIGN KEY (workspace_id, push_lineage_id, push_key_id) REFERENCES gateway_keys(workspace_id, lineage_id, id),
    ADD FOREIGN KEY (workspace_id, project_id, consumer_id, push_lineage_id)
        REFERENCES gateway_consumers(workspace_id, project_id, id, lineage_id),
    ADD FOREIGN KEY (workspace_id, project_id, consumer_id, principal_id, publication_id, task_id)
        REFERENCES gateway_tasks(workspace_id, project_id, consumer_id, principal_id, publication_id, id),
    ADD FOREIGN KEY (workspace_id, project_id, consumer_id, publication_id, destination_id)
        REFERENCES gateway_push_destinations(workspace_id, project_id, consumer_id, publication_id, id);

-- Pin the task's grant, allowing a rotated credential from the same lineage.
CREATE FUNCTION gateway_bind_subscription() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    -- Internal event subscriptions have no publication and never enter active push.
    SELECT publication_id, CASE WHEN publication_id IS NOT NULL THEN key_lineage_id END
        INTO NEW.publication_id, NEW.push_lineage_id
    FROM gateway_tasks WHERE id = NEW.task_id AND user_id = NEW.user_id
        AND workspace_id = NEW.workspace_id AND project_id = NEW.project_id;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Unknown subscription owner' USING ERRCODE = '23503';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER gateway_bind_subscription BEFORE INSERT ON gateway_task_subscriptions
    FOR EACH ROW EXECUTE FUNCTION gateway_bind_subscription();
CREATE TRIGGER gateway_subscription_binding BEFORE UPDATE OF workspace_id, project_id, consumer_id,
    principal_id, user_id, task_id, publication_id, destination_id, push_key_id, push_lineage_id
    ON gateway_task_subscriptions FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();

CREATE VIEW gateway_active_push AS
SELECT s.*, d.url
FROM gateway_task_subscriptions s
JOIN gateway_push_destinations d ON d.id=s.destination_id
JOIN gateway_consumers c ON c.id=s.consumer_id
JOIN gateway_publications p ON (p.workspace_id,p.project_id,p.id)=(s.workspace_id,s.project_id,s.publication_id)
WHERE s.cancelled_at IS NULL AND s.expires_at > clock_timestamp()
    AND d.enabled AND d.expires_at > clock_timestamp()
    AND c.enabled AND 'read'=ANY(c.actions) AND ('*'=ANY(c.targets) OR p.alias=ANY(c.targets))
    AND (s.push_key_id IS NULL OR EXISTS (
        SELECT FROM gateway_keys k JOIN gateway_key_lineages l USING (workspace_id,lineage_id)
        WHERE k.id=s.push_key_id AND l.suspended_at IS NULL AND l.revoked_at IS NULL
        AND k.revoked_at IS NULL AND k.expires_at>clock_timestamp()
        AND (k.revoke_after IS NULL OR k.revoke_after>clock_timestamp())
    ));
