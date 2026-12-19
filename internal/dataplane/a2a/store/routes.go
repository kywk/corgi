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
	if q.TaskID != "" {
		err := s.Pool.QueryRow(ctx, "SELECT t.alias,t.revision FROM scheduler_tasks t WHERE "+owner+" AND t.task_id=$5", s.args(q.TaskID)...).Scan(&alias, &revision)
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
	err := s.Pool.QueryRow(ctx, `SELECT v.revision,v.agent_card FROM catalog_published_targets p
 JOIN catalog_publication_versions v USING(workspace_id,project_id,alias)
 WHERE p.workspace_id=$1 AND p.project_id=$2 AND p.alias=$3
 AND (( $4::bigint=0 AND p.enabled AND v.revision=p.version) OR v.revision=$4)
 AND EXISTS(SELECT FROM governance_publish_reviews r WHERE (r.workspace_id,r.project_id,r.alias,r.revision)=(v.workspace_id,v.project_id,v.alias,v.revision) AND r.status='approved')
`, s.WorkspaceID, s.ProjectID, alias, revision).Scan(&revision, &card)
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
	p := a2a.Route{Publication: protocol.Publication{Alias: alias, Version: version, Resolution: alias + "@" + version, ToolName: alias, Capability: alias, Push: s.Issue != nil, Streaming: true, Cancel: true, MultiTurn: true, InputRequired: true, Input: spec.Input, Output: spec.Output, Timeout: 30 * time.Minute}, Revision: revision, Requirements: spec.Requirements, Amount: spec.Amount, Currency: spec.Currency}
	if err := s.remote(ctx, &p, q.TaskID); err != nil {
		return a2a.Route{}, err
	}
	return p, nil
}
