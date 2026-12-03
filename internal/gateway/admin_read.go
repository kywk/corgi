package gateway

import (
	"context"
	"database/sql"
	"net/http"
	"time"
)

func (g *Gateway) readAdminSnapshot(r *http.Request, gate Role, read endpoint, workbench ...workbenchRouteAccess) (reply, error) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	host, err := g.hostIdentity(r, gate)
	if err != nil {
		return reply{}, err
	}
	// Authentication can update last_used_at. Release the scheduling lock
	// before reading the report, then share one snapshot across its queries.
	auth, now, err := g.transaction(ctx)
	if err != nil {
		return reply{}, err
	}
	defer auth.Rollback()
	op := operation{ctx: ctx, tx: auth, now: now, request: r, gateway: g, host: host, gate: gate}
	if len(workbench) != 0 {
		op.workbenchAccess = workbench[0]
	}
	op.actor, err = op.authenticate(gate)
	if err != nil {
		return reply{}, err
	}
	if err := auth.Commit(); err != nil {
		return reply{}, err
	}
	tx, err := g.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return reply{}, err
	}
	defer tx.Rollback()
	op.tx = tx
	if err := op.row("SELECT statement_timestamp()").Scan(&op.now); err != nil {
		return reply{}, err
	}
	asUTC(&op.now)
	out, err := read(&op)
	if err != nil {
		return reply{}, err
	}
	return out, tx.Commit()
}
