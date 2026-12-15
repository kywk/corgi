package gateway

const purgeAgentResourceBodySQL = `WITH selected AS MATERIALIZED (
	SELECT v.resource_id,v.revision,v.draft_version FROM gateway_agent_resource_versions v
	JOIN gateway_agent_resources r ON r.id=v.resource_id
	LEFT JOIN gateway_agent_resource_revocations x ON x.resource_id=v.resource_id AND x.revision=v.revision
	WHERE v.body_purged_at IS NULL AND (r.archive IS NOT NULL OR x.revocation IS NOT NULL)
	AND (($1='' AND $2='') OR (r.workspace_id=$2 AND r.project_id=$1))
	AND GREATEST(v.published_at,(r.archive->>'at')::timestamptz,(x.revocation->>'at')::timestamptz)<$3
	AND NOT EXISTS (SELECT 1 FROM gateway_company_agents a WHERE a.deleted_at IS NULL
		AND gateway_agent_resource_has_reference(a.agent_resources,v.resource_id,v.revision))
	AND NOT EXISTS (SELECT 1 FROM gateway_project_agents s
		WHERE gateway_agent_resource_has_reference(s.agent_resources,v.resource_id,v.revision))
	AND NOT EXISTS (SELECT 1 FROM gateway_release_drafts d
		WHERE d.published_revision=0 AND gateway_agent_resource_has_reference(d.settings,v.resource_id,v.revision))
	AND NOT EXISTS (SELECT 1 FROM gateway_publication_live_resource_settings w
		WHERE gateway_agent_resource_has_reference(w.settings,v.resource_id,v.revision))
	AND NOT EXISTS (SELECT 1 FROM gateway_tasks t WHERE t.payload_purged_at IS NULL
		AND t.agent_snapshot ? 'agent_resources'
		AND (t.agent_snapshot#>'{agent_resources,entries}') @>
			jsonb_build_array(jsonb_build_object('ref',jsonb_build_object('resource_id',v.resource_id,'revision',v.revision))))
	AND NOT EXISTS (SELECT 1 FROM gateway_task_agent_resource_pins pin JOIN gateway_tasks t ON t.id=pin.task_id
		WHERE pin.resource_id=v.resource_id AND pin.revision=v.revision AND t.payload_purged_at IS NULL)
	AND NOT EXISTS (SELECT 1 FROM gateway_evaluation_runs e WHERE e.status IN ('queued','running')
		AND (r.workspace_id IS NULL OR (e.workspace_id=r.workspace_id AND e.project_id=r.project_id)))
	AND NOT EXISTS (SELECT 1 FROM gateway_audit e WHERE e.resource_id=v.resource_id
		AND (e.revision=0 OR e.revision=v.revision) AND (e.audit_retained OR e.export_retained))
	ORDER BY v.published_at,v.resource_id,v.revision LIMIT $4
), remove_assets AS (
	DELETE FROM gateway_agent_resource_version_attachments a USING selected s
	WHERE a.resource_id=s.resource_id AND a.revision=s.revision
), scrub_replays AS (
	UPDATE gateway_agent_resource_operations o
	SET response_body=convert_to((CASE
		WHEN (convert_from(o.response_body,'UTF8')::jsonb->>'revision')=s.revision::text
		THEN (convert_from(o.response_body,'UTF8')::jsonb-'settings') || jsonb_build_object('body_purged_at',$5::timestamptz)
		ELSE convert_from(o.response_body,'UTF8')::jsonb #- '{draft,settings}'
	END)::text,'UTF8')
	FROM selected s WHERE o.resource_id=s.resource_id AND (
		(convert_from(o.response_body,'UTF8')::jsonb->>'revision')=s.revision::text OR
		(convert_from(o.response_body,'UTF8')::jsonb#>>'{draft,draft_version}')=s.draft_version::text)
)
UPDATE gateway_agent_resource_versions v SET settings=v.settings-'text_body',body_purged_at=$5
FROM selected s WHERE v.resource_id=s.resource_id AND v.revision=s.revision`

const purgeUnreferencedAgentResourceBlobs = `DELETE FROM gateway_agent_resource_blobs blob
	WHERE NOT EXISTS (SELECT 1 FROM gateway_agent_resource_version_attachments v WHERE v.sha256=blob.sha256)
	AND NOT EXISTS (SELECT 1 FROM gateway_agent_resource_draft_attachments d WHERE d.sha256=blob.sha256)
	AND NOT EXISTS (SELECT 1 FROM gateway_registration_candidates c WHERE c.text_sha256=blob.sha256)`
