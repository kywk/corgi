-- Workbench publication revisions share the release lifecycle. The subject
-- begins with '@', which cannot occur in a legacy Agent ID.
CREATE VIEW gateway_workbench_publications AS
SELECT m.workspace_id, m.project_id, r.revision, r.settings
FROM gateway_workbench_scope_mappings m
JOIN gateway_release_revisions r ON r.project_id=m.legacy_project_id
    AND r.workspace_id=m.legacy_workspace_id AND r.agent_id='@workbench-publication';

-- A live publication can still use resources from old company and assignment
-- revisions after the legacy projections move on. Keep their bodies available.
CREATE VIEW gateway_workbench_live_resource_settings AS
WITH current_publications AS (
    SELECT DISTINCT ON (project_id, workspace_id) project_id, workspace_id, settings
    FROM gateway_release_revisions WHERE agent_id='@workbench-publication'
    ORDER BY project_id, workspace_id, revision DESC
), candidates AS (
    SELECT project_id, workspace_id, settings FROM current_publications
    UNION ALL
    SELECT project_id, workspace_id, settings FROM gateway_release_drafts
    WHERE agent_id='@workbench-publication' AND published_revision=0
), agents AS (
    SELECT c.project_id, c.workspace_id, pin.key AS agent_id, pin.value
    FROM candidates c CROSS JOIN LATERAL jsonb_each(c.settings->'agents') pin
)
SELECT settings FROM current_publications
UNION ALL
SELECT r.settings FROM agents a JOIN gateway_release_revisions r ON r.agent_id=a.agent_id AND (
    (r.project_id='' AND r.workspace_id='' AND r.revision=(a.value->>'company_revision')::bigint) OR
    (r.project_id=a.project_id AND r.workspace_id=a.workspace_id AND r.revision=(a.value->>'assignment_revision')::bigint)
);

-- Persist all route pins, including an explicitly mounted Group resource
-- shadowed by the selected Agent. Clearing an emergency never revives old work.
CREATE OR REPLACE FUNCTION gateway_task_agent_resource_refs(snapshot jsonb)
RETURNS TABLE(resource_id text, revision bigint) LANGUAGE sql IMMUTABLE STRICT AS $$
    SELECT e #>> '{ref,resource_id}', (e #>> '{ref,revision}')::bigint
    FROM jsonb_array_elements(snapshot #> '{agent_resources,entries}') e
    WHERE e ? 'ref'
    UNION
    SELECT d->>'resource_id', (d->>'resource_revision')::bigint
    FROM jsonb_array_elements(snapshot #> '{agent_resource_policy,decisions}') d
    WHERE (d->>'included')::boolean OR (d->>'hard_controls')::boolean OR d->>'state'='required'
    UNION
    SELECT p->>'resource_id', (p->>'revision')::bigint
    FROM jsonb_array_elements(snapshot->'workbench_resource_pins') p
$$;
