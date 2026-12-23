package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// servingMember holds for a publication member m that consumers reach now.
const servingMember = `EXISTS (SELECT FROM catalog_published_targets t JOIN governance_publish_reviews r
 ON (r.workspace_id,r.project_id,r.alias,r.revision)=(t.workspace_id,t.project_id,t.alias,t.version)
 WHERE (t.workspace_id,t.project_id,t.alias,t.version)=(m.workspace_id,m.project_id,m.alias,m.revision) AND t.enabled AND r.status='approved')`

// ResourceUsage is one resource version that an Agent has mounted.
type ResourceUsage struct {
	AgentID   string `json:"agentId"`
	Alias     string `json:"alias"`
	AgentName string `json:"agentName"`
	Revision  int64  `json:"revision"`
	Current   bool   `json:"current"`
	Serving   bool   `json:"serving"`
}

// ResourceUsages lists the Agents whose edited or serving version mounts a
// resource. A zero revision selects every version.
func (s Store) ResourceUsages(ctx context.Context, c ResourceCommand, revision int64) ([]ResourceUsage, error) {
	if _, err := s.AdminResource(ctx, c); err != nil {
		return nil, err
	}
	rows, err := s.Pool.Query(ctx, `SELECT * FROM (
 SELECT a.agent_id,a.alias,a.name,x.resource_version,bool_or(x.agent_version=a.version) AS current,bool_or(EXISTS(SELECT FROM catalog_publication_members m
  WHERE (m.workspace_id,m.project_id,m.agent_id,m.agent_version)=(x.workspace_id,x.project_id,x.agent_id,x.agent_version) AND `+servingMember+`)) AS serving
 FROM catalog_agent_version_resources x JOIN catalog_upstream_agents a USING(workspace_id,project_id,agent_id)
 WHERE x.workspace_id=$1 AND x.project_id=$2 AND x.resource_id=$3 AND ($4::bigint=0 OR x.resource_version=$4)
 GROUP BY a.agent_id,a.alias,a.name,x.resource_version) used
 WHERE current OR serving ORDER BY alias,resource_version DESC`, c.WorkspaceID, c.ProjectID, c.ResourceID, revision)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ResourceUsage])
}

// RevokeResourceVersion permanently stops new work with one version. Repeating
// it returns the first result.
func (s Store) RevokeResourceVersion(ctx context.Context, c ResourceCommand, revision int64) (ResourceVersion, error) {
	var v ResourceVersion
	err := s.write(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, "SELECT "+publicationView+" FROM catalog_resource_versions"+resourceWhere+" AND version=$4 FOR UPDATE",
			c.WorkspaceID, c.ProjectID, c.ResourceID, revision).Scan(&v)
		if err != nil || v.Revocation != nil {
			return err
		}
		v.Status = "revoked"
		v.Revocation = &Lifecycle{ResourceActor{"human", c.Actor}, time.Now().UTC(), c.ChangeReasonCode}
		if _, err = tx.Exec(ctx, "UPDATE catalog_resource_versions SET revocation=$5"+resourceWhere+" AND version=$4",
			pgx.QueryExecModeDescribeExec, c.WorkspaceID, c.ProjectID, c.ResourceID, revision, v.Revocation); err != nil {
			return err
		}
		return c.record(ctx, tx, map[string]any{"revision": revision, "sha256": v.Digest})
	})
	return v, err
}

// ReviewedResource adds the identifier that lets a reviewer match versions.
type ReviewedResource struct {
	ResourceID string `json:"resourceId"`
	MountedResource
}

// MountChange compares what a member would mount with what consumers use now.
type MountChange struct {
	AgentID   string             `json:"agentId"`
	AgentName string             `json:"agentName"`
	Proposed  []ReviewedResource `json:"proposed"`
	Current   []ReviewedResource `json:"current"`
}

// Snapshot is one publication revision of a project.
type Snapshot struct {
	Alias    string `json:"alias"`
	Revision int64  `json:"revision"`
}

// memberMounts aggregates the mounts of publication member m.
const memberMounts = `coalesce((SELECT jsonb_agg(jsonb_build_object('resourceId',x.resource_id,'kind',r.kind,'slug',v.publication->>'slug','name',v.publication->>'name','revision',x.resource_version) ORDER BY x.position)` + mountFrom + `
 WHERE (x.workspace_id,x.project_id,x.agent_id,x.agent_version)=(m.workspace_id,m.project_id,m.agent_id,m.agent_version)),'[]')`

// MountChanges describes the members with mounts for each snapshot.
func (s Store) MountChanges(ctx context.Context, q Scope, snapshots []Snapshot) (map[Snapshot][]MountChange, error) {
	raw, err := json.Marshal(snapshots)
	if err != nil {
		return nil, err
	}
	rows, err := s.Pool.Query(ctx, `WITH asked AS (SELECT DISTINCT alias,revision FROM jsonb_to_recordset($3::jsonb) AS s(alias text,revision bigint)),
 proposed AS (SELECT m.alias,m.revision,m.agent_id,`+memberMounts+` AS mounts FROM asked JOIN catalog_publication_members m
  ON m.workspace_id=$1 AND m.project_id=$2 AND m.alias=asked.alias AND m.revision=asked.revision),
 serving AS (SELECT asked.alias,asked.revision,m.agent_id,`+memberMounts+` AS mounts FROM asked JOIN catalog_publication_members m
  ON m.workspace_id=$1 AND m.project_id=$2 AND m.alias=asked.alias WHERE `+servingMember+`)
 SELECT coalesce(proposed.alias,serving.alias),coalesce(proposed.revision,serving.revision),a.agent_id,a.name,coalesce(proposed.mounts,'[]'),coalesce(serving.mounts,'[]')
 FROM proposed FULL JOIN serving USING(alias,revision,agent_id)
 JOIN catalog_upstream_agents a ON a.workspace_id=$1 AND a.project_id=$2 AND a.agent_id=coalesce(proposed.agent_id,serving.agent_id)
 WHERE coalesce(proposed.mounts,'[]')<>'[]' OR coalesce(serving.mounts,'[]')<>'[]' ORDER BY 1,2,4,3`, q.WorkspaceID, q.ProjectID, string(raw))
	if err != nil {
		return nil, fmt.Errorf("mount changes: %w", err)
	}
	out := map[Snapshot][]MountChange{}
	var key Snapshot
	var change MountChange
	_, err = pgx.ForEachRow(rows, []any{&key.Alias, &key.Revision, &change.AgentID, &change.AgentName, &change.Proposed, &change.Current}, func() error {
		out[key] = append(out[key], change)
		change = MountChange{}
		return nil
	})
	return out, err
}
