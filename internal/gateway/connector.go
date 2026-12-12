package gateway

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	wire "github.com/whippet/corgi/internal/connector/session"
)

type ConnectorConfig struct {
	Token   string
	Targets wire.Targets
}

type connectorRoute struct {
	targets      wire.Targets
	auth, policy []byte
}

// Construct clients before Open, then Start before serving. Each client is
// scoped to one route and an explicit subset of that route's destinations.
type Connectors struct {
	routes map[string]connectorRoute
	active atomic.Pointer[Gateway]
}

func NewConnectors(cfg map[string]ConnectorConfig) (*Connectors, error) {
	c := &Connectors{routes: map[string]connectorRoute{}}
	used := map[string]bool{}
	for id, v := range cfg {
		if !validID(id) || strings.Contains(id, ":") || len(v.Token) < 32 || strings.ContainsAny(v.Token, " \r\n\t") || used[v.Token] || !v.Targets.Valid() {
			return nil, wire.ErrDenied
		}
		used[v.Token] = true
		targets := wire.Targets{}
		for name, t := range v.Targets {
			t.Tools = slices.Clone(t.Tools)
			targets[name] = t
		}
		data, _ := json.Marshal(v)
		c.routes[id] = connectorRoute{targets, tokenHash("Bearer " + v.Token), tokenHash(string(data))}
	}
	return c, nil
}

func (c *Connectors) Client(route string, names ...string) (*http.Client, error) {
	targets := wire.Targets{}
	for _, name := range names {
		t, ok := c.routes[route].targets[name]
		if !ok {
			return nil, wire.ErrDenied
		}
		targets[name] = t
	}
	if len(targets) == 0 {
		return nil, wire.ErrDenied
	}
	return &http.Client{Transport: &connectorTransport{c, route, targets}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, nil
}

// Start returns the outer HTTP handler so connector frames have their own
// authenticated size limit. Never resurrect a revoked route on restart.
func (c *Connectors) Start(ctx context.Context, g *Gateway) (http.Handler, error) {
	for id, r := range c.routes {
		_, err := g.db.ExecContext(ctx, `INSERT INTO gateway_connector_routes(route_id,policy_hash) VALUES($1,$2) ON CONFLICT DO NOTHING`, id, r.policy)
		if err != nil {
			return nil, err
		}
		var same bool
		if err = g.db.QueryRowContext(ctx, `SELECT policy_hash=$2 FROM gateway_connector_routes WHERE route_id=$1`, id, r.policy).Scan(&same); err != nil {
			return nil, err
		}
		if !same {
			return nil, wire.ErrDenied
		}
	}
	if !c.active.CompareAndSwap(nil, g) {
		return nil, wire.ErrDenied
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+wire.Path+"{route}/{action}", c.handle)
	mux.Handle("/", g)
	return mux, nil
}

func (c *Connectors) Stop() { c.active.Store(nil) }

func (c *Connectors) Revoke(ctx context.Context, id string) error {
	g := c.active.Load()
	if g == nil {
		return wire.ErrDenied
	}
	return g.db.QueryRowContext(ctx, `UPDATE gateway_connector_routes SET enabled=false,generation=NULL,lease_until=NULL WHERE route_id=$1 AND policy_hash=$2 RETURNING route_id`, id, c.routes[id].policy).Scan(&id)
}

func (c *Connectors) Ready(ctx context.Context, id string) bool {
	g := c.active.Load()
	var ok bool
	return g != nil && g.db.QueryRowContext(ctx, `SELECT enabled AND lease_until>clock_timestamp() FROM gateway_connector_routes WHERE route_id=$1 AND policy_hash=$2`, id, c.routes[id].policy).Scan(&ok) == nil && ok
}

type connectorTransport struct {
	owner   *Connectors
	route   string
	targets wire.Targets
}

func (t *connectorTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	call, err := t.targets.Prepare(req)
	if err != nil {
		return nil, err
	}
	g := t.owner.active.Load()
	if g == nil {
		return nil, wire.ErrDenied
	}
	ctx, cancel := context.WithTimeout(req.Context(), 300*time.Second)
	defer cancel()
	call.Deadline, _ = ctx.Deadline()
	call.ID, err = randomID("cc-")
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(call)
	if err != nil || len(data) > wire.FrameLimit {
		return nil, wire.ErrDenied
	}
	enc, err := g.sealCredential("connector-call", call.ID, string(data))
	if err != nil {
		return nil, err
	}
	var gen string
	policy := t.owner.routes[t.route].policy
	err = g.db.QueryRowContext(ctx, `INSERT INTO gateway_connector_calls(id,route_id,generation,state,next_check_at,payload)
 SELECT $3,route_id,generation,'queued',$4,$5 FROM gateway_connector_routes
 WHERE route_id=$1 AND policy_hash=$2 AND enabled AND lease_until>clock_timestamp() FOR SHARE
 RETURNING generation`, t.route, policy, call.ID, call.Deadline, enc).Scan(&gen)
	if err != nil {
		return nil, wire.ErrDenied
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), time.Second)
		defer stop()
		_, _ = g.db.ExecContext(cleanup, "DELETE FROM gateway_connector_calls WHERE id=$1", call.ID)
	}()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-tick.C:
		}
		if t.owner.active.Load() != g {
			return nil, wire.ErrDenied
		}
		var result []byte
		err = g.db.QueryRowContext(ctx, `SELECT CASE WHEN q.state='done' THEN q.payload END FROM gateway_connector_calls q
 JOIN gateway_connector_routes r USING(route_id,generation)
 WHERE q.id=$1 AND r.generation=$2 AND r.enabled AND r.policy_hash=$3 AND r.lease_until>clock_timestamp()
 AND q.next_check_at>clock_timestamp() FOR SHARE OF r`, call.ID, gen, policy).Scan(&result)
		if err != nil {
			return nil, wire.ErrDenied
		}
		if result == nil {
			continue
		}
		raw, err := g.openCredential("connector-result", call.ID, result)
		var reply wire.Result
		if err != nil || json.Unmarshal([]byte(raw), &reply) != nil || reply.ID != call.ID {
			return nil, wire.ErrDenied
		}
		return reply.Response(req)
	}
}

