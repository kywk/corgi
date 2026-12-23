package catalog

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/platform/audit"
)

type ResourceSettings struct {
	Slug          string   `json:"slug"`
	Name          string   `json:"name"`
	Description   string   `json:"description"`
	ContentFormat string   `json:"contentFormat"`
	TextBody      string   `json:"textBody"`
	RequiredTools []string `json:"requiredTools"`
}

type ResourceCommand struct {
	Scope                                  `json:"-"`
	ResourceID                             string `json:"-"`
	Actor                                  string `json:"-"`
	Kind, ChangeReasonCode, IdempotencyKey string
	BaseRevision, ExpectedDraftVersion     int64
	Settings                               ResourceSettings
}

type ResourceActor struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

type Lifecycle struct {
	Actor  ResourceActor `json:"actor"`
	At     time.Time     `json:"at"`
	Reason string        `json:"changeReasonCode"`
}

type AdminResource struct {
	ID          string     `json:"resourceId"`
	ProjectID   string     `json:"projectId"`
	Kind        string     `json:"kind"`
	Slug        string     `json:"slug"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Status      string     `json:"status"`
	Latest      int64      `json:"latestRevision"`
	Created     time.Time  `json:"createdAt"`
	Archive     *Lifecycle `json:"archive,omitempty"`
}

type ResourceContent struct {
	ID      string        `json:"resourceId"`
	Version int64         `json:"draftVersion"`
	Digest  string        `json:"textSha256"`
	Size    int           `json:"textSizeBytes"`
	Author  ResourceActor `json:"author"`
	Reason  string        `json:"changeReasonCode"`
}

type ResourceDraft struct {
	ResourceContent
	Base     int64            `json:"baseRevision"`
	Settings ResourceSettings `json:"settings"`
	Updated  time.Time        `json:"updatedAt"`
}

type CreatedResource struct {
	Resource AdminResource `json:"resource"`
	Draft    ResourceDraft `json:"draft"`
}

type ResourceVersion struct {
	ResourceContent
	Revision    int64             `json:"revision"`
	Previous    int64             `json:"previousRevision"`
	Slug        string            `json:"slug"`
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Format      string            `json:"contentFormat"`
	Status      string            `json:"status"`
	Publisher   ResourceActor     `json:"publishedBy"`
	Published   time.Time         `json:"publishedAt"`
	Settings    *ResourceSettings `json:"settings,omitempty"`
	Revocation  *Lifecycle        `json:"revocation,omitempty"`
}

func (c ResourceCommand) draft() (ResourceDraft, error) {
	text := c.Settings.TextBody
	if len(text) == 0 || len(text) > 32768 {
		return ResourceDraft{}, ErrInvalid
	}
	content := ResourceContent{ID: c.ResourceID, Version: c.ExpectedDraftVersion + 1, Digest: fmt.Sprintf("%x", sha256.Sum256([]byte(text))), Size: len(text), Author: ResourceActor{"human", c.Actor}, Reason: c.ChangeReasonCode}
	return ResourceDraft{ResourceContent: content, Base: c.BaseRevision, Settings: c.Settings, Updated: time.Now().UTC()}, nil
}

const resourceFields = `r.resource_id,r.project_id,r.kind,r.slug,r.name,r.description,
 CASE WHEN r.archive IS NULL THEN 'active' ELSE 'archived' END,
 coalesce((SELECT max(version) FROM catalog_resource_versions v WHERE v.workspace_id=r.workspace_id AND v.project_id=r.project_id AND v.resource_id=r.resource_id),0),
 r.created_at,r.archive`

// publicationView adds a later revocation to the stored version.
const publicationView = `CASE WHEN revocation IS NULL THEN publication ELSE publication || jsonb_build_object('status','revoked','revocation',revocation) END`
const resourceWhere = ` WHERE workspace_id=$1 AND project_id=$2 AND resource_id=$3`

func scanAdminResource(row pgx.CollectableRow) (AdminResource, error) {
	r, err := pgx.RowToStructByPos[AdminResource](row)
	r.Created = r.Created.UTC()
	return r, err
}

type ResourceFilter struct {
	Kind, Status, Query, Cursor string
	Limit                       int
	Before                      int64
}

func (s Store) AdminResources(ctx context.Context, q Scope, f ResourceFilter) ([]AdminResource, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+resourceFields+` FROM catalog_resources r WHERE workspace_id=$1 AND project_id=$2 AND ($3='' OR kind=$3) AND ($4='' OR (archive IS NULL)=($4='active'))
 AND ($5='' OR strpos(lower(name),lower($5))>0 OR strpos(lower(slug),lower($5))>0)
 AND ($6='' OR EXISTS(SELECT FROM catalog_resources anchor
 WHERE anchor.workspace_id=$1 AND anchor.project_id=$2 AND anchor.resource_id=$6
 AND (r.created_at<anchor.created_at OR (r.created_at=anchor.created_at AND r.resource_id>$6))))
 ORDER BY created_at DESC,resource_id LIMIT $7`, q.WorkspaceID, q.ProjectID, f.Kind, f.Status, f.Query, f.Cursor, f.Limit+1)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanAdminResource)
}

func (s Store) AdminResource(ctx context.Context, c ResourceCommand) (AdminResource, error) {
	rows, err := s.Pool.Query(ctx, "SELECT "+resourceFields+" FROM catalog_resources r"+resourceWhere, c.WorkspaceID, c.ProjectID, c.ResourceID)
	if err != nil {
		return AdminResource{}, err
	}
	return pgx.CollectExactlyOneRow(rows, scanAdminResource)
}

func (s Store) CreateAdminResource(ctx context.Context, c ResourceCommand) (CreatedResource, error) {
	c.ResourceID = "res_" + uuid.NewString()
	d, err := c.draft()
	if err != nil {
		return CreatedResource{}, err
	}
	payload, err := json.Marshal(c)
	if err != nil {
		return CreatedResource{}, err
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(payload))
	r := AdminResource{ID: c.ResourceID, ProjectID: c.ProjectID, Kind: c.Kind, Slug: c.Settings.Slug, Name: c.Settings.Name, Description: c.Settings.Description, Status: "active", Created: d.Updated}
	result := CreatedResource{r, d}
	err = s.write(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `INSERT INTO catalog_resources AS r
 (workspace_id,project_id,resource_id,kind,slug,name,description,created_at,draft,create_key,create_digest,create_result)
 SELECT $1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12 FROM catalog_projects WHERE workspace_id=$1 AND project_id=$2 AND archived_at IS NULL
 ON CONFLICT(workspace_id,project_id,create_key) DO UPDATE SET create_key=excluded.create_key
 WHERE r.create_digest=excluded.create_digest AND r.create_result->'draft'->'author'->>'id'=$13
 RETURNING create_result`, pgx.QueryExecModeDescribeExec, c.WorkspaceID, c.ProjectID, r.ID, r.Kind, r.Slug, r.Name, r.Description, r.Created, d, c.requestKey(), digest, result, c.Actor).Scan(&result)
		// A repeated request returns the resource created the first time.
		if err != nil || result.Resource.ID != r.ID {
			return err
		}
		return c.record(ctx, tx, map[string]any{"kind": r.Kind, "slug": r.Slug, "name": r.Name})
	})
	return result, resourceConflict(err)
}

func (c ResourceCommand) record(ctx context.Context, tx pgx.Tx, details map[string]any) error {
	if c.ChangeReasonCode != "" {
		details["changeReasonCode"] = c.ChangeReasonCode
	}
	return audit.Record(ctx, tx, audit.Change{WorkspaceID: c.WorkspaceID, ProjectID: c.ProjectID, Subject: c.ResourceID, Details: details})
}

func resourceConflict(err error) error {
	if err == pgx.ErrNoRows {
		return ErrConflict
	}
	return err
}

func (s Store) ResourceDraft(ctx context.Context, c ResourceCommand) (ResourceDraft, error) {
	var d ResourceDraft
	err := s.Pool.QueryRow(ctx, "SELECT draft FROM catalog_resources"+resourceWhere+" AND draft IS NOT NULL", c.WorkspaceID, c.ProjectID, c.ResourceID).Scan(&d)
	return d, err
}

func (s Store) PutResourceDraft(ctx context.Context, c ResourceCommand) (ResourceDraft, error) {
	d, err := c.draft()
	if err != nil {
		return d, err
	}
	err = s.write(ctx, func(tx pgx.Tx) error {
		var active bool
		if err := tx.QueryRow(ctx, "SELECT archive IS NULL FROM catalog_resources"+resourceWhere+" FOR UPDATE", c.WorkspaceID, c.ProjectID, c.ResourceID).Scan(&active); err != nil {
			return err
		}
		if !active {
			return ErrConflict
		}
		err := tx.QueryRow(ctx, `UPDATE catalog_resources r SET draft_version=draft_version+1,
 draft=jsonb_set($4::jsonb,'{draftVersion}',to_jsonb(draft_version+1)),
 slug=CASE WHEN $6::bigint=0 THEN $4::jsonb->'settings'->>'slug' ELSE slug END,
 name=CASE WHEN $6=0 THEN $4::jsonb->'settings'->>'name' ELSE name END,
 description=CASE WHEN $6=0 THEN $4::jsonb->'settings'->>'description' ELSE description END
 `+resourceWhere+` AND archive IS NULL
 AND coalesce((draft->>'draftVersion')::bigint,0)=$5
 AND coalesce((SELECT max(version) FROM catalog_resource_versions`+resourceWhere+`),0)=$6 RETURNING draft`,
			pgx.QueryExecModeDescribeExec, c.WorkspaceID, c.ProjectID, c.ResourceID, d, c.ExpectedDraftVersion, c.BaseRevision).Scan(&d)
		if err != nil {
			return err
		}
		return c.record(ctx, tx, map[string]any{"draftVersion": d.Version, "baseRevision": d.Base, "sha256": d.Digest})
	})
	return d, resourceConflict(err)
}

func (s Store) PublishResource(ctx context.Context, c ResourceCommand) (ResourceVersion, error) {
	var v ResourceVersion
	err := s.write(ctx, func(tx pgx.Tx) error {
		var d *ResourceDraft
		var active bool
		err := tx.QueryRow(ctx, "SELECT draft,archive IS NULL FROM catalog_resources"+resourceWhere+" FOR UPDATE", c.WorkspaceID, c.ProjectID, c.ResourceID).Scan(&d, &active)
		if err != nil {
			return err
		}
		err = tx.QueryRow(ctx, "SELECT "+publicationView+" FROM catalog_resource_versions"+resourceWhere+" AND publish_key=$4", c.WorkspaceID, c.ProjectID, c.ResourceID, c.requestKey()).Scan(&v)
		if err == nil && (v.Version != c.ExpectedDraftVersion || v.Publisher.ID != c.Actor) {
			return ErrConflict
		}
		if err != pgx.ErrNoRows {
			return err
		}
		if !active || d == nil || d.Version != c.ExpectedDraftVersion {
			return ErrConflict
		}
		a := d.Settings
		v = ResourceVersion{ResourceContent: d.ResourceContent, Revision: d.Base + 1, Previous: d.Base, Slug: a.Slug, Name: a.Name, Description: a.Description, Format: a.ContentFormat, Status: "published", Publisher: ResourceActor{"human", c.Actor}, Published: time.Now().UTC(), Settings: &a}
		_, err = tx.Exec(ctx, `INSERT INTO catalog_resource_versions(workspace_id,project_id,resource_id,version,sha256,publication,publish_key)
 VALUES($1,$2,$3,$4,$5,$6,$7)`, pgx.QueryExecModeDescribeExec, c.WorkspaceID, c.ProjectID, c.ResourceID, v.Revision, v.Digest, v, c.requestKey())
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "UPDATE catalog_resources SET slug=$4,name=$5,description=$6,draft=NULL"+resourceWhere, c.WorkspaceID, c.ProjectID, c.ResourceID, v.Slug, v.Name, v.Description)
		if err != nil {
			return err
		}
		return c.record(ctx, tx, map[string]any{"revision": v.Revision, "draftVersion": v.Version, "sha256": v.Digest})
	})
	return v, err
}

func (s Store) ResourceVersions(ctx context.Context, c ResourceCommand, f ResourceFilter) ([]ResourceVersion, error) {
	rows, err := s.Pool.Query(ctx, "SELECT ("+publicationView+") - 'settings' FROM catalog_resource_versions"+resourceWhere+" AND ($4::bigint=0 OR version<$4) ORDER BY version DESC LIMIT $5", c.WorkspaceID, c.ProjectID, c.ResourceID, f.Before, f.Limit+1)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[ResourceVersion])
}

// ResourceVersion includes the settings that ResourceVersions leaves out.
func (s Store) ResourceVersion(ctx context.Context, c ResourceCommand, revision int64) (ResourceVersion, error) {
	var v ResourceVersion
	err := s.Pool.QueryRow(ctx, "SELECT "+publicationView+" FROM catalog_resource_versions"+resourceWhere+" AND version=$4", c.WorkspaceID, c.ProjectID, c.ResourceID, revision).Scan(&v)
	return v, err
}

func (s Store) ArchiveResource(ctx context.Context, c ResourceCommand) (AdminResource, error) {
	record := Lifecycle{ResourceActor{"human", c.Actor}, time.Now().UTC(), c.ChangeReasonCode}
	var r AdminResource
	err := s.write(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `UPDATE catalog_resources r SET archive=coalesce(archive,$4),archive_key=$5`+resourceWhere+`
 AND (archive IS NULL OR (archive_key=$5 AND archive->'actor'->>'id'=$6 AND archive->>'changeReasonCode'=$7))
 RETURNING `+resourceFields, pgx.QueryExecModeDescribeExec, c.WorkspaceID, c.ProjectID, c.ResourceID, record, c.IdempotencyKey, c.Actor, c.ChangeReasonCode)
		if err != nil {
			return err
		}
		r, err = pgx.CollectOneRow(rows, scanAdminResource)
		// A repeated request keeps the time of the first one.
		if err != nil || r.Archive == nil || !r.Archive.At.Equal(record.At) {
			return err
		}
		return c.record(ctx, tx, map[string]any{"name": r.Name})
	})
	return r, resourceConflict(err)
}

// The operation and path are scoped by the destination table and unique index.
func (c ResourceCommand) requestKey() string { return c.Actor + "/" + c.IdempotencyKey }
