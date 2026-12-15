package gateway

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/artifact"
	"github.com/whippet/corgi/internal/testdb"
)

func TestRemoteDispatchProof(t *testing.T) {
	send := remoteJob{groupAllowed: true, RemoteRequest: RemoteRequest{Operation: "send"}}
	for _, tc := range []struct {
		report RemoteReport
		want   bool
	}{
		{RemoteReport{Delivery: "not_delivered"}, true},
		{RemoteReport{Delivery: "rejected_before_start"}, true},
		{RemoteReport{Delivery: "unknown"}, false},
		{RemoteReport{Delivery: "delivered", Status: "rejected"}, false},
		{RemoteReport{Delivery: "not_delivered", Started: true}, false},
		{RemoteReport{Delivery: "not_delivered", SideEffect: true}, false},
		{RemoteReport{Delivery: "rejected_before_start", Partial: true}, false},
		{RemoteReport{Delivery: "rejected_before_start", Status: "waiting_input"}, false},
	} {
		if send.canSwitch(send.normalize(tc.report)) != tc.want {
			t.Errorf("unexpected failover for %+v", tc.report)
		}
	}
	for _, modify := range []func(*remoteJob){
		func(j *remoteJob) { j.groupAllowed = false }, func(j *remoteJob) { j.cancel = true },
		func(j *remoteJob) { j.unsafe = true }, func(j *remoteJob) { j.Operation = "auth" },
		func(j *remoteJob) { j.Operation = "reconcile" },
	} {
		j := send
		modify(&j)
		if j.canSwitch(RemoteReport{Delivery: "not_delivered"}) {
			t.Errorf("unsafe switch for %+v", j)
		}
	}
	send.RemoteTaskID = "existing"
	if send.normalize(RemoteReport{Delivery: "delivered", Status: "succeeded", RemoteTaskID: "foreign"}).Delivery != "unknown" {
		t.Fatal("accepted unrelated result")
	}
}

type remoteTestExchange func(RemoteRequest) (RemoteReport, error)

func (f remoteTestExchange) Exchange(_ context.Context, r RemoteRequest) (RemoteReport, error) {
	return f(r)
}

