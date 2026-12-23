// Package audit carries the record of a change from the request that asked for
// it to the transaction that makes it. A store says what changed, the caller
// says who acted, and a change never commits without its record.
package audit

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// Change describes one committed write. ProjectID stays empty for changes that
// belong to the whole workspace.
type Change struct {
	WorkspaceID, ProjectID, Subject string
	// Action is set only when the store, not the request, decides what happened.
	Action string
	// Details are shown to auditors as stored. Never include credentials, or
	// URLs that may carry them.
	Details map[string]any
}

// Recorder writes a change in the transaction it is given.
type Recorder func(context.Context, pgx.Tx, Change) error

type key struct{}

// With makes every audited write under ctx use r.
func With(ctx context.Context, r Recorder) context.Context {
	return context.WithValue(ctx, key{}, r)
}

// Record must be the last step of a write. Without a recorder it does nothing,
// so seeding and data-plane callers of the same store leave no record.
func Record(ctx context.Context, tx pgx.Tx, c Change) error {
	r, _ := ctx.Value(key{}).(Recorder)
	if r == nil {
		return nil
	}
	return r(ctx, tx, c)
}
