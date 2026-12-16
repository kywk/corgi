package gateway

import (
	"context"
	"log"
	"sync"
	"time"
)

const remoteHealthInterval = 10 * time.Second

func (g *Gateway) startRemoteHealth(ctx context.Context) {
	g.background.Add(1)
	go func() {
		defer g.background.Done()
		// Poll more frequently than the claim interval so ticker jitter cannot
		// skip an entire observation window.
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for ctx.Err() == nil {
			if err := g.sweepRemoteHealth(ctx); err != nil && ctx.Err() == nil {
				log.Print("gateway: remote health sweep failed")
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

func (g *Gateway) dueRemoteHealth(ctx context.Context) ([]remoteHealthProbe, error) {
	tx, now, err := g.beginTransaction(ctx, false)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT `+remoteHealthFields+remoteHealthRoute+`
 LEFT JOIN gateway_remote_health h ON (h.agent_id,h.revision)=(v.agent_id,v.revision)
 WHERE h.claimed_at IS NULL OR h.claimed_at<=$1
 ORDER BY h.claimed_at NULLS FIRST,v.agent_id`, now.Add(-remoteHealthInterval))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var probes []remoteHealthProbe
	for rows.Next() {
		var h remoteHealthProbe
		if err := h.scan(rows); err != nil {
			return nil, err
		}
		if h.permitted(g.remoteConfig) {
			probes = append(probes, h)
		}
	}
	return probes, rows.Err()
}

func (g *Gateway) sweepRemoteHealth(ctx context.Context) error {
	probes, err := g.dueRemoteHealth(ctx)
	if err != nil {
		return err
	}
	var wg sync.WaitGroup
	defer wg.Wait()
	jobs := make(chan remoteHealthProbe)
	defer close(jobs)
	for range min(8, len(probes)) {
		wg.Go(func() {
			for h := range jobs {
				if err := g.refreshRemoteHealth(ctx, h); err != nil && ctx.Err() == nil {
					log.Print("gateway: remote health refresh failed")
				}
			}
		})
	}
	for _, h := range probes {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case jobs <- h:
		}
	}
	return nil
}

// Claim once across replicas without holding a transaction over network I/O.
// The claim time is a conservative lower bound on the challenged sample.
// A failed probe never extends the last valid observation.
func (g *Gateway) refreshRemoteHealth(ctx context.Context, h remoteHealthProbe) error {
	tx, now, err := g.beginTransaction(ctx, false)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `INSERT INTO gateway_remote_health(agent_id,revision,claimed_at)
 SELECT v.agent_id,v.revision,$3`+remoteHealthRoute+`
 WHERE v.agent_id=$1 AND v.revision=$2
 ON CONFLICT (agent_id,revision) DO UPDATE SET claimed_at=excluded.claimed_at
 WHERE gateway_remote_health.claimed_at<=$4`, h.id, h.revision, now, now.Add(-remoteHealthInterval))
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	state, ttl := h.sample(ctx)
	if state == "" {
		return nil
	}
	tx, finished, err := g.beginTransaction(ctx, false)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	until := now.Add(ttl)
	if finished.Before(now) || !finished.Before(until) {
		return nil
	}
	_, err = tx.ExecContext(ctx, `UPDATE gateway_remote_health SET sampled_at=claimed_at,valid_until=$4,state=$5,
 last_online_at=CASE WHEN $5='offline' THEN last_online_at ELSE claimed_at END
 WHERE agent_id=$1 AND revision=$2 AND claimed_at=$3 AND EXISTS (
 SELECT 1`+remoteHealthRoute+` WHERE v.agent_id=$1 AND v.revision=$2)`, h.id, h.revision, now, until, state)
	if err != nil {
		return err
	}
	return tx.Commit()
}
