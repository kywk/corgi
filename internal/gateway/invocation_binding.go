package gateway

import (
	"database/sql"
	"encoding/json"
	"slices"

	"github.com/whippet/corgi/internal/agentresources"
)

// applyBindingSnapshot starts from a freshly resolved publication member.
// Admission and dispatch own lifecycle checks (disabled can finish in flight).
func (op *operation) applyBindingSnapshot(scope Scope, client string, pin reviewPin, snapshot *CompanyAgentSnapshot) error {
	args := []any{scope.WorkspaceID, scope.ProjectID, client, pin.ID, pin.Revision}
	var policy struct {
		Tools      []string `json:"requiredTools"`
		Hashes     []string `json:"resourceHashes"`
		Governance agentResourceGovernance
	}
	var raw []byte
	err := op.row(`SELECT b.policy_snapshot FROM gateway_binding_revisions b
 JOIN gateway_binding_members m ON (m.workspace_id,m.project_id,m.access_client_id,m.binding_id,m.binding_revision)=
 (b.workspace_id,b.project_id,b.access_client_id,b.binding_id,b.revision)
 JOIN gateway_agent_grants g ON g.workspace_id=m.workspace_id AND g.agent_id=m.agent_id
 JOIN gateway_publication_members pm ON (pm.workspace_id,pm.project_id,pm.publication_id,pm.revision,pm.agent_id)=
 (m.workspace_id,m.project_id,m.publication_id,m.publication_revision,m.agent_id)
 WHERE b.workspace_id=$1 AND b.project_id=$2 AND b.access_client_id=$3 AND b.binding_id=$4 AND b.revision=$5
 AND b.status IN ('enabled','retired','disabled') AND m.agent_id=$6 AND pm.assignment_revision=$7
 AND g.enabled AND b.policy_snapshot->'grants'->m.agent_id=to_jsonb(g.revision)
 AND b.policy_snapshot->'policyRevision'=to_jsonb($8::bigint)
 AND coalesce(b.policy_snapshot->>'capability',$9)=$9
 AND ((pm.kind='managed' AND b.policy_snapshot->>('snapshot:'||m.agent_id)=$10)
 OR (pm.kind='remote' AND $11))
 AND coalesce(b.contract_snapshot->'requiredTools',b.policy_snapshot->'requiredTools')=b.policy_snapshot->'requiredTools'
 AND m.permission_ceiling->'tools'=b.policy_snapshot->'requiredTools'
 AND m.permission_ceiling->'capabilities'=b.contract_snapshot->'capabilities'
 AND m.permission_ceiling->'skills'=b.contract_snapshot->'skills'
 AND m.permission_ceiling->'harnesses'=b.contract_snapshot->'harnesses'
 FOR SHARE OF b`, append(args, snapshot.AgentID, snapshot.AssignmentRevision, snapshot.PolicyVersion, snapshot.Capability, crHash(reviewJSON(snapshot)), snapshot.ResourcePolicy == nil)...).Scan(&raw)
	if err == sql.ErrNoRows {
		return errPolicy
	}
	if err != nil {
		return err
	}
	if err = json.Unmarshal(raw, &policy); err != nil {
		return err
	}
	scoped := *op
	scoped.event.WorkspaceID = scope.WorkspaceID
	governance, err := scoped.agentResourceGovernance(scope.ProjectID)
	if err != nil {
		return err
	}
	if governance != policy.Governance || policy.Tools == nil || policy.Hashes == nil || !subset(policy.Tools, snapshot.Tools) {
		return errPolicy
	}
	if snapshot.ResourcePolicy == nil {
		if len(policy.Hashes)+len(policy.Tools) > 0 {
			return errPolicy
		}
		return nil
	}
	if snapshot.Resources == nil {
		return errPolicy
	}
	for _, entry := range snapshot.Resources.Entries {
		if !subset(entry.RequiredTools, policy.Tools) {
			return errPolicy
		}
	}
	if err = op.mountBindingResources(args, policy.Hashes, policy.Tools, snapshot); err != nil {
		return err
	}
	return restrictInvocationTools(snapshot, policy.Tools)
}

func restrictInvocationTools(snapshot *CompanyAgentSnapshot, tools []string) error {
	p := snapshot.ResourcePolicy
	if !subset(tools, snapshot.Tools) || !subset(tools, p.Resolution.ToolAllowlist) {
		return errPolicy
	}
	snapshot.Tools = tools
	p.Resolution.ToolAllowlist = tools
	var err error
	p.PolicySnapshotDigest, err = p.Hash()
	if err != nil {
		return err
	}
	manifest, err := p.WorkerManifest(snapshot.Resources)
	if err != nil || !manifest.VerifyText() {
		return errPolicy
	}
	return nil
}

