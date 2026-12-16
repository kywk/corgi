package gateway

import (
	"context"
	"log"
	"time"
)

// Longer than the maximum configured discovery timeout (300 seconds).
const remoteSyncInterval = 10 * time.Minute

func (g *Gateway) startRemoteSync(ctx context.Context) {
	if len(g.remoteConfig) == 0 {
		return
	}
	g.startRemoteHealth(ctx)
	g.background.Add(1)
	go func() {
		defer g.background.Done()
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for ctx.Err() == nil {
			if err := g.sweepRemoteSync(ctx); err != nil && ctx.Err() == nil {
				log.Print("gateway: remote card sweep failed")
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

const remoteSyncDue = `(r.last_success_at IS NULL OR r.last_success_at <= $1)
 AND NOT EXISTS(SELECT 1 FROM gateway_audit e WHERE e.audit_retained AND e.at > $1
 AND e.agent_id=r.agent_id AND e.action='company_agent.probe' AND e.outcome='ok')`

func (g *Gateway) dueRemoteAgents(ctx context.Context) ([]string, error) {
	tx, now, err := g.beginTransaction(ctx, false)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT r.agent_id,r.card_url FROM gateway_remote_agents r
 JOIN gateway_company_agents a ON a.id=r.agent_id
 WHERE a.enabled AND a.deleted_at IS NULL AND `+remoteSyncDue+`
 ORDER BY r.last_success_at NULLS FIRST,r.agent_id`, now.Add(-remoteSyncInterval))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id, url string
		if err := rows.Scan(&id, &url); err != nil {
			return nil, err
		}
		if _, ok := g.remoteConfig[url]; ok {
			ids = append(ids, id)
		}
	}
	return ids, rows.Err()
}

func (g *Gateway) sweepRemoteSync(ctx context.Context) error {
	ids, err := g.dueRemoteAgents(ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := g.refreshRemoteCard(ctx, id); err != nil && ctx.Err() == nil && err != errVersion && err != errNotFound {
			log.Print("gateway: remote card refresh failed")
		}
	}
	return nil
}

// Commit the probe audit before contacting the upstream. Under the shared
// Gateway lock this also claims the interval, including failures and restarts.
func (g *Gateway) refreshRemoteCard(ctx context.Context, agentID string) error {
	tx, now, err := g.transaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	op := operation{gateway: g, ctx: ctx, tx: tx, now: now}
	op.actor.Actor = Actor{Kind: "system", ID: "gateway"}
	var due bool
	err = op.row(`SELECT EXISTS(SELECT 1 FROM gateway_remote_agents r
 WHERE r.agent_id=$2 AND `+remoteSyncDue+`)`, now.Add(-remoteSyncInterval), agentID).Scan(&due)
	if err != nil || !due {
		return err
	}
	a, err := op.companyAgent(agentID)
	if err != nil || !a.Enabled {
		return err
	}
	p, err := op.loadRemoteProbe(a)
	if err != nil {
		return err
	}
	id, err := randomID("sync")
	if err != nil {
		return err
	}
	op.event = AuditEvent{At: now, Action: "company_agent.probe", Outcome: "ok", Actor: &op.actor.Actor, AgentID: agentID, RequestID: id}
	if err := op.audit(op.event); err != nil {
		return err
	}
	if err := op.commit(); err != nil {
		return err
	}

	d, probeErr := p.discover(ctx)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	tx, now, err = g.transaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	op.tx, op.now = tx, now
	op.event.At, op.event.Action = now, "company_agent.sync"
	a, err = op.companyAgent(agentID)
	if err != nil || !a.Enabled {
		return err
	}
	if _, err = op.storeRemoteProbe(a, p, id, d, probeErr); err != nil {
		return err
	}
	if err := op.audit(op.event); err != nil {
		return err
	}
	return op.commit()
}
