package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/mount"
	"github.com/whippet/corgi/internal/platform/explain"
)

// AgentMount is one mount of the edited Agent version.
type AgentMount struct {
	mount.Ref
	Kind     string `json:"kind"`
	Slug     string `json:"slug"`
	Name     string `json:"name"`
	SHA256   string `json:"sha256"`
	Latest   int64  `json:"latestRevision"`
	Status   string `json:"status"`
	Archived bool   `json:"archived"`
}

// MountedResource is what consumers see. It has no content.
type MountedResource struct {
	Kind     string `json:"kind"`
	Slug     string `json:"slug"`
	Name     string `json:"name"`
	Revision int64  `json:"revision"`
}

// UnrevokedMember holds for a publication member m whose Agent version may
// start new work.
const UnrevokedMember = `NOT EXISTS (SELECT FROM catalog_agent_version_resources mounted JOIN catalog_resource_versions content
 ON (content.workspace_id,content.project_id,content.resource_id,content.version)=(mounted.workspace_id,mounted.project_id,mounted.resource_id,mounted.resource_version)
 WHERE (mounted.workspace_id,mounted.project_id,mounted.agent_id,mounted.agent_version)=(m.workspace_id,m.project_id,m.agent_id,m.agent_version)
 AND content.revocation IS NOT NULL)`

// mountList identifies the mounts of Agent version a for comparison.
const mountList = `coalesce((SELECT jsonb_agg(jsonb_build_array(x.resource_id,x.resource_version) ORDER BY x.position) FROM catalog_agent_version_resources x
 WHERE (x.workspace_id,x.project_id,x.agent_id,x.agent_version)=(a.workspace_id,a.project_id,a.agent_id,a.version)),'[]')`

// queryer is a pool or a transaction.
type queryer interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

const mountFrom = ` FROM catalog_agent_version_resources x
 JOIN catalog_resource_versions v ON (v.workspace_id,v.project_id,v.resource_id,v.version)=(x.workspace_id,x.project_id,x.resource_id,x.resource_version)
 JOIN catalog_resources r ON (r.workspace_id,r.project_id,r.resource_id)=(x.workspace_id,x.project_id,x.resource_id) `

// AgentMounts lists the mounts of one Agent version in order.
func (s Store) AgentMounts(ctx context.Context, q Scope, agentID string, version int64) ([]AgentMount, error) {
	return readMounts(ctx, s.Pool, q, agentID, version)
}

func readMounts(ctx context.Context, db queryer, q Scope, agentID string, version int64) ([]AgentMount, error) {
	rows, err := db.Query(ctx, `SELECT x.resource_id,x.resource_version,r.kind,v.publication->>'slug',v.publication->>'name',v.sha256,
 (SELECT max(latest.version) FROM catalog_resource_versions latest WHERE (latest.workspace_id,latest.project_id,latest.resource_id)=(x.workspace_id,x.project_id,x.resource_id)),
 CASE WHEN v.revocation IS NULL THEN 'published' ELSE 'revoked' END,r.archive IS NOT NULL`+mountFrom+`
 WHERE x.workspace_id=$1 AND x.project_id=$2 AND x.agent_id=$3 AND x.agent_version=$4 ORDER BY x.position`, q.WorkspaceID, q.ProjectID, agentID, version)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (AgentMount, error) {
		var m AgentMount
		return m, row.Scan(&m.ResourceID, &m.Revision, &m.Kind, &m.Slug, &m.Name, &m.SHA256, &m.Latest, &m.Status, &m.Archived)
	})
}

// Member names an Agent inside one published revision.
type Member struct {
	Scope
	Alias    string
	Revision int64
	AgentID  string
}

// PinnedMounts returns the content that the reviewed version of a member
// mounts, or mount.ErrRevoked when it may not start new work.
func PinnedMounts(ctx context.Context, db queryer, m Member) ([]mount.Resource, error) {
	rows, err := db.Query(ctx, `SELECT r.kind,x.resource_id,x.resource_version,v.publication->>'slug',v.publication->>'name',v.sha256,
 v.publication->>'contentFormat',v.publication->'settings'->>'textBody',v.publication->'settings'->'requiredTools',v.revocation IS NOT NULL`+mountFrom+`
 JOIN catalog_publication_members m ON (m.workspace_id,m.project_id,m.agent_id,m.agent_version)=(x.workspace_id,x.project_id,x.agent_id,x.agent_version)
 WHERE m.workspace_id=$1 AND m.project_id=$2 AND m.alias=$3 AND m.revision=$4 AND m.agent_id=$5 ORDER BY x.position`,
		m.WorkspaceID, m.ProjectID, m.Alias, m.Revision, m.AgentID)
	if err != nil {
		return nil, err
	}
	revoked := false
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (mount.Resource, error) {
		var r mount.Resource
		var off bool
		err := row.Scan(&r.Kind, &r.ResourceID, &r.Revision, &r.Slug, &r.Name, &r.SHA256, &r.ContentFormat, &r.Text, &r.RequiredTools, &off)
		if r.RequiredTools == nil {
			r.RequiredTools = []string{}
		}
		revoked = revoked || off
		return r, err
	})
	if err == nil && revoked {
		return nil, mount.ErrRevoked
	}
	return list, err
}

