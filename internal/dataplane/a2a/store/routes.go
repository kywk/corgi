package store

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/dataplane/a2a"
	"github.com/whippet/corgi/internal/protocol"
)

// Lookup pins reads to the caller's original revision. New calls can only
// resolve the current approved publication, never an unpublished definition.
func (s Tasks) Lookup(ctx context.Context, q protocol.Target) (a2a.Route, error) {
	alias := q.Alias
	if alias == "" {
		alias = q.Tool
	}
	var revision int64
	var source string
	if q.TaskID != "" {
		err := s.Pool.QueryRow(ctx, "SELECT t.alias,t.revision,t.publication_project_id FROM scheduler_tasks t WHERE "+owner+" AND t.task_id=$5", s.args(q.TaskID)...).Scan(&alias, &revision, &source)
		if errors.Is(err, pgx.ErrNoRows) {
			return a2a.Route{}, protocol.ErrMissing
		}
		if err != nil {
			return a2a.Route{}, err
		}
	}
	if alias == "" {
		return a2a.Route{}, protocol.ErrMissing
	}
	var card []byte
	var groupID string
	err := s.Pool.QueryRow(ctx, `SELECT v.revision,v.agent_card,p.project_id,coalesce(p.group_id,'') FROM catalog_published_targets p
 JOIN catalog_publication_versions v USING(workspace_id,project_id,alias)
 JOIN catalog_projects src USING(workspace_id,project_id)
 JOIN catalog_projects dst ON dst.workspace_id=p.workspace_id AND dst.project_id=$2
 WHERE p.workspace_id=$1 AND p.alias=$3
 AND (($4::bigint=0 AND p.project_id IN (dst.project_id,dst.parent_project_id)
 AND src.enabled AND src.archived_at IS NULL AND p.enabled AND v.revision=p.version)
 OR (v.revision=$4 AND p.project_id=$5))
 AND EXISTS(SELECT FROM governance_publish_reviews r WHERE (r.workspace_id,r.project_id,r.alias,r.revision)=(v.workspace_id,v.project_id,v.alias,v.revision) AND r.status='approved')
ORDER BY (p.project_id=dst.project_id) DESC LIMIT 1
`, s.WorkspaceID, s.ProjectID, alias, revision, source).Scan(&revision, &card, &source, &groupID)
	if errors.Is(err, pgx.ErrNoRows) {
		return a2a.Route{}, protocol.ErrMissing
	}
	if err != nil {
		return a2a.Route{}, err
	}
	var spec struct {
		BusinessContractSchema json.RawMessage
		Input, Output          json.RawMessage
		Requirements           map[string]string
		Amount, Currency       string
	}
	if json.Unmarshal(card, &spec) != nil {
		return a2a.Route{}, protocol.ErrInvalid
	}
	if spec.Input == nil {
		spec.Input = spec.BusinessContractSchema
	}
	if spec.Input == nil {
		spec.Input = json.RawMessage(`{"type":"object"}`)
	}
	version := strconv.FormatInt(revision, 10)
	p := a2a.Route{PublicationProjectID: source, Publication: protocol.Publication{Alias: alias, Version: version, Resolution: alias + "@" + version, ToolName: alias, Capability: alias, Push: s.Issue != nil, Streaming: true, Cancel: true, MultiTurn: true, InputRequired: true, Input: spec.Input, Output: spec.Output, Timeout: 30 * time.Minute}, Revision: revision, Requirements: spec.Requirements, GroupID: groupID, Amount: spec.Amount, Currency: spec.Currency}
	if err := s.remote(ctx, &p, q.TaskID); err != nil {
		return a2a.Route{}, err
	}
	return p, nil
}