func (c *Connectors) handle(w http.ResponseWriter, r *http.Request) {
	id, action := r.PathValue("route"), r.PathValue("action")
	route := c.routes[id]
	g := c.active.Load()
	if g == nil || len(r.Header.Values("Authorization")) != 1 || subtle.ConstantTimeCompare(route.auth, tokenHash(r.Header.Get("Authorization"))) != 1 {
		w.WriteHeader(403)
		return
	}
	ctx := r.Context()
	gen := r.Header.Get("Corgi-Generation")
	w.Header().Set("Cache-Control", "no-store")
	var err error
	switch action {
	case "open":
		if r.Header.Get("Corgi-Targets") != route.targets.Fingerprint() {
			w.WriteHeader(403)
			return
		}
		// A reconnect must still own the previous generation. Only a fresh
		// operator-started instance may replace a live session.
		var next string
		next, err = randomID("cs-")
		if err == nil {
			err = g.db.QueryRowContext(ctx, `UPDATE gateway_connector_routes SET generation=$4,lease_until=clock_timestamp()+interval '20 seconds'
 WHERE route_id=$1 AND policy_hash=$2 AND enabled AND ($3='' OR generation=$3) RETURNING generation`, id, route.policy, gen, next).Scan(&gen)
		}
		if err == nil {
			_, _ = g.db.ExecContext(ctx, "DELETE FROM gateway_connector_calls WHERE next_check_at<=clock_timestamp()")
			w.Header().Set("Corgi-Generation", gen)
		}
	case "heartbeat":
		err = g.db.QueryRowContext(ctx, `UPDATE gateway_connector_routes SET lease_until=clock_timestamp()+interval '20 seconds'
 WHERE route_id=$1 AND policy_hash=$2 AND generation=$3 AND enabled AND lease_until>clock_timestamp() RETURNING generation`, id, route.policy, gen).Scan(&gen)
	case "close":
		err = g.db.QueryRowContext(ctx, `UPDATE gateway_connector_routes SET lease_until=NULL WHERE route_id=$1 AND policy_hash=$2 AND generation=$3 RETURNING generation`, id, route.policy, gen).Scan(&gen)
	case "poll":
		var payload []byte
		var requestID string
		// The lease update serializes replacement, revocation and claim even
		// when the poll and the caller reach different Gateway replicas.
		err = g.db.QueryRowContext(ctx, `WITH live AS (
 UPDATE gateway_connector_routes SET lease_until=clock_timestamp()+interval '20 seconds'
 WHERE route_id=$1 AND policy_hash=$2 AND generation=$3 AND enabled AND lease_until>clock_timestamp()
 RETURNING route_id,generation), candidate AS (
 SELECT q.id,q.payload FROM gateway_connector_calls q JOIN live USING(route_id,generation)
 WHERE q.state='queued' AND q.next_check_at>clock_timestamp()
 ORDER BY q.next_check_at LIMIT 1 FOR UPDATE OF q SKIP LOCKED), claimed AS (
 UPDATE gateway_connector_calls q SET state='claimed',payload=''::bytea FROM candidate
 WHERE q.id=candidate.id RETURNING candidate.id,candidate.payload)
 SELECT COALESCE(claimed.id,''),claimed.payload FROM live LEFT JOIN claimed ON true`, id, route.policy, gen).Scan(&requestID, &payload)
		if err == nil && requestID != "" {
			var raw string
			raw, err = g.openCredential("connector-call", requestID, payload)
			if err == nil {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, raw)
				return
			}
		}
	case "result":
		body, e := io.ReadAll(http.MaxBytesReader(w, r.Body, wire.FrameLimit))
		var result wire.Result
		if e != nil || json.Unmarshal(body, &result) != nil || len(result.Body) > wire.Limit {
			w.WriteHeader(400)
			return
		}
		var enc []byte
		enc, err = g.sealCredential("connector-result", result.ID, string(body))
		if err == nil {
			err = g.db.QueryRowContext(ctx, `WITH live AS (
 SELECT route_id,generation FROM gateway_connector_routes WHERE route_id=$1 AND policy_hash=$2 AND generation=$3
 AND enabled AND lease_until>clock_timestamp() FOR SHARE)
 UPDATE gateway_connector_calls q SET state='done',payload=$5 FROM live
 WHERE (q.route_id,q.generation)=(live.route_id,live.generation) AND q.id=$4
 AND q.state='claimed' AND q.next_check_at>clock_timestamp() RETURNING q.id`, id, route.policy, gen, result.ID, enc).Scan(&result.ID)
		}
	default:
		w.WriteHeader(404)
		return
	}
	switch {
	case errors.Is(err, sql.ErrNoRows):
		w.WriteHeader(409)
	case err != nil:
		w.WriteHeader(503)
	default:
		w.WriteHeader(204)
	}
}

// ClientFor restricts the route to the registered endpoints of one upstream.
func (c *Connectors) ClientFor(route, card string, endpoints []string) (*http.Client, error) {
	if c == nil {
		return nil, wire.ErrDenied
	}
	var ids []string
	for _, addr := range append([]string{card}, endpoints...) {
		found := false
		for id, t := range c.routes[route].targets {
			if t.URL == addr && ((addr == card && t.Kind == "card") || (addr != card && (t.Kind == "rest" || t.Kind == "rpc"))) {
				ids = append(ids, id)
				found = true
				break
			}
		}
		if !found {
			return nil, wire.ErrDenied
		}
	}
	return c.Client(route, ids...)
}

func (c *Connectors) pushRoute(url string) (string, string) {
	if c != nil {
		for route, r := range c.routes {
			for id, t := range r.targets {
				if t.Kind == "push" && t.URL == url {
					return route, id
				}
			}
		}
	}
	return "", ""
}