func remoteFixture(t *testing.T) (*Gateway, func(string), func(time.Duration)) {
	t.Helper()
	db, err := sql.Open("postgres", testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	releaseExec(t, db, `
 INSERT INTO gateway_workspaces(id,name) VALUES ('w','Workspace');
 INSERT INTO gateway_projects(workspace_id,id,name,background,policy,policy_version,limits)
 VALUES ('w','`+projectA+`','Project','','{"max_concurrency":1,"capabilities":["work"]}',1,'{}');
 INSERT INTO gateway_policy_versions VALUES ('w','`+projectA+`',1,'{}','{}');
 INSERT INTO gateway_access_clients(workspace_id,id,enabled,name) VALUES ('w','ac_service',true,'service');
        INSERT INTO gateway_access_client_projects(workspace_id,access_client_id,project_id,enabled,actions,targets)
        VALUES ('w','ac_service','`+projectA+`',true,'{invoke,resume,read}','{*}');
        INSERT INTO gateway_consumers(access_client_id,id,workspace_id,project_id,enabled,actions,targets) VALUES ('ac_service','c','w','`+projectA+`',true,'{invoke,resume}','{work}');
 INSERT INTO gateway_oauth_clients VALUES ('issuer','client','w','`+projectA+`','c',true);
 INSERT INTO gateway_principals VALUES ('w','`+projectA+`','c','u','service','service','c');
 INSERT INTO gateway_contexts VALUES ('w','`+projectA+`','c','u','ctx');
 INSERT INTO gateway_company_agents(id,name,enabled,capability,pricing_kind,price_amount_minor,price_currency,kind)
 SELECT id,id,true,'work','free',0,'','remote' FROM unnest(ARRAY['r1','r2']) id;
 INSERT INTO gateway_remote_agents(agent_id,card_url,connection_mode,timeout_seconds,cost_policy_id,health)
 SELECT id,'https://example.invalid/'||id,CASE WHEN id='r1' THEN 'direct' ELSE 'connector' END,60,'fixed','healthy' FROM gateway_company_agents;
 INSERT INTO gateway_remote_revisions(agent_id,revision,card_url,connection_mode,timeout_seconds,cost_policy_id,endpoint,protocol_version,capabilities,digest)
 SELECT agent_id,1,card_url,connection_mode,timeout_seconds,cost_policy_id,card_url||'/http','1.0',jsonb_build_object('binding',CASE WHEN agent_id='r1' THEN 'HTTP+JSON' ELSE 'JSONRPC' END),agent_id FROM gateway_remote_agents;
 INSERT INTO gateway_remote_approvals(agent_id,revision,approved_by,review) SELECT agent_id,1,'reviewer','{}' FROM gateway_remote_agents;
 UPDATE gateway_remote_agents SET approved_revision=1;
 INSERT INTO gateway_agent_grants SELECT 'w',agent_id,true,1,'approved' FROM gateway_remote_agents;
 INSERT INTO gateway_project_agents(workspace_id,project_id,agent_id,kind,allow_project_customization,remote_revision)
 SELECT 'w','`+projectA+`',agent_id,'remote',false,1 FROM gateway_remote_agents;
 INSERT INTO gateway_contracts VALUES ('w','`+projectA+`','work');
 INSERT INTO gateway_contract_versions VALUES ('w','`+projectA+`','work',1,'{"type":"object"}','{"type":"object"}','{"capability":"work"}','{"cancel":true,"input_required":true,"streaming":false,"multi_turn":true}','none','required',60,'{"mode":"metadata_only"}');
 INSERT INTO gateway_publications VALUES ('w','`+projectA+`','pub','work','work',false,NULL);
 INSERT INTO gateway_publication_revisions(workspace_id,project_id,publication_id,revision,contract_id,contract_version,group_id,strategy,member_count,policy)
 VALUES ('w','`+projectA+`','pub',1,'work',1,'group','ordered',2,'{"allow_failover":true}');
 INSERT INTO gateway_publication_members VALUES ('w','`+projectA+`','pub',1,'r1',1,'remote',1,NULL,1),('w','`+projectA+`','pub',1,'r2',2,'remote',1,NULL,1);
 UPDATE gateway_publications SET enabled=true,current_revision=1;
`)
	var pin testdb.BindingPin
	enqueue := func(id string) {
		t.Helper()
		if pin.ID == "" {
			pin = testdb.ApproveBinding(t, db, testdb.BindingTarget{WorkspaceID: "w", ProjectID: projectA, ConsumerID: "c", Alias: "work"})
		}
		releaseExec(t, db, ` INSERT INTO gateway_tasks(workspace_id,project_id,user_id,capability,tools,model_requests,input,background,policy_version,status,created_at,updated_at,
 id,consumer_id,principal_id,publication_id,publication_revision,a2a_context_id,agent_id,agent_snapshot)
 VALUES ('w','`+projectA+`','u','work','{}',0,'original','',1,'queued',now(),now(),$1,'c','u','pub',1,'ctx','r1','{"agent_id":"r1"}')`, id)
		releaseExec(t, db, `INSERT INTO gateway_task_binding_pins
 (workspace_id,project_id,access_client_id,consumer_id,principal_id,publication_id,publication_revision,task_id,binding_id,binding_revision,resolution_source,authorization_snapshot)
 VALUES ('w','`+projectA+`','ac_service','c','u','pub',1,$1,$2,$3,'a2a','{}')`, id, pin.ID, pin.Revision)
		releaseExec(t, db, `INSERT INTO gateway_messages VALUES ('w','`+projectA+`','c','u','pub',$1,$1,1,'send','hash')`, id)
	}
	now := time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC)
	g := &Gateway{db: db, clock: func() time.Time { return now }, remoteConfig: RemoteConfig{}}
	for _, id := range []string{"r1", "r2"} {
		url := "https://example.invalid/" + id
		mode, client := "direct", http.DefaultClient
		if id == "r2" {
			mode, client = "connector", &http.Client{Transport: &http.Transport{}}
		}
		g.remoteConfig[url] = RemoteTarget{Client: client, AllowedEndpoints: []string{url + "/http"}, ConnectionMode: mode, CostPolicyID: "fixed", Pricing: AgentPricing{Kind: "free"}}
	}
	return g, enqueue, func(d time.Duration) { now = now.Add(d) }
}

