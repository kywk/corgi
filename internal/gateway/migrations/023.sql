ALTER TABLE gateway_agent_resource_versions ADD COLUMN body_purged_at timestamptz;

-- The two original constraints require a body unconditionally. Use their
-- expressions to identify them across PostgreSQL versions.
DO $$
DECLARE c name;
BEGIN
    FOR c IN SELECT conname FROM pg_constraint
        WHERE conrelid='gateway_agent_resource_versions'::regclass
            AND contype='c' AND pg_get_constraintdef(oid) LIKE '%text_body%'
    LOOP
        EXECUTE format('ALTER TABLE gateway_agent_resource_versions DROP CONSTRAINT %I', c);
    END LOOP;
END
$$;

ALTER TABLE gateway_agent_resource_versions ADD CONSTRAINT gateway_agent_resource_version_body_checked CHECK (
    (body_purged_at IS NOT NULL AND NOT (settings ? 'text_body')) OR
    (body_purged_at IS NULL AND
        (octet_length(convert_to(settings->>'text_body','UTF8')) = text_size_bytes) IS TRUE AND
        (encode(sha256(convert_to(settings->>'text_body','UTF8')), 'hex') = text_sha256) IS TRUE)
);

CREATE OR REPLACE FUNCTION gateway_keep_agent_resource_version() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='UPDATE' AND OLD.body_purged_at IS NULL AND NEW.body_purged_at IS NOT NULL
        AND NEW.settings=OLD.settings-'text_body'
        AND (to_jsonb(NEW)-ARRAY['settings','body_purged_at'])=(to_jsonb(OLD)-ARRAY['settings','body_purged_at']) THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'published agent resource versions are immutable';
END;
$$;

CREATE FUNCTION gateway_agent_resource_has_reference(config jsonb, resource text, version bigint) RETURNS boolean
LANGUAGE sql IMMUTABLE STRICT AS $$
    SELECT jsonb_path_exists(config, '$.** ? (@.resource_id == $id && @.revision == $version)',
        jsonb_build_object('id',resource,'version',version));
$$;

CREATE INDEX gateway_tasks_agent_resource_refs ON gateway_tasks
    USING gin ((agent_snapshot#>'{agent_resources,entries}') jsonb_path_ops)
    WHERE agent_snapshot ? 'agent_resources';