// checkMounts validates the mounts of an Agent version about to be written.
// Kept lists the mounts of the version it replaces: those may stay after their
// resource was archived.
func checkMounts(ctx context.Context, tx pgx.Tx, a UpstreamAgent, kept []mount.Ref) error {
	if len(a.Mounts) == 0 {
		return nil
	}
	if len(a.Mounts) > mount.MaxItems {
		return explain.New(ErrInvalid, explain.MountLimitExceeded, explain.Params{"max": mount.MaxItems})
	}
	ids := make([]string, len(a.Mounts))
	for i, m := range a.Mounts {
		if slices.Contains(ids[:i], m.ResourceID) {
			return explain.New(ErrInvalid, explain.MountDuplicated, nil)
		}
		ids[i] = m.ResourceID
	}
	total := 0
	for _, m := range a.Mounts {
		size, err := mountable(ctx, tx, a.Scope, m, slices.Contains(kept, m))
		if err != nil {
			return err
		}
		total += size
	}
	if total > mount.MaxBytes {
		return explain.New(ErrInvalid, explain.MountTooLarge, explain.Params{"total": total, "max": mount.MaxBytes})
	}
	return nil
}

// mountable returns the text size. The share lock keeps a concurrent archive
// or revocation from slipping in before the Agent version is written.
func mountable(ctx context.Context, tx pgx.Tx, q Scope, m mount.Ref, kept bool) (int, error) {
	var name string
	var size int
	var archived, revoked bool
	err := tx.QueryRow(ctx, `SELECT r.name,(v.publication->>'textSizeBytes')::integer,r.archive IS NOT NULL,v.revocation IS NOT NULL
 FROM catalog_resources r JOIN catalog_resource_versions v USING(workspace_id,project_id,resource_id)
 WHERE r.workspace_id=$1 AND r.project_id=$2 AND r.resource_id=$3 AND v.version=$4 FOR SHARE`, q.WorkspaceID, q.ProjectID, m.ResourceID, m.Revision).Scan(&name, &size, &archived, &revoked)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return 0, explain.New(ErrInvalid, explain.MountVersionNotFound, explain.Params{"resourceId": m.ResourceID, "revision": m.Revision})
	case err != nil:
		return 0, err
	case revoked:
		return 0, explain.New(ErrInvalid, explain.MountVersionRevoked, explain.Params{"name": name, "revision": m.Revision})
	case archived && !kept:
		return 0, explain.New(ErrInvalid, explain.MountResourceArchived, explain.Params{"name": name})
	}
	return size, nil
}

// checkMountSupport refuses mounts that the Agent would silently ignore.
func checkMountSupport(a UpstreamAgent) error {
	if len(a.Mounts) == 0 || a.ConnectionMode != "direct" || mount.Supported(a.AgentCard) {
		return nil
	}
	return explain.New(ErrInvalid, explain.MountUnsupported, explain.Params{"extension": mount.URI})
}

func insertMounts(ctx context.Context, tx pgx.Tx, a UpstreamAgent) error {
	if len(a.Mounts) == 0 {
		return nil
	}
	raw, err := json.Marshal(a.Mounts)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO catalog_agent_version_resources(workspace_id,project_id,agent_id,agent_version,position,resource_id,resource_version)
 SELECT $1,$2,$3,$4,item.position,item.value->>'resourceId',(item.value->>'revision')::bigint
 FROM jsonb_array_elements($5::jsonb) WITH ORDINALITY item(value,position)`, a.WorkspaceID, a.ProjectID, a.AgentID, a.Version, string(raw))
	return err
}

// updateMounts carries the mounts of version a.Version over, or replaces them.
func updateMounts(ctx context.Context, tx pgx.Tx, a *UpstreamAgent, next *[]mount.Ref) error {
	list, err := readMounts(ctx, tx, a.Scope, a.AgentID, a.Version)
	if err != nil {
		return err
	}
	for _, m := range list {
		a.Mounts = append(a.Mounts, m.Ref)
	}
	if next != nil {
		kept := a.Mounts
		a.Mounts = *next
		if err := checkMounts(ctx, tx, *a, kept); err != nil {
			return err
		}
	}
	return checkMountSupport(*a)
}
