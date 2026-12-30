package main

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// queryLog records the statements that one request sends to PostgreSQL.
type queryLog struct {
	mu  sync.Mutex
	sql []string
}

func (q *queryLog) attach(c *pgxpool.Config) { c.ConnConfig.Tracer = q }

func (q *queryLog) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.sql = append(q.sql, strings.Join(strings.Fields(d.SQL), " "))
	return ctx
}
func (q *queryLog) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func (q *queryLog) during(fn func()) []string {
	q.mu.Lock()
	start := len(q.sql)
	q.mu.Unlock()
	fn()
	q.mu.Lock()
	defer q.mu.Unlock()
	return append([]string(nil), q.sql[start:]...)
}

// Round trips to PostgreSQL and new upstream connections dominate the latency
// that the Gateway adds. Raise a limit only when a request needs a new check.
func TestHotPathCost(t *testing.T) {
	f := newConsumerFixture(t)
	up := newScriptedUpstream(t)
	f.direct("fast", up)
	f.outbound("busy", "worker")
	id := f.send("fast", "warm", "")["id"].(string)

	before := up.connections()
	for i := range 10 {
		f.send("fast", fmt.Sprintf("m%d", i), "")
	}
	if n := up.connections() - before; n != 0 {
		t.Errorf("10 sends opened %d connections instead of reusing one", n)
	}
	for _, c := range []struct {
		name  string
		limit int
		call  func()
	}{
		{"card", 4, func() { f.do(consumerRequest{method: "GET", path: "agents/fast/.well-known/agent-card.json"}) }},
		{"get", 8, func() { f.get("fast", id, "") }},
		{"send direct", 20, func() { f.send("fast", "direct", "") }},
		{"send outbound", 25, func() { f.send("busy", "outbound", "") }},
	} {
		if got := f.sql.during(c.call); len(got) > c.limit {
			t.Errorf("%s: %d statements, want at most %d:\n%s", c.name, len(got), c.limit, strings.Join(got, "\n"))
		}
	}
}
