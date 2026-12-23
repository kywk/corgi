// Package store binds publication, task, remote and callback records to an authenticated caller.
package store

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"github.com/whippet/corgi/internal/platform/redis"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	r "github.com/redis/go-redis/v9"
	"github.com/whippet/corgi/internal/artifact"
	"github.com/whippet/corgi/internal/billing"
	"github.com/whippet/corgi/internal/catalog"
	"github.com/whippet/corgi/internal/dataplane/a2a"
	"github.com/whippet/corgi/internal/mount"
	"github.com/whippet/corgi/internal/platform/crypto"
	"github.com/whippet/corgi/internal/protocol"
	"github.com/whippet/corgi/internal/scheduler"
)

type Tasks struct {
	RemoteEndpoints []string // deprecated: ignored; retained until W3.2 cleans up cmd/corgi-gateway
	Issue           func(context.Context, catalog.Scope, string) (string, string, error)
	Objects         artifact.Objects
	Pool            *pgxpool.Pool
	Redis           r.UniversalClient
	Keys            redis.Keys
	a2a.Caller
	ReceiptKey    ed25519.PublicKey
	ReceiptSigner ed25519.PrivateKey
	KeyID         string
}

const owner = `t.workspace_id=$1 AND t.project_id=$2 AND t.client_id=$3 AND t.tenant=$4`

func (s Tasks) args(extra ...any) []any {
	return append([]any{s.WorkspaceID, s.ProjectID, s.ClientID, s.Tenant}, extra...)
}

