package gateway

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"github.com/lib/pq"
	"github.com/whippet/corgi/internal/agentresources"
)

type agentResourceAttemptAsset struct {
	ID              string `json:"asset_id"`
	EntryIndex      int    `json:"entry_index"`
	AttachmentIndex int    `json:"attachment_index"`
	agentresources.Ref
	SHA256 string `json:"sha256"`
}

// Gateway binds asset handles while rendering an active assignment after inserting its
// attempt in the same transaction. Claim replay and heartbeat reuse the IDs.
// The manifest snapshot stays unchanged, including its package metadata.
func (op *operation) bindAttemptAgentResourceAssets(lease AttemptLease, m *agentresources.Manifest) (*agentresources.Manifest, error) {
	if m == nil || m.AttachmentsSizeBytes == 0 {
		return m, nil
	}
	rows, err := op.rows(`SELECT asset_id,entry_index,attachment_index,resource_id,revision,sha256
		FROM gateway_agent_resource_attempt_assets WHERE attempt_id=$1 AND lease_version=$2`, lease.ID, lease.LeaseVersion)
	if err != nil {
		return nil, err
	}
	prior, err := collect(rows, func(row scanner) (agentResourceAttemptAsset, error) {
		var a agentResourceAttemptAsset
		err := row.Scan(&a.ID, &a.EntryIndex, &a.AttachmentIndex, &a.ResourceID, &a.Revision, &a.SHA256)
		return a, err
	})
	if err != nil {
		return nil, err
	}
	existing := make(map[[2]int]agentResourceAttemptAsset, len(prior))
	for _, a := range prior {
		existing[[2]int{a.EntryIndex, a.AttachmentIndex}] = a
	}
	out := *m
	out.Entries = slices.Clone(m.Entries)
	var created []agentResourceAttemptAsset
	var count int
	for i := range out.Entries {
		entry := &out.Entries[i]
		if entry.Package == nil {
			continue
		}
		if entry.Ref == nil {
			return nil, errState
		}
		pkg := *entry.Package
		pkg.Attachments = slices.Clone(pkg.Attachments)
		for j := range pkg.Attachments {
			attachment := &pkg.Attachments[j]
			count++
			if len(prior) == 0 {
				id, err := randomID("asset-")
				if err != nil {
					return nil, err
				}
				created = append(created, agentResourceAttemptAsset{
					ID: id, EntryIndex: i, AttachmentIndex: j, Ref: *entry.Ref, SHA256: attachment.SHA256,
				})
				attachment.AssetID = id
				continue
			}
			a, ok := existing[[2]int{i, j}]
			if !ok || a.Ref != *entry.Ref || a.SHA256 != attachment.SHA256 {
				return nil, errState
			}
			attachment.AssetID = a.ID
		}
		entry.Package = &pkg
	}
	if len(prior) != 0 && count != len(prior) {
		return nil, errState
	}
	if len(created) != 0 {
		data, err := json.Marshal(created)
		if err != nil {
			return nil, err
		}
		if _, err := op.exec(`INSERT INTO gateway_agent_resource_attempt_assets
			(asset_id,attempt_id,lease_version,entry_index,attachment_index,resource_id,revision,sha256)
			SELECT asset_id,$1,$2,entry_index,attachment_index,resource_id,revision,sha256
			FROM jsonb_to_recordset($3::jsonb) AS a(asset_id text,entry_index integer,attachment_index integer,
				resource_id text,revision bigint,sha256 text)`, lease.ID, lease.LeaseVersion, data); err != nil {
			return nil, err
		}
	}
	return &out, nil
}

func getAttemptAgentResourceAttachment(op *operation) (reply, error) {
	assetID := op.request.PathValue("asset_id")
	if !validID(op.request.PathValue("attempt_id")) || !validID(assetID) {
		return reply{}, invalid("Invalid attempt_id or asset_id")
	}
	version, err := agentResourceAttachmentVersion(op.request, "lease_version")
	if err != nil {
		return reply{}, err
	}
	a, t, err := op.ownedAttempt(version)
	if err != nil {
		return reply{}, err
	}
	node, err := op.node(a.NodeID)
	if err != nil {
		return reply{}, err
	}
	if !node.allows(t.WorkspaceID, t.ProjectID) {
		return reply{}, errNotFound
	}
	if err := op.runningAttempt(a, t); err != nil {
		if err == errPolicy {
			return reply{}, errStale
		}
		return reply{}, err
	}
	if err := op.checkTaskResourcePolicy(t); err != nil {
		return reply{}, err
	}
	if err := validateAgentResourceBinaryHeaders(op.request); err != nil {
		return reply{}, err
	}
	var digest string
	var revoked bool
	var tools []string
	err = op.row(`SELECT a.sha256,ARRAY(SELECT jsonb_array_elements_text(v.settings->'required_tools')),EXISTS (
			SELECT 1 FROM gateway_agent_resource_attempt_assets x
			JOIN gateway_agent_resource_revocations r USING (resource_id,revision)
			WHERE x.attempt_id=a.attempt_id AND x.lease_version=a.lease_version)
		FROM gateway_agent_resource_attempt_assets a
		JOIN gateway_agent_resources r ON r.id=a.resource_id
		JOIN gateway_agent_resource_versions v ON v.resource_id=a.resource_id AND v.revision=a.revision
		WHERE a.attempt_id=$1 AND a.lease_version=$2 AND a.asset_id=$3 AND (r.workspace_id IS NULL OR (r.workspace_id=$4 AND r.project_id=$5))`,
		a.ID, a.LeaseVersion, assetID, t.WorkspaceID, t.ProjectID).Scan(&digest, pq.Array(&tools), &revoked)
	if err != nil {
		return reply{}, missing(err)
	}
	// execute already rechecks workspace, project, node and model policy. The
	// package's tools must still be part of the lease and the live Agent grant.
	if revoked || !subset(tools, t.Tools) {
		return reply{}, errStale
	}
	if len(tools) != 0 && t.AgentSnapshot != nil && t.AgentSnapshot.AgentRevision != 0 {
		var allowed bool
		if err := op.row(`SELECT EXISTS (SELECT 1 FROM gateway_company_agents
			WHERE id=$1 AND enabled AND deleted_at IS NULL AND $2::text[] <@ tools)`,
			t.AgentID, pq.Array(tools)).Scan(&allowed); err != nil {
			return reply{}, err
		}
		if !allowed {
			return reply{}, errStale
		}
	}
	var data []byte
	err = op.row(`SELECT content FROM gateway_agent_resource_blobs WHERE sha256=$1`, digest).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return reply{}, errAgentResourceAttachmentMissing
	}
	return respond(http.StatusOK, agentResourceAssetReply(data)), err
}