func TestRemoteDispatchPostgres(t *testing.T) {
	g, enqueue, advance := remoteFixture(t)
	db := g.db
	enqueue("task")
	var calls []RemoteRequest
	transport := remoteTestExchange(func(r RemoteRequest) (RemoteReport, error) {
		var committed bool
		if err := db.QueryRow(`SELECT EXISTS (SELECT FROM gateway_remote_attempts d JOIN gateway_tasks t USING(attempt_id)
    WHERE d.dispatch_id=$1 AND t.reconciliation_pending)`, r.DispatchID).Scan(&committed); err != nil || !committed {
			t.Fatalf("uncommitted dispatch %v", err)
		}
		calls = append(calls, r)
		switch len(calls) {
		case 1:
			return RemoteReport{Delivery: "not_delivered"}, nil
		case 2:
			return RemoteReport{}, context.DeadlineExceeded
		case 3:
			return RemoteReport{Delivery: "delivered", Status: "waiting_input", RemoteTaskID: "up", RemoteContextID: "thread"}, nil
		case 4:
			return RemoteReport{Delivery: "delivered", Status: "running"}, nil
		case 5:
			return RemoteReport{}, context.DeadlineExceeded
		case 6:
			return RemoteReport{Delivery: "delivered", Status: "cancelled"}, nil
		default:
			t.Fatalf("duplicate dispatch %+v", r)
			return RemoteReport{}, nil
		}
	})
	ctx := t.Context()
	step := func(operation, status string, pending bool) {
		t.Helper()
		advance(time.Minute)
		n := len(calls)
		if ok, err := g.dispatchRemote(ctx, transport); err != nil || !ok || len(calls) != n+1 || calls[n].Operation != operation {
			t.Fatalf("%s: worked=%v err=%v calls=%+v", operation, ok, err, calls)
		}
		var got string
		var unknown bool
		if err := db.QueryRow("SELECT status,reconciliation_pending FROM gateway_tasks WHERE id='task'").Scan(&got, &unknown); err != nil || got != status || unknown != pending {
			t.Fatalf("got %s pending=%v err=%v", got, unknown, err)
		}
	}
	step("send", "queued", false)
	step("send", "running", true)
	step("reconcile", "waiting_input", false)
	releaseExec(t, db, `INSERT INTO gateway_messages VALUES ('w','`+projectA+`','c','u','pub','next','task',2,'input','hash2');
 UPDATE gateway_tasks SET status='queued',resume_input='more' WHERE id='task'`)
	step("input", "running", false)
	releaseExec(t, db, "UPDATE gateway_tasks SET cancel_requested_at=now() WHERE id='task'")
	step("cancel", "running", true)
	step("reconcile", "cancelled", false)
	if calls[0].AgentID != "r1" || calls[1].AgentID != "r2" || calls[1].MessageID != calls[2].MessageID || calls[1].MessageID == calls[3].MessageID || string(calls[3].Input) != "more" {
		t.Fatalf("wrong message routing %+v", calls)
	}
	for _, r := range calls[2:] {
		if r.DispatchID != calls[1].DispatchID || r.AgentID != "r2" || (r.Operation != "input" && len(r.Input) > 0) {
			t.Fatalf("replayed or switched %+v", r)
		}
	}
	if ok, err := g.dispatchRemote(ctx, transport); err != nil || ok {
		t.Fatalf("terminal replay %v %v", ok, err)
	}

	// Change grants and capacity from a separate connection during transport.
	// Neither case may select the otherwise eligible second member.
	for _, tc := range []struct{ name, change, restore string }{
		{"disabled", `INSERT INTO gateway_target_availability SELECT workspace_id,id,'agent','r2',false FROM gateway_projects`, "UPDATE gateway_target_availability SET enabled=true"},
		{"revoked", "UPDATE gateway_agent_grants SET enabled=false WHERE agent_id='r2'", "UPDATE gateway_agent_grants SET enabled=true WHERE agent_id='r2'"},
		{"exhausted", `UPDATE gateway_projects SET policy=policy||'{"max_concurrency":0}'`, `UPDATE gateway_projects SET policy=policy||'{"max_concurrency":1}'`},
	} {
		enqueue(tc.name)
		transport := remoteTestExchange(func(r RemoteRequest) (RemoteReport, error) {
			releaseExec(t, db, tc.change)
			return RemoteReport{Delivery: "rejected_before_start"}, nil
		})
		if ok, err := g.dispatchRemote(ctx, transport); err != nil || !ok {
			t.Fatalf("%s dispatch %v %v", tc.name, ok, err)
		}
		var blocked bool
		if err := db.QueryRow(`SELECT status='rejected' AND agent_id='r1' FROM gateway_tasks WHERE id=$1`, tc.name).Scan(&blocked); err != nil || !blocked {
			t.Fatalf("%s did not block failover: %v", tc.name, err)
		}
		releaseExec(t, db, tc.restore)
	}
}