func (s Tasks) Admit(ctx context.Context, r billing.Reservation, gate string) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM scheduler_task_requirements q USING scheduler_tasks t
 WHERE `+owner+` AND t.task_id=$5 AND t.status='submitted'
 AND (q.workspace_id,q.project_id,q.task_id)=(t.workspace_id,t.project_id,t.task_id)
 AND q.capability=$6 AND q.value=$7 AND EXISTS (
 SELECT 1 FROM billing_budget_reservations b
 WHERE (b.workspace_id,b.project_id,b.task_id)=(t.workspace_id,t.project_id,t.task_id)
 AND b.reservation_id=$8 AND b.settled_at IS NULL AND b.expires_at>clock_timestamp())`,
		s.args(r.TaskID, a2a.BudgetGate, gate, r.ID)...)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return protocol.ErrState
	}
	return nil
}

const fields = `t.task_id,t.context_id,t.alias,t.version,t.created_at,t.updated_at,
 CASE t.status WHEN 'submitted' THEN 'queued' WHEN 'working' THEN 'running'
 WHEN 'input-required' THEN 'waiting_input' WHEN 'auth-required' THEN 'waiting_auth'
 WHEN 'completed' THEN 'succeeded' WHEN 'canceled' THEN 'cancelled' ELSE t.status END AS state`

func scan(row pgx.Row) (protocol.Task, error) {
	var t protocol.Task
	err := row.Scan(&t.ID, &t.ContextID, &t.Alias, &t.Version, &t.CreatedAt, &t.UpdatedAt, &t.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		err = protocol.ErrMissing
	}
	return t, err
}
func (s Tasks) Get(ctx context.Context, alias, id string, results bool) (protocol.Task, error) {
	args := s.args(alias, id)
	t, err := scan(s.Pool.QueryRow(ctx, `SELECT `+fields+` FROM scheduler_tasks t WHERE `+owner+` AND t.alias=$5 AND t.task_id=$6`, args...))
	if err == nil && results && t.Status == "cancelled" {
		err = s.loadStop(ctx, &t)
	}
	if err != nil || !results || t.Status != "succeeded" {
		return t, err
	}
	rows, err := s.Pool.Query(ctx, `SELECT a.artifact_id,a.part_kind,a.parts,coalesce(a.object_key,''),coalesce(a.sha256,''),coalesce(a.media_type,'') FROM scheduler_tasks t JOIN scheduler_task_artifacts a USING(workspace_id,project_id,task_id)
 WHERE `+owner+` AND t.alias=$5 AND t.task_id=$6 ORDER BY a.created_at,a.artifact_id`, args...)
	if err != nil {
		return t, err
	}
	t.Artifacts, err = s.taskArtifacts(ctx, id, rows)
	return t, err
}

type artifactRow struct {
	id, kind, object, hash, media string
	body                          json.RawMessage
}

func scanArtifact(row pgx.CollectableRow) (artifactRow, error) {
	var a artifactRow
	err := row.Scan(&a.id, &a.kind, &a.body, &a.object, &a.hash, &a.media)
	return a, err
}

func (s Tasks) taskArtifacts(ctx context.Context, id string, rows pgx.Rows) ([]artifact.Result, error) {
	// CollectRows closes rows and releases the pool connection before object I/O.
	records, err := pgx.CollectRows(rows, scanArtifact)
	if err != nil || len(records) == 0 {
		return nil, err
	}
	// Share one deadline across sequential downloads, including retries.
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	results := make([]artifact.Result, len(records))
	for i, a := range records {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var part artifact.Output
		if a.object != "" {
			part, err = artifact.ReadObject(ctx, s.Objects, a.object, a.hash, a.media)
		} else {
			part, err = decodeInlinePart(a.kind, a.body, a.hash, a.media)
		}
		if err != nil {
			return nil, err
		}
		records[i].body = nil
		results[i] = artifact.Result{Ref: artifact.Ref{Task: id, Artifact: a.id}, Parts: []artifact.Output{part}}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return results, nil
}

func decodeInlinePart(kind string, body json.RawMessage, hash, media string) (artifact.Output, error) {
	if !json.Valid(body) {
		return artifact.Output{}, protocol.ErrState
	}
	switch kind {
	case "", "data":
		canon, err := scheduler.CanonicalOutput(body)
		if err != nil {
			return artifact.Output{}, protocol.ErrState
		}
		if media == "" {
			media = "application/json"
		}
		return artifact.Output{Info: artifact.Info{Kind: "data", MediaType: media, SHA256: hash}, Body: canon}, nil
	case "text":
		if media == "" {
			media = "text/plain"
		}
		var text string
		if json.Unmarshal(body, &text) == nil {
			return artifact.Output{Info: artifact.Info{Kind: "text", MediaType: media, SHA256: hash}, Body: []byte(text)}, nil
		}
		var wrapped struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(body, &wrapped) == nil {
			return artifact.Output{Info: artifact.Info{Kind: "text", MediaType: media, SHA256: hash}, Body: []byte(wrapped.Text)}, nil
		}
		return artifact.Output{}, protocol.ErrState
	case "file":
		if media == "" {
			media = "application/octet-stream"
		}
		var file struct {
			URL string `json:"url"`
			Raw []byte `json:"raw"`
		}
		if json.Unmarshal(body, &file) != nil || (file.URL == "" && len(file.Raw) == 0) {
			return artifact.Output{}, protocol.ErrState
		}
		return artifact.Output{Info: artifact.Info{Kind: "file", MediaType: media, SHA256: hash}, Body: file.Raw, URL: file.URL}, nil
	default:
		return artifact.Output{}, protocol.ErrState
	}
}
func (s Tasks) List(ctx context.Context, q protocol.Query) (protocol.Page, error) {
	var page protocol.Page
	offset := 0
	if q.Cursor != "" {
		n, err := strconv.Atoi(q.Cursor)
		if err != nil || n < 0 {
			return page, protocol.ErrInvalid
		}
		offset = n
	}
	if q.Limit < 1 || q.Limit > 100 {
		return page, protocol.ErrInvalid
	}
	rows, err := s.Pool.Query(ctx, `SELECT *,count(*) OVER() FROM (SELECT `+fields+` FROM scheduler_tasks t WHERE `+owner+` AND t.alias=$5
 AND ($6='' OR t.context_id=$6) AND t.updated_at>$7) scoped WHERE ($8='' OR state=$8)
 ORDER BY updated_at DESC,task_id LIMIT $9 OFFSET $10`, s.args(q.Alias, q.ContextID, q.Since, q.Status, q.Limit, offset)...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		var t protocol.Task
		if err := rows.Scan(&t.ID, &t.ContextID, &t.Alias, &t.Version, &t.CreatedAt, &t.UpdatedAt, &t.Status, &page.Total); err != nil {
			return page, err
		}
		page.Tasks = append(page.Tasks, t)
	}
	if err := rows.Err(); err != nil {
		return page, err
	}
	if offset > 0 && len(page.Tasks) == 0 {
		return page, protocol.ErrInvalid
	}
	if offset+len(page.Tasks) < page.Total {
		page.Next = strconv.Itoa(offset + len(page.Tasks))
	}
	return page, rows.Err()
}

func (s Tasks) Evidence(ctx context.Context, t protocol.Task) (*scheduler.Receipt, *a2a.Resources, error) {
	var attempt string
	err := s.Pool.QueryRow(ctx, `SELECT a.attempt_id FROM scheduler_tasks t JOIN scheduler_task_attempts a USING(workspace_id,project_id,task_id)
 WHERE `+owner+` AND t.task_id=$5 AND t.version=$6 ORDER BY a.created_at DESC LIMIT 1`, s.args(t.ID, t.Version)...).Scan(&attempt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	args := []any{s.WorkspaceID, s.ProjectID, t.ID, attempt}
	const scope = `workspace_id=$1 AND project_id=$2 AND task_id=$3 AND attempt_id=$4`
	snapshot, err := s.attemptResources(ctx, args)
	if err != nil {
		return nil, nil, err
	}
	if t.Status != "succeeded" {
		return nil, snapshot, nil
	}
	var receipt scheduler.Receipt
	err = s.Pool.QueryRow(ctx, `SELECT jws FROM scheduler_execution_receipts WHERE `+scope, args...).Scan(&receipt.JWS)
	if err != nil {
		return nil, nil, err
	}
	payload, err := crypto.VerifyJWS(s.ReceiptKey, s.KeyID, receipt.JWS)
	if err != nil || json.Unmarshal(payload, &receipt.ReceiptClaims) != nil || receipt.TaskID != t.ID || receipt.AttemptID != attempt {
		return nil, nil, crypto.ErrInvalidJWS
	}
	return &receipt, snapshot, nil
}

// attemptResources reads the record written when the attempt started, so later
// changes to the Agent do not alter it.
func (s Tasks) attemptResources(ctx context.Context, attempt []any) (*a2a.Resources, error) {
	rows, err := s.Pool.Query(ctx, `SELECT c.kind,u.resource_id,v.publication->>'slug',u.resource_version,u.sha256,u.confirmed_at IS NOT NULL
 FROM scheduler_task_resources u
 JOIN catalog_resources c ON (c.workspace_id,c.project_id,c.resource_id)=(u.workspace_id,u.resource_project_id,u.resource_id)
 JOIN catalog_resource_versions v ON (v.workspace_id,v.project_id,v.resource_id,v.version)=(u.workspace_id,u.resource_project_id,u.resource_id,u.resource_version)
 WHERE u.workspace_id=$1 AND u.project_id=$2 AND u.task_id=$3 AND u.attempt_id=$4 ORDER BY u.position`, attempt...)
	if err != nil {
		return nil, err
	}
	out := &a2a.Resources{Skills: []a2a.Revision{}, Harnesses: []a2a.Revision{}}
	var kind string
	var r a2a.Revision
	_, err = pgx.ForEachRow(rows, []any{&kind, &r.ResourceID, &r.Slug, &r.Revision, &r.SHA256, &r.Confirmed}, func() error {
		if kind == "skill" {
			out.Skills = append(out.Skills, r)
		} else {
			out.Harnesses = append(out.Harnesses, r)
		}
		return nil
	})
	return out, err
}

// Mounts returns what a direct Agent must receive with a new message.
func (s Tasks) Mounts(ctx context.Context, p a2a.Route, agentID string) ([]mount.Resource, error) {
	return catalog.PinnedMounts(ctx, s.Pool, catalog.Member{
		Scope: catalog.Scope{WorkspaceID: s.WorkspaceID, ProjectID: p.PublicationProjectID}, Alias: p.Alias, Revision: p.Revision, AgentID: agentID,
	})
}
