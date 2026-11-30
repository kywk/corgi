ALTER TABLE gateway_audit ADD COLUMN lifecycle_change jsonb;

ALTER TABLE gateway_admin_grant_revocations
    DROP CONSTRAINT gateway_admin_grant_revocations_permission_check,
    ADD CONSTRAINT gateway_admin_grant_revocations_permission_check
        CHECK (permission IN ('', 'audit.export', 'agent.lifecycle.read', 'agent.lifecycle.edit'));

-- A legacy catalog update only replaces the configuration it knows. Carry the
-- lifecycle values from the previous revision forward even for older writers.
CREATE FUNCTION gateway_preserve_legacy_agent_lifecycle() RETURNS trigger
    LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
DECLARE
    lifecycle jsonb;
BEGIN
    SELECT r.settings->'lifecycle' INTO lifecycle
    FROM gateway_release_revisions r
    WHERE r.project_id = '' AND r.workspace_id = '' AND r.agent_id = NEW.agent_id
        AND r.revision = NEW.revision - 1;

    IF lifecycle IS NOT NULL THEN
        IF NEW.settings IS NULL THEN
            RAISE EXCEPTION 'Removing Agent lifecycle requires a draft' USING ERRCODE = 'check_violation';
        END IF;
        NEW.settings := NEW.settings || jsonb_build_object('lifecycle', lifecycle);
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER gateway_release_preserve_legacy_agent_lifecycle
    BEFORE INSERT ON gateway_release_revisions FOR EACH ROW
    WHEN (NEW.project_id = '' AND NEW.draft_id = '')
    EXECUTE FUNCTION gateway_preserve_legacy_agent_lifecycle();
