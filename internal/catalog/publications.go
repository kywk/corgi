package catalog

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// Publication is the revision consumers reach through an alias. Reviews and
// disabling address this revision; later edits do not move a live target.
type Publication struct {
	Revision int64
	Live     bool
}

// Publications returns the publish state of a project's targets by alias. An
// empty alias selects every target.
func (s Store) Publications(ctx context.Context, q Scope, alias string) (map[string]Publication, error) {
	if q.WorkspaceID == "" || q.ProjectID == "" {
		return nil, ErrInvalid
	}
	rows, err := s.Pool.Query(ctx, `SELECT alias,version,enabled FROM catalog_published_targets
 WHERE workspace_id=$1 AND project_id=$2 AND ($3='' OR alias=$3)`, q.WorkspaceID, q.ProjectID, alias)
	if err != nil {
		return nil, err
	}
	out := map[string]Publication{}
	var key string
	var p Publication
	_, err = pgx.ForEachRow(rows, []any{&key, &p.Revision, &p.Live}, func() error {
		out[key] = p
		return nil
	})
	return out, err
}
