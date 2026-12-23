package main

import (
	"context"
	"time"

	"github.com/whippet/corgi/internal/cardmonitor"
	"github.com/whippet/corgi/internal/governance"
	"github.com/whippet/corgi/internal/platform/audit"
)

func (g gateway) watchCards(ctx context.Context, every time.Duration) error {
	ctx = audit.With(ctx, governance.Recorder(governance.Actor{Kind: governance.ActorSystem, ID: "card-monitor"}, "upstreamAgent.checkCard"))
	return cardmonitor.Monitor{Store: g.catalog, Keys: g.keyRing, Allowlist: g.allowlist, Interval: every}.Run(ctx)
}