// Read every position, including inaccessible ones. A missing grant, purged
// body or revoked dependency must reject the entire composition.
func (op *operation) mountBindingResources(args []any, hashes, tools []string, snapshot *CompanyAgentSnapshot) error {
	rows, err := op.rows(`SELECT br.position,br.source,br.resource_id,br.resource_revision,
 coalesce(r.kind,''),coalesce(v.content_hash,''),coalesce(c.declaration,'{}'),coalesce(blob.content,''),coalesce(c.text_sha256,''),
 coalesce(v.status IN ('enabled','disabled','retired') AND g.can_reference AND NOT EXISTS (
 SELECT FROM gateway_agent_resource_revocations x WHERE (x.resource_id,x.revision)=(v.managed_resource_id,v.managed_revision))
 AND NOT EXISTS (SELECT FROM gateway_agent_resource_policy_emergency_blocks x WHERE x.resource_id=v.managed_resource_id
 AND x.restored_by_revision IS NULL AND (x.workspace_id IS NULL OR (x.workspace_id,x.project_id)=($1,$2))),false),
 EXISTS(SELECT FROM gateway_platform_resource_grants pg JOIN gateway_agent_resources a ON a.id=pg.resource_id
 JOIN gateway_agent_resource_versions av ON (av.resource_id,av.revision)=(pg.resource_id,pg.resource_revision)
 WHERE (pg.workspace_id,pg.project_id,pg.access_client_id,pg.resource_id,pg.resource_revision)=
 ($1,$2,$3,br.platform_resource_id,br.resource_revision) AND pg.revoked_at IS NULL AND a.archive IS NULL AND av.body_purged_at IS NULL
 AND NOT EXISTS (SELECT FROM gateway_agent_resource_revocations x WHERE (x.resource_id,x.revision)=(av.resource_id,av.revision))
 AND NOT EXISTS (SELECT FROM gateway_agent_resource_policy_emergency_blocks x WHERE x.resource_id=a.id
 AND x.restored_by_revision IS NULL AND (x.workspace_id IS NULL OR (x.workspace_id,x.project_id)=($1,$2))))
 FROM gateway_binding_resources br
 LEFT JOIN gateway_registration_resources r ON (r.workspace_id,r.project_id,r.id)=($1,$2,br.project_resource_id)
 LEFT JOIN gateway_namespace_grants g ON (g.workspace_id,g.project_id,g.access_client_id,g.namespace)=($1,$2,$3,r.namespace)
 LEFT JOIN gateway_registration_resource_revisions v ON (v.workspace_id,v.project_id,v.resource_id,v.revision)=($1,$2,r.id,br.resource_revision)
 LEFT JOIN gateway_registration_candidates c ON (c.workspace_id,c.project_id,c.access_client_id,c.id)=($1,$2,v.source_client_id,v.candidate_id)
 LEFT JOIN gateway_agent_resource_blobs blob ON blob.sha256=c.text_sha256
 WHERE br.workspace_id=$1 AND br.project_id=$2 AND br.access_client_id=$3 AND br.binding_id=$4 AND br.binding_revision=$5
 ORDER BY br.position`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	m, p := snapshot.Resources, &snapshot.ResourcePolicy.Resolution
	if len(p.InstructionLayers) != 2 || p.InstructionLayers[1].Layer != agentresources.StandardInstructions {
		return errPolicy
	}
	n := 0
	for rows.Next() {
		var pos int
		var source, kind, hash, sha string
		var ref agentresources.Ref
		var raw, body []byte
		var granted, platform bool
		if err = rows.Scan(&pos, &source, &ref.ResourceID, &ref.Revision, &kind, &hash, &raw, &body, &sha, &granted, &platform); err != nil {
			return err
		}
		n++
		if pos != n || n > len(hashes) {
			return errPolicy
		}
		if source == "platform" {
			if !platform || !slices.ContainsFunc(m.Entries, func(e agentresources.Entry) bool {
				return e.Ref != nil && *e.Ref == ref && e.TextSHA256 == hashes[n-1]
			}) {
				return errPolicy
			}
			continue
		}
		if source != "project" || !granted || hash != hashes[n-1] || len(body) == 0 || agentresources.Digest(body) != sha {
			return errPolicy
		}
		var declaration struct{ RequiredTools []string }
		if json.Unmarshal(raw, &declaration) != nil || !subset(declaration.RequiredTools, tools) {
			return errPolicy
		}
		e := resourceTextEntry(kind, "project_resource", "project", string(body), declaration.RequiredTools)
		m.Entries = append(m.Entries, e)
		m.ResolvedTextSizeBytes += e.TextSizeBytes
		e.TextBody = ""
		layer := &p.InstructionLayers[1]
		layer.Entries = append(layer.Entries, agentresources.PolicyEntry{Entry: e})
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if n != len(hashes) {
		return errPolicy
	}
	m.ManifestSHA256 = m.Hash()
	p.ResolvedTextSizeBytes = m.ResolvedTextSizeBytes
	return nil
}