// AT-20 at the shared dispatch boundary. The two adapters race for exactly
// one fee. Reconciliation must neither resubmit the input nor reprice it.
func TestRemoteCostAT20Postgres(t *testing.T) {
	g, enqueue, advance := remoteFixture(t)
	db, ctx := g.db, t.Context()
	store, closeStore, err := g.newArtifactStore(ArtifactConfig{Backend: "local", LocalDir: t.TempDir(),
		DownloadURL: "https://example.invalid/files", SigningKey: make([]byte, 32), InlineBytes: 1024, MaxBytes: 1024,
		TemporaryTTL: time.Hour, MaxTTL: time.Hour, LinkTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	defer closeStore()
	g.artifacts = store
	releaseExec(t, db, `UPDATE gateway_projects SET policy=policy||'{"max_concurrency":2}';
 UPDATE gateway_company_agents SET pricing_kind='fixed',price_amount_minor=3,price_currency='USD';
 INSERT INTO gateway_cost_budgets(workspace_id,project_id,currency,period,mode,warning_micros,limit_micros)
 VALUES ('w','`+projectA+`','USD','month','hard',3000000,3000000)`)
	for url, target := range g.remoteConfig {
		target.Pricing = AgentPricing{Kind: "fixed", AmountMinor: 3, Currency: "USD"}
		g.remoteConfig[url] = target
	}
	// Acceptance and retries share the reservation. A disable before the
	// first send must release it even though no attempt was assigned.
	enqueue("disabled")
	if err := g.remoteTransaction(ctx, func(op *operation) error {
		if err := op.reserveRemoteTask("disabled"); err != nil {
			return err
		}
		return op.reserveRemoteTask("disabled")
	}); err != nil {
		t.Fatal(err)
	}
	releaseExec(t, db, "UPDATE gateway_consumers SET enabled=false")
	if ok, err := g.dispatchRemote(ctx, remoteTestExchange(func(RemoteRequest) (RemoteReport, error) {
		t.Fatal("sent after disable")
		return RemoteReport{}, nil
	})); !ok || err != nil {
		t.Fatalf("disabled: %v %v", ok, err)
	}
	releaseExec(t, db, "UPDATE gateway_consumers SET enabled=true")
	enqueue("first")
	enqueue("second")
	releaseExec(t, db, `UPDATE gateway_tasks SET agent_id='r2',agent_snapshot='{"agent_id":"r2"}' WHERE id='second'`)
	calls := make(chan RemoteRequest, 2)
	results := make(chan error, 2)
	for range 2 {
		go func() {
			ok, err := g.dispatchRemote(ctx, remoteTestExchange(func(r RemoteRequest) (RemoteReport, error) {
				calls <- r
				return RemoteReport{}, context.DeadlineExceeded
			}))
			if !ok && err == nil {
				err = fmt.Errorf("no dispatch work")
			}
			results <- err
		}()
	}
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if len(calls) != 1 {
		t.Fatalf("sent %d requests", len(calls))
	}
	sent := <-calls
	var held int64
	if err = db.QueryRow("SELECT sum(held_micros) FROM gateway_cost_budget_exposure").Scan(&held); err != nil || held != 3000000 {
		t.Fatalf("hold=%d err=%v", held, err)
	}
	releaseExec(t, db, "UPDATE gateway_company_agents SET price_amount_minor=8")
	advance(time.Minute)
	ok, err := g.dispatchRemote(ctx, remoteTestExchange(func(r RemoteRequest) (RemoteReport, error) {
		if r.Operation != "reconcile" || r.DispatchID != sent.DispatchID || len(r.Input) > 0 {
			t.Fatalf("bad lookup %+v", r)
		}
		return RemoteReport{Delivery: "delivered", Status: "succeeded", Parts: []artifact.Part{{Kind: "data", MediaType: "application/json", Body: []byte("{}")}}}, nil
	}))
	if !ok || err != nil {
		t.Fatalf("reconcile %v %v", ok, err)
	}
	var e costEntry
	err = g.remoteTransaction(ctx, func(op *operation) error {
		op.actor.Assignments = []RoleAssignment{bootstrapAssignment()}
		op.request = httptest.NewRequest("GET", "/v1/admin/costs?source=remote&target_type=group&target_id=group&request_id="+sent.DispatchID, nil)
		out, err := listCosts(op)
		if err != nil {
			return err
		}
		page := out.body.(costPage)
		if len(page.Entries) != 1 || len(page.Totals) != 1 || page.Totals[0].RemotePending != 1 {
			return fmt.Errorf("unexpected costs %+v", page)
		}
		e = page.Entries[0]
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if e.State != "settled" || e.Remote == nil || e.Remote.UsageCount != nil || e.Remote.UsageSource != "unknown" || e.Remote.PriceMinor != "3" || e.RequestID != sent.DispatchID {
		t.Fatalf("cost %+v", e)
	}
	for _, tc := range []struct {
		count string
		want  error
	}{{"12", nil}, {"12", nil}, {"13", errConflict}} {
		err = g.remoteTransaction(ctx, func(op *operation) error {
			op.actor.Assignments = []RoleAssignment{bootstrapAssignment()}
			body := fmt.Sprintf(`{"attempt_id":%q,"dispatch_id":%q,"usage_count":%q}`, e.AttemptID, e.RequestID, tc.count)
			op.request = httptest.NewRequest("POST", "/", strings.NewReader(body))
			op.request.Header.Set("Content-Type", "application/json")
			op.request.SetPathValue("workspace_id", "w")
			op.request.SetPathValue("project_id", projectA)
			_, err := reconcileRemoteUsage(op)
			return err
		})
		if err != tc.want {
			t.Fatalf("usage %s: %v", tc.count, err)
		}
	}
	var valid bool
	err = db.QueryRow(`SELECT (SELECT count(*)=1 AND sum(amount_minor)=3 FROM gateway_task_charges)
 AND (SELECT sum(estimated_micros)=3000000 AND sum(held_micros)=0 FROM gateway_cost_budget_exposure)
 AND EXISTS(SELECT FROM gateway_remote_attempts WHERE dispatch_id=$1 AND usage_count=12 AND reconciliation_state='resolved')
 AND EXISTS(SELECT FROM gateway_audit WHERE request_id=$1 AND actor_id='c' AND user_id='u'
 AND resource_id='pub' AND revision=1 AND agent_id=$2 AND outcome='succeeded')`, sent.DispatchID, sent.AgentID).Scan(&valid)
	if err != nil || !valid {
		t.Fatalf("settlement or audit: %v", err)
	}
}
