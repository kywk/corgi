package gateway

import (
	"context"
	"database/sql"
	"net/http"
	"testing"
	"time"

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

func TestRemoteDispatchPostgres(t *testing.T) {
	db, err := sql.Open("postgres", testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	releaseExec(t, db, `
 INSERT INTO gateway_workspaces(id,name) VALUES ('w','Workspace');
 INSERT INTO gateway_projects(workspace_id,id,name,background,policy,policy_version,limits)
 VALUES ('w','p','Project','','{"max_concurrency":1,"capabilities":["work"]}',1,'{}');
 INSERT INTO gateway_policy_versions VALUES ('w','p',1,'{}','{}');
 INSERT INTO gateway_consumers(id,workspace_id,project_id,enabled,actions,targets) VALUES ('c','w','p',true,'{invoke,resume}','{work}');
 INSERT INTO gateway_oauth_clients VALUES ('issuer','client','w','p','c',true);
 INSERT INTO gateway_principals VALUES ('w','p','c','u','service','service','c');
 INSERT INTO gateway_contexts VALUES ('w','p','c','u','ctx');
 INSERT INTO gateway_company_agents(id,name,enabled,capability,pricing_kind,price_amount_minor,price_currency,kind)
 SELECT id,id,true,'work','free',0,'','remote' FROM unnest(ARRAY['r1','r2']) id;
 INSERT INTO gateway_remote_agents(agent_id,card_url,connection_mode,timeout_seconds,cost_policy_id,health)
 SELECT id,'https://example.invalid/'||id,'direct',60,'fixed','healthy' FROM gateway_company_agents;
 INSERT INTO gateway_remote_revisions(agent_id,revision,card_url,connection_mode,timeout_seconds,cost_policy_id,endpoint,protocol_version,capabilities,digest)
 SELECT agent_id,1,card_url,connection_mode,timeout_seconds,cost_policy_id,card_url||'/http','1.0','{}',agent_id FROM gateway_remote_agents;
 INSERT INTO gateway_remote_approvals(agent_id,revision,approved_by,review) SELECT agent_id,1,'reviewer','{}' FROM gateway_remote_agents;
 UPDATE gateway_remote_agents SET approved_revision=1;
 INSERT INTO gateway_agent_grants SELECT 'w',agent_id,true,1,'approved' FROM gateway_remote_agents;
 INSERT INTO gateway_project_agents(workspace_id,project_id,agent_id,kind,allow_project_customization,remote_revision)
 SELECT 'w','p',agent_id,'remote',false,1 FROM gateway_remote_agents;
 INSERT INTO gateway_contracts VALUES ('w','p','work');
 INSERT INTO gateway_contract_versions VALUES ('w','p','work',1,'{}','{}','{"capability":"work"}','{"cancel":true,"input_required":true}','none','required',60,'{"mode":"metadata_only"}');
 INSERT INTO gateway_publications VALUES ('w','p','pub','work','work',false,NULL);
 INSERT INTO gateway_publication_revisions(workspace_id,project_id,publication_id,revision,contract_id,contract_version,group_id,strategy,member_count,policy)
 VALUES ('w','p','pub',1,'work',1,'group','ordered',2,'{"allow_failover":true}');
 INSERT INTO gateway_publication_members VALUES ('w','p','pub',1,'r1',1,'remote',1,NULL,1),('w','p','pub',1,'r2',2,'remote',1,NULL,1);
 UPDATE gateway_publications SET enabled=true,current_revision=1;
`)
	enqueue := func(id string) {
		t.Helper()
		releaseExec(t, db, ` INSERT INTO gateway_tasks(workspace_id,project_id,user_id,capability,tools,model_requests,input,background,policy_version,status,created_at,updated_at,
 id,consumer_id,principal_id,publication_id,publication_revision,a2a_context_id,agent_id,agent_snapshot)
 VALUES ('w','p','u','work','{}',0,'original','',1,'queued',now(),now(),$1,'c','u','pub',1,'ctx','r1','{"agent_id":"r1"}')`, id)
		releaseExec(t, db, `INSERT INTO gateway_messages VALUES ('w','p','c','u','pub',$1,$1,1,'send','hash')`, id)
	}
	enqueue("task")
	now := time.Now()
	g := &Gateway{db: db, clock: func() time.Time { return now }, remoteConfig: RemoteConfig{}}
	for _, id := range []string{"r1", "r2"} {
		url := "https://example.invalid/" + id
		g.remoteConfig[url] = RemoteTarget{Client: http.DefaultClient, AllowedEndpoints: []string{url + "/http"}, ConnectionMode: "direct", CostPolicyID: "fixed", Pricing: AgentPricing{Kind: "free"}}
	}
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
	ctx := WithRemoteDispatch(t.Context(), transport, nil)
	step := func(operation, status string, pending bool) {
		t.Helper()
		now = now.Add(time.Minute)
		n := len(calls)
		if ok, err := g.dispatchRemote(ctx); err != nil || !ok || len(calls) != n+1 || calls[n].Operation != operation {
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
	releaseExec(t, db, `INSERT INTO gateway_messages VALUES ('w','p','c','u','pub','next','task',2,'input','hash2');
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
	if ok, err := g.dispatchRemote(ctx); err != nil || ok {
		t.Fatalf("terminal replay %v %v", ok, err)
	}

	// Change grants and capacity from a separate connection during transport.
	// Neither case may select the otherwise eligible second member.
	for _, tc := range []struct{ name, change, restore string }{
		{"revoked", "UPDATE gateway_agent_grants SET enabled=false WHERE agent_id='r2'", "UPDATE gateway_agent_grants SET enabled=true WHERE agent_id='r2'"},
		{"exhausted", `UPDATE gateway_projects SET policy=policy||'{"max_concurrency":0}'`, `UPDATE gateway_projects SET policy=policy||'{"max_concurrency":1}'`},
	} {
		enqueue(tc.name)
		ctx := WithRemoteDispatch(t.Context(), remoteTestExchange(func(r RemoteRequest) (RemoteReport, error) {
			releaseExec(t, db, tc.change)
			return RemoteReport{Delivery: "rejected_before_start"}, nil
		}), nil)
		if ok, err := g.dispatchRemote(ctx); err != nil || !ok {
			t.Fatalf("%s dispatch %v %v", tc.name, ok, err)
		}
		var blocked bool
		if err := db.QueryRow(`SELECT status='rejected' AND agent_id='r1' FROM gateway_tasks WHERE id=$1`, tc.name).Scan(&blocked); err != nil || !blocked {
			t.Fatalf("%s did not block failover: %v", tc.name, err)
		}
		releaseExec(t, db, tc.restore)
	}
}
