package gateway

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

func healthResponse(req *http.Request, state, ttl string) *http.Response {
	header := http.Header{}
	header.Set("Corgi-Health-Nonce", req.Header.Get("Corgi-Health-Nonce"))
	header.Set("Corgi-Health", state)
	header.Set("Corgi-Health-Ttl", ttl)
	return &http.Response{StatusCode: 200, Header: header, Body: http.NoBody}
}

func TestCR40RemoteHealthProtocol(t *testing.T) {
	for _, tc := range []string{"redirect", "replay", "duplicate", "generic", "bad ttl", "unconfirmed", "cancelled"} {
		t.Run(tc, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			calls := 0
			h := remoteHealthProbe{endpoint: remoteTestEndpoint, settings: remoteSettings{Timeout: 1}}
			h.client = &http.Client{Transport: providerRoundTrip(func(r *http.Request) (*http.Response, error) {
				calls++
				if deadline, ok := r.Context().Deadline(); !ok || time.Until(deadline) > time.Second {
					t.Error("timeout")
				}
				resp := healthResponse(r, "ready", "10")
				switch tc {
				case "redirect":
					resp.StatusCode = 302
					resp.Header.Set("Location", remoteTestCardURL)
				case "replay":
					resp.Header.Set("Corgi-Health-Nonce", "old")
				case "duplicate":
					resp.Header.Add("Corgi-Health", "busy")
				case "generic":
					resp.Header = nil
				case "bad ttl":
					resp.Header.Set("Corgi-Health-Ttl", "0")
				case "unconfirmed":
					resp.StatusCode = 503
				case "cancelled":
					cancel()
				}
				return resp, nil
			})}
			if state, ttl := h.sample(ctx); state != "" || ttl != 0 || calls != 1 {
				t.Fatal(state, ttl, calls)
			}
		})
	}
}

