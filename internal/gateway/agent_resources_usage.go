package gateway

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
)

type resourceUsagePosition struct {
	ResourceID     string        `json:"resource_id"`
	FilterRevision int64         `json:"filter_revision"`
	Target         ReleaseTarget `json:"target"`
	Revision       int64         `json:"revision"`
}

const resourceUsageTargets = `WITH targets AS (
	SELECT ''::text AS project_id,''::text AS workspace_id,a.id AS agent_id,a.agent_resources,
		(SELECT max(r.revision) FROM gateway_release_revisions r
		 WHERE r.project_id='' AND r.workspace_id='' AND r.agent_id=a.id) AS target_revision
	FROM gateway_company_agents a
	WHERE a.deleted_at IS NULL AND
		(a.agent_resources @> jsonb_build_object('harness_refs',$3::jsonb) OR
		 a.agent_resources @> jsonb_build_object('allowed_harness_refs',$3::jsonb) OR
		 a.agent_resources @> jsonb_build_object('required_skill_refs',$3::jsonb) OR
		 a.agent_resources @> jsonb_build_object('allowed_skill_refs',$3::jsonb) OR
		 a.agent_resources @> jsonb_build_object('default_skill_refs',$3::jsonb))
	UNION ALL
	SELECT a.project_id,a.workspace_id,a.agent_id,a.agent_resources,
		(SELECT max(r.revision) FROM gateway_release_revisions r
		 WHERE r.project_id=a.project_id AND r.workspace_id=a.workspace_id AND r.agent_id=a.agent_id)
	FROM gateway_workspace_agents a
	WHERE (a.agent_resources @> jsonb_build_object('harness_refs',$3::jsonb) OR
		a.agent_resources @> jsonb_build_object('platform_skill_refs',$3::jsonb) OR
		a.agent_resources @> jsonb_build_object('project_skill_refs',$3::jsonb))
), visible AS (
	SELECT t.project_id,t.workspace_id,t.agent_id,t.target_revision,
		(item.value->>'revision')::bigint AS rev,
		array_agg((CASE WHEN t.project_id='' THEN '' ELSE '/customization' END) ||
		'/agent_resources/' || field.key || '/' || (item.ordinality-1)::text
		ORDER BY array_position(ARRAY['harness_refs','allowed_harness_refs','required_skill_refs',
			'allowed_skill_refs','default_skill_refs','platform_skill_refs','project_skill_refs'],field.key),
		item.ordinality) AS fields
	FROM targets t JOIN LATERAL jsonb_each(t.agent_resources) field ON true
	JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(field.value)='array'
		THEN field.value ELSE '[]'::jsonb END) WITH ORDINALITY item(value,ordinality) ON true
	WHERE item.value->>'resource_id'=$1 AND ($2::bigint=0 OR (item.value->>'revision')::bigint=$2)
	  AND field.key IN ('harness_refs','allowed_harness_refs','required_skill_refs','allowed_skill_refs',
	    'default_skill_refs','platform_skill_refs','project_skill_refs') AND `

func readAgentResourceUsage(op *operation, resource AgentResource, revision int64, limit int, cursor string) (reply, error) {
	var after resourceUsagePosition
	if cursor != "" {
		decoded, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil || len(cursor) > 2048 || json.Unmarshal(decoded, &after) != nil ||
			after.ResourceID != resource.ResourceID || after.FilterRevision != revision ||
			!after.Target.Scope.valid() || !validID(after.Target.AgentID) || after.Revision < 1 {
			return reply{}, invalid("Invalid resource usage cursor")
		}
	}
	filter, err := json.Marshal([]map[string]string{{"resource_id": resource.ResourceID}})
	if err != nil {
		return reply{}, err
	}
	args := []any{resource.ResourceID, revision, string(filter)}
	access := op.scopeFilter("t.project_id", "t.workspace_id", &args, RolePlatformAdmin, RoleProjectAdmin, RoleAuditor)
	query := resourceUsageTargets + access + " GROUP BY t.project_id,t.workspace_id,t.agent_id,t.target_revision,rev)"
	page := agentResourceUsagePage{Usage: []agentResourceUsage{}}
	if err := op.row(query+" SELECT count(*) FROM visible", args...).Scan(&page.Total); err != nil {
		return reply{}, err
	}
	position := len(args) + 1
	args = append(args, after.Target.ProjectID, after.Target.WorkspaceID, after.Target.AgentID, after.Revision, limit+1)
	paging := fmt.Sprintf(" WHERE (project_id,workspace_id,agent_id,rev)>($%d,$%d,$%d,$%d) ORDER BY project_id,workspace_id,agent_id,rev LIMIT $%d",
		position, position+1, position+2, position+3, position+4)
	rows, err := op.rows(query+" SELECT project_id,workspace_id,agent_id,target_revision,rev,to_json(fields) FROM visible"+paging, args...)
	if err != nil {
		return reply{}, err
	}
	usage, err := collect(rows, func(row scanner) (agentResourceUsage, error) {
		u := agentResourceUsage{Ref: AgentResourceReference{ResourceID: resource.ResourceID}}
		var fields []byte
		err := row.Scan(&u.Target.ProjectID, &u.Target.WorkspaceID, &u.Target.AgentID, &u.TargetRevision, &u.Ref.Revision, &fields)
		if err == nil {
			err = json.Unmarshal(fields, &u.Fields)
		}
		return u, err
	})
	if err != nil {
		return reply{}, err
	}
	if len(usage) > limit {
		last := usage[limit-1]
		raw, err := json.Marshal(resourceUsagePosition{resource.ResourceID, revision, last.Target, last.Ref.Revision})
		if err != nil {
			return reply{}, err
		}
		page.NextCursor = base64.RawURLEncoding.EncodeToString(raw)
		usage = usage[:limit]
	}
	page.Usage = usage
	return respond(http.StatusOK, page), nil
}
