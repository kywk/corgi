package gateway

import (
	"database/sql"
	"encoding/json"
	"time"

	"github.com/lib/pq"
	"github.com/whippet/corgi/internal/agentresources"
)

var errChildLoadUnverified = &apiError{409, "resource_load_unverified", "No verified resource load for this attempt"}

type childLoad struct {
	attempt, manifest, policy string
	version                   int64
	claimed, until            time.Time
	event                     agentresources.LoadReceipt
	snapshot                  CompanyAgentSnapshot
}

type childSkill struct {
	agentresources.Ref
	name, textDigest, packageDigest string
	assets                          []string
}

// Called after T read authorization. Use only the task's own lease, even
// when it has not finished yet. A successful finish is not a load report.
func (op *operation) childResources(taskID string) (crObject, error) {
	var load childLoad
	var raw, event []byte
	err := op.row(`SELECT a.id,a.lease_version,a.claimed_at,least(a.reclaimed_at,a.expires_at),
 a.agent_resource_manifest_sha256,a.agent_resource_policy_snapshot_digest,a.agent_resource_load_receipt,t.agent_snapshot
 FROM gateway_tasks t JOIN gateway_attempts a ON a.id=t.attempt_id AND a.task_id=t.id
 WHERE t.id=$1 AND t.subproject_epoch IS NOT NULL AND a.kind='managed'
 AND a.agent_resource_load_receipt IS NOT NULL AND a.agent_resource_policy_snapshot_digest IS NOT NULL
 AND t.payload_purged_at IS NULL AND NOT (`+taskResourcePolicyEmergency+`) AND NOT (`+taskPinnedResourceRevoked+`)`, taskID).
		Scan(&load.attempt, &load.version, &load.claimed, &load.until, &load.manifest, &load.policy, &event, &raw)
	if err == sql.ErrNoRows {
		return nil, errChildLoadUnverified
	}
	if err != nil {
		return nil, err
	}
	if json.Unmarshal(event, &load.event) != nil || json.Unmarshal(raw, &load.snapshot) != nil {
		return nil, errChildLoadUnverified
	}

	// Expose only explicit client mounts or an included local override
	// pinned to this task. A global baseline does not grant visibility.
	rows, err := op.rows(`WITH approved AS (
 SELECT g.resource_id,g.resource_revision
 FROM gateway_task_binding_pins b JOIN gateway_binding_resources r
 USING(workspace_id,project_id,access_client_id,binding_id,binding_revision)
 JOIN gateway_platform_resource_grants g ON (g.workspace_id,g.project_id,g.access_client_id,g.resource_id,g.resource_revision)=
 (r.workspace_id,r.project_id,r.access_client_id,r.platform_resource_id,r.resource_revision)
 WHERE b.task_id=$1 AND g.revoked_at IS NULL
 UNION
 SELECT o.resource_id,o.resource_revision
 FROM gateway_tasks t
 CROSS JOIN LATERAL jsonb_array_elements(t.agent_snapshot#>'{agent_resource_policy,decisions}') d
 JOIN gateway_agent_resource_policy_project_overrides o
 ON o.resource_id=d->>'resource_id' AND o.policy_revision::text=d->>'policy_revision'
 AND o.resource_revision::text=d->>'resource_revision'
 WHERE t.id=$1 AND (o.workspace_id,o.project_id)=(t.workspace_id,t.project_id)
 AND d->>'policy_source'='project_override' AND d->>'included'='true'
 AND o.state=d->>'state' AND o.state<>'blocked'
 )
 SELECT v.resource_id,v.revision,'platform.'||(v.settings->>'slug'),v.text_sha256,
 v.settings#>>'{package,sha256}', ARRAY(SELECT x.sha256 FROM gateway_agent_resource_attempt_assets x
 WHERE x.attempt_id=$2 AND x.lease_version=$3 AND x.resource_id=v.resource_id AND x.revision=v.revision
 ORDER BY x.attachment_index)
 FROM approved g
 JOIN gateway_agent_resources a ON a.id=g.resource_id
 JOIN gateway_agent_resource_versions v ON v.resource_id=a.id AND v.revision=g.resource_revision
 WHERE a.archive IS NULL AND a.kind='skill'
 AND v.body_purged_at IS NULL AND v.settings#>>'{package,sha256}' IS NOT NULL ORDER BY v.resource_id`, taskID, load.attempt, load.version)
	if err != nil {
		return nil, err
	}
	approved, err := collect(rows, func(row scanner) (childSkill, error) {
		var s childSkill
		err := row.Scan(&s.ResourceID, &s.Revision, &s.name, &s.textDigest, &s.packageDigest, pq.Array(&s.assets))
		return s, err
	})
	if err != nil {
		return nil, err
	}
	return load.resources(approved)
}

func (l childLoad) resources(approved []childSkill) (crObject, error) {
	e := l.event
	p, m := l.snapshot.ResourcePolicy, l.snapshot.Resources
	if e.AttemptID != l.attempt || !validID(e.EventID) || e.Status != "loaded" || e.ErrorCode != "" ||
		e.ReportedAt.Before(l.claimed) || e.ReportedAt.After(l.until) || p == nil || m == nil {
		return nil, errChildLoadUnverified
	}
	wire, err := p.WorkerManifest(m)
	if err != nil || !wire.VerifyText() || e.ManifestSHA256 != l.manifest || wire.ManifestSHA256 != l.manifest ||
		e.PolicySnapshotDigest != l.policy || wire.PolicySnapshotDigest != l.policy {
		return nil, errResourceLoadDigestMismatch
	}
	entries := make(map[agentresources.Ref]agentresources.Entry)
	for _, entry := range m.Entries {
		if entry.Kind == "skill" && entry.Ref != nil && entry.Package != nil {
			if _, ok := entries[*entry.Ref]; ok {
				return nil, errResourceLoadDigestMismatch
			}
			entries[*entry.Ref] = entry
		}
	}
	skills := make([]crObject, 0, len(approved))
	for _, pin := range approved {
		entry, ok := entries[pin.Ref]
		if !ok {
			return nil, errChildLoadUnverified
		}
		pkg := entry.Package
		if entry.TextSHA256 != pin.textDigest || pkg.SHA256 != pin.packageDigest ||
			validateAgentResourcePackage(entry.Kind, pkg, entry.TextSHA256, entry.RequiredTools) != nil {
			return nil, errResourceLoadDigestMismatch
		}
		if len(pin.assets) != len(pkg.Attachments) {
			return nil, errChildLoadUnverified
		}
		files := make([]crObject, 0, len(pin.assets))
		for i, file := range pkg.Attachments {
			if file.SHA256 != pin.assets[i] {
				return nil, errResourceLoadDigestMismatch
			}
			files = append(files, crObject{"path": file.Path, "sha256": file.SHA256})
		}
		skills = append(skills, crObject{"name": pin.name, "version": pkg.Version, "manifestSha256": l.manifest, "files": files, "loaded": true})
	}
	return crObject{"skills": skills}, nil
}