func TestCR40RemoteHealthPostgres(t *testing.T) {
	g, _, advance := remoteFixture(t)
	const card = "https://example.invalid/r1"
	var calls atomic.Int32
	target := g.remoteConfig[card]
	target.Client = &http.Client{Transport: providerRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.Method != "HEAD" || r.URL.String() != card+"/http" || r.Body != nil || r.Header.Get("Authorization") != "" || len(r.Header.Get("Corgi-Health-Nonce")) != 43 {
			t.Error("unexpected remote request")
		}
		switch calls.Add(1) {
		case 1:
			return healthResponse(r, "ready", "120"), nil
		case 2:
			return nil, context.DeadlineExceeded
		case 3:
			return healthResponse(r, "busy", "12"), nil
		case 4:
			return healthResponse(r, "offline", "10"), nil
		default:
			return healthResponse(r, "ready", "30"), nil
		}
	})}
	g.remoteConfig = RemoteConfig{card: target}
	ctx := t.Context()
	p := Project{WorkspaceID: "w", ID: projectA, projectStatusFields: projectStatusFields{Status: projectActive}, Policy: Policy{MaxConcurrency: 1}}
	check := func(project Project, id, online string, ready bool, last, until time.Time) {
		t.Helper()
		tx, now, err := g.beginTransaction(ctx, false)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		op := operation{ctx: ctx, tx: tx, now: now, gateway: g}
		op.actor.WorkspaceID, op.actor.ProjectID = p.WorkspaceID, p.ID
		e, err := op.remoteRuntimeEvidence(project, id)
		if err != nil || e.online != online || e.ready != ready || !e.last.Equal(last) || !e.until.Equal(until) {
			t.Fatalf("got %+v err=%v, want %s ready=%v last=%v until=%v", e, err, online, ready, last, until)
		}
	}
	sweep := func(want int32) {
		t.Helper()
		if err := g.sweepRemoteHealth(ctx); err != nil || calls.Load() != want {
			t.Fatalf("calls=%d want=%d err=%v", calls.Load(), want, err)
		}
	}
	zero := time.Time{}
	start := g.clock()
	releaseExec(t, g.db, "UPDATE gateway_remote_agents SET last_success_at=now()")
	check(p, "r1", "unknown", false, zero, zero)
	pending, err := g.dueRemoteHealth(ctx)
	if err != nil || len(pending) != 1 {
		t.Fatal(err, len(pending))
	}
	sweep(1)
	if err := g.refreshRemoteHealth(ctx, pending[0]); err != nil {
		t.Fatal(err)
	}
	sweep(1)
	end := start.Add(30 * time.Second)
	check(p, "r1", "online", true, start, end)
	full := p
	full.Policy.MaxConcurrency = 0
	check(full, "r1", "online", false, start, end)
	check(p, "r2", "unknown", false, zero, zero)
	check(Project{WorkspaceID: "other", ID: p.ID}, "r1", "unknown", false, zero, zero)
	check(Project{WorkspaceID: p.WorkspaceID, ID: "other"}, "r1", "unknown", false, zero, zero)
	denied := target
	denied.AllowedEndpoints = []string{card + "/other"}
	g.remoteConfig[card] = denied
	check(p, "r1", "unknown", false, zero, zero)
	delete(g.remoteConfig, card)
	check(p, "r1", "unknown", false, zero, zero)
	g.remoteConfig[card] = target
	advance(10 * time.Second)
	sweep(2)
	check(p, "r1", "online", true, start, end)
	advance(20 * time.Second)
	check(p, "r1", "unknown", false, start, zero)
	sweep(3)
	busy := g.clock()
	check(p, "r1", "online", false, busy, busy.Add(12*time.Second))
	advance(12 * time.Second)
	check(p, "r1", "unknown", false, busy, zero)
	sweep(4)
	check(p, "r1", "offline", false, busy, g.clock().Add(10*time.Second))
	advance(10 * time.Second)
	check(p, "r1", "unknown", false, busy, zero)
	sweep(5)
	check(p, "r1", "online", true, g.clock(), g.clock().Add(30*time.Second))
	releaseExec(t, g.db, "UPDATE gateway_agent_grants SET enabled=false WHERE agent_id='r1'")
	check(p, "r1", "unknown", false, zero, zero)

	// Even at the same endpoint, the new approval needs its own sample.
	releaseExec(t, g.db, `UPDATE gateway_agent_grants SET enabled=true WHERE agent_id='r1';
 INSERT INTO gateway_remote_revisions(agent_id,revision,card_url,connection_mode,timeout_seconds,cost_policy_id,endpoint,protocol_version,capabilities,digest)
 SELECT agent_id,2,card_url,connection_mode,timeout_seconds,cost_policy_id,endpoint,protocol_version,capabilities,'new'
 FROM gateway_remote_revisions WHERE agent_id='r1' AND revision=1;
 INSERT INTO gateway_remote_approvals(agent_id,revision,approved_by,review) VALUES ('r1',2,'reviewer','{}');
 UPDATE gateway_remote_agents SET approved_revision=2 WHERE agent_id='r1';
 UPDATE gateway_project_agents SET remote_revision=2 WHERE agent_id='r1'`)
	check(p, "r1", "unknown", false, zero, zero)
	sweep(6)
	check(p, "r1", "online", true, g.clock(), g.clock().Add(30*time.Second))
}

func TestCR40RemoteLateHealth(t *testing.T) {
	g, _, advance := remoteFixture(t)
	const card = "https://example.invalid/r2"
	target := g.remoteConfig[card]
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	target.Client = &http.Client{Transport: providerRoundTrip(func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			close(started)
			select {
			case <-release:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
			return healthResponse(r, "ready", "30"), nil
		}
		return healthResponse(r, "offline", "30"), nil
	})}
	g.remoteConfig = RemoteConfig{card: target}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	probes, err := g.dueRemoteHealth(ctx)
	if err != nil || len(probes) != 1 {
		t.Fatal(err, len(probes))
	}
	done := make(chan error, 1)
	go func() { done <- g.refreshRemoteHealth(ctx, probes[0]) }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("connector client not used")
	}
	advance(10 * time.Second)
	if err := g.refreshRemoteHealth(ctx, probes[0]); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	var state string
	if err := g.db.QueryRow("SELECT state FROM gateway_remote_health WHERE agent_id='r2'").Scan(&state); err != nil || state != "offline" {
		t.Fatal(err, state)
	}
}
