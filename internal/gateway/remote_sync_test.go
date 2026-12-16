package gateway

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPostgresRemotePeriodicAT06(t *testing.T) {
	f := newPostgresFixture(t).withReleaseAdmin(releaseTestAdmin(map[string][]RoleAssignment{
		"editor": {{Role: workbenchSuperadmin}}, "reviewer": {{Role: workbenchSuperadmin}},
	}))
	const card = `{"name":"Work","version":"1","capabilities":{},"skills":[],"outputSchema":{"required":["summary"]},"supportedInterfaces":[{"protocolBinding":"HTTP+JSON","protocolVersion":"1.0","url":"https://upstream.invalid/a2a"}]}`
	var calls atomic.Int32
	started := make(chan struct{})
	health := make(chan struct{}, 1)
	client := &http.Client{Transport: providerRoundTrip(func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodHead && req.URL.String() == remoteTestEndpoint {
			health <- struct{}{}
			return healthResponse(req, "ready", "30"), nil
		}
		body := card
		switch calls.Add(1) {
		case 2, 3:
			body = strings.Replace(card, "summary", "details", 1)
		case 5:
			close(started)
			<-req.Context().Done()
			return nil, req.Context().Err()
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	f.app.remoteConfig = RemoteConfig{remoteTestCardURL: {Client: client, ConnectionMode: "direct", AllowedEndpoints: []string{remoteTestEndpoint}, CostPolicyID: "basic", Pricing: AgentPricing{Kind: "free"}}}
	const path = companyAgentCatalogPath + "/upstream"
	f.releaseWant(201, "POST", companyAgentCatalogPath, "editor", map[string]any{"kind": "remote", "id": "upstream", "name": "Upstream", "enabled": true, "capability": "work",
		"remote": remoteSettings{CardURL: remoteTestCardURL, ConnectionMode: "direct", Timeout: 10, CostPolicyID: "basic"}})
	f.releaseWant(202, "POST", path+"/sync", "editor", nil)
	var digest string
	var now time.Time
	if err := f.app.db.QueryRow(`SELECT digest,last_success_at FROM gateway_remote_agents JOIN gateway_remote_revisions USING(agent_id) WHERE agent_id='upstream'`).Scan(&digest, &now); err != nil {
		t.Fatal(err)
	}
	contract := aliasTestContract()
	contract.Timeout = 10
	f.releaseWant(200, "POST", path+"/approve", "reviewer", map[string]any{"contract": contract, "expected_revision": 1, "digest": digest, "reason": "checked"})

	worker := &Gateway{db: f.app.db, remoteConfig: f.app.remoteConfig, clock: func() time.Time { return now }}
	peer := &Gateway{db: f.releaseDB(), remoteConfig: worker.remoteConfig, clock: worker.clock}
	check := func(wantCalls int32, revision int, blocked bool) {
		t.Helper()
		var ok bool
		if err := worker.db.QueryRow(`SELECT approved_revision=1 AND discovered_revision=$1 AND incompatible=$2 AND health='healthy'
 FROM gateway_remote_agents WHERE agent_id='upstream'`, revision, blocked).Scan(&ok); err != nil || !ok || calls.Load() != wantCalls {
			t.Fatalf("calls=%d want %d, expected revision %d blocked=%t: %v", calls.Load(), wantCalls, revision, blocked, err)
		}
	}
	for i := 0; i < 4; i++ {
		if err := worker.sweepRemoteSync(t.Context()); err != nil {
			t.Fatal(err)
		}
		switch i {
		case 0:
			check(1, 1, false)
		case 1, 2:
			check(int32(i+1), 2, true)
		case 3:
			check(4, 3, false)
		}
		now = now.Add(remoteSyncInterval + time.Second)
	}
	// A second instance with a stale due list must skip an in-flight claim.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	worker.startRemoteSync(ctx)
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("worker did not start")
	}
	// Discovery is blocked, but the independent health schedule still runs.
	select {
	case <-health:
	case <-ctx.Done():
		t.Fatal("health probe blocked by discovery")
	}
	err := peer.refreshRemoteCard(ctx, "upstream")
	cancel()
	worker.background.Wait()
	if err != nil {
		t.Fatal(err)
	}
	check(5, 3, false)
}
