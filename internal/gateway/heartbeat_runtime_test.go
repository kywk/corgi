package gateway

import (
	"net/http"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/internal/modelmeter"
	"github.com/whippet/corgi/internal/protocol"
	"github.com/whippet/corgi/internal/testdb"
)

func TestCR40RuntimeEvidence(t *testing.T) {
	start := time.Unix(100, 0)
	for _, ttl := range []time.Duration{12 * time.Second, time.Minute} {
		op := operation{gateway: &Gateway{leaseTTL: ttl}}
		node := Node{}
		node.LastHeartbeatAt = &start
		until := start.Add(min(ttl, 30*time.Second))
		for _, at := range []time.Time{start, until.Add(-time.Nanosecond), until} {
			op.now = at
			got, err := op.nodeRuntimeEvidence(node)
			if err != nil || at.Before(until) && (got.online != "online" || got.until != until) || at == until && got.online != "unknown" {
				t.Fatalf("ttl=%s at=%s evidence=%+v err=%v", ttl, at, got, err)
			}
		}
	}
	var group runtimeEvidence
	group.add(runtimeEvidence{online: "offline", until: start.Add(8 * time.Second)})
	group.add(runtimeEvidence{online: "offline", until: start.Add(4 * time.Second)})
	if group.online != "offline" || group.until != start.Add(4*time.Second) {
		t.Fatal(group)
	}
	group.add(runtimeEvidence{online: "unknown"})
	if group.online != "unknown" {
		t.Fatal(group)
	}
	group.add(runtimeEvidence{online: "online", until: start.Add(8 * time.Second)})
	if group.online != "online" || group.ready {
		t.Fatal(group)
	}
	group.add(runtimeEvidence{online: "online", until: start.Add(time.Second), ready: true})
	if !group.ready || group.until != start.Add(time.Second) {
		t.Fatal(group)
	}
}

func TestCR40AC08(t *testing.T) {
	f, g, s, other := invocationFixture(t)
	releaseExec(t, g.db, `UPDATE gateway_projects SET policy=policy||'{"max_concurrency":1}'::jsonb WHERE id=$1`, s.ProjectID)
	key := invocationKey(t, f, s, other)
	for _, alias := range []string{"direct", "mixed", "upstream"} {
		approvedBinding(t, f.app, testdb.BindingTarget{RequireOnline: true, WorkspaceID: s.WorkspaceID, ProjectID: s.ProjectID, LineageID: key.Key.LineageID, Alias: alias})
	}
	f.app.stop()
	f.app.background.Wait()
	f = f.withResourceHosts(routeNodeDirect, []Scope{s}, "worker")
	f.base = f.start()
	db := g.db
	project := NodeProject{WorkspaceID: s.WorkspaceID, ProjectID: s.ProjectID}
	token := unpack[struct{ Token string }](t, f.want(201, "POST", "/admin/nodes", testAdmin, "", crObject{
		"id": "worker", "name": "worker", "kind": "worker", "mode": "managed", "model_route": routeNodeDirect,
		"pool_id": "shared", "capacity": 1, "projects": []NodeProject{project},
	})).Token
	post := func(path string, body crObject) {
		t.Helper()
		got, err := f.exchange("POST", "/nodes/worker/"+path, token, "", body, func(r *http.Request) { r.Header.Set(modelmeter.AccountingHeader, "1") })
		if err != nil || got.code != 200 {
			t.Fatalf("%s: %d %v", path, got.code, err)
		}
	}
	discover := func(id string) crObject { return crObject{"ref": id, "manifestVersion": "1.0", "source": "discover"} }
	isolated := pa21Request(t, f.app, key.Token, crHello, crHandshake(discover(other.ProjectID)), 200)
	if len(array(array(isolated, "projects")[0].(crObject), "agents")) != 0 {
		t.Fatal("bindings leaked into sibling project")
	}
	hello := crHandshake(discover(s.ProjectID))
	read := func() map[string]crObject {
		t.Helper()
		v := pa21Request(t, f.app, key.Token, crHello, hello, 200)
		out := map[string]crObject{}
		for _, item := range array(array(v, "projects")[0].(crObject), "agents") {
			x := item.(crObject)
			out[regString(x, "name")] = x
		}
		return out
	}
	check := func(x crObject, enabled bool, online string, available, ready, queue bool) {
		t.Helper()
		if x["enabled"] != enabled || x["online"] != online || x["available"] != available || x["ready"] != ready || x["allowQueue"] != queue || (x["error"] == nil) != available {
			t.Fatalf("want %t %s %t %t %t got %v", enabled, online, available, ready, queue, x)
		}
	}
	check(read()["direct"], true, "unknown", false, false, false)
	sendBlocked := func(id string) {
		t.Helper()
		_, err := pa22Service(f.app, key, s).Send(t.Context(), protocol.Message{Alias: "direct", MessageID: id, Input: []byte(`{"text":"hello"}`)})
		var n int
		if err == nil || db.QueryRow("SELECT count(*) FROM gateway_messages WHERE message_id=$1", id).Scan(&n) != nil || n != 0 {
			t.Fatalf("unexpected admission: %v, %d", err, n)
		}
	}
	sendBlocked("offline")
	report := crObject{"kind": "worker", "model_route": routeNodeDirect, "capabilities": []string{"work"},
		"ready_models":                []ProjectReadyModels{{NodeProject: project, ModelIDs: []string{"assist"}}},
		"agent_resource_capabilities": resourceCapabilities(agentresources.MaxResolveBytes)}
	post("register", report)
	releaseExec(t, db, `UPDATE gateway_nodes SET ready_models='[]'`)
	check(read()["direct"], true, "unknown", false, false, false)
	post("register", report)
	live := read()
	check(live["direct"], true, "online", true, true, false)
	check(live["mixed"], true, "online", true, true, false)
	check(live["upstream"], true, "unknown", false, false, false)
	observed, err := time.Parse(time.RFC3339Nano, regString(live["direct"], "observedAt"))
	if err != nil || observed.Add(90*time.Second).Format(time.RFC3339Nano) != live["direct"]["statusValidUntil"] {
		t.Fatal("unexpected status lifetime")
	}
	if live["direct"]["lastOnlineAt"] == nil || live["direct"]["onlineValidUntil"] != read()["direct"]["onlineValidUntil"] {
		t.Fatal("heartbeat extended on read")
	}
	releaseExec(t, db, `UPDATE gateway_binding_revisions SET is_default=false,status='disabled' WHERE publication_id='agent:local'`)
	check(read()["direct"], false, "online", false, false, false)
	releaseExec(t, db, `UPDATE gateway_binding_revisions SET status='enabled',is_default=true WHERE publication_id='agent:local';
 INSERT INTO gateway_node_sessions(node_id,session_id,epoch,protocol_version,client_name,client_version,opened_at,last_seen_at,closed_at)
 VALUES ('worker','sess-1',1,1,'fixture','1',now(),now(),now())`)
	down := read()
	check(down["direct"], true, "offline", false, false, false)
	check(down["mixed"], true, "unknown", false, false, false)
	releaseExec(t, db, `INSERT INTO gateway_binding_revisions
 SELECT workspace_id,project_id,access_client_id,binding_id,2,requirement_id,requirement_revision,
 publication_id,publication_revision,candidate_hash,contract_snapshot,policy_snapshot,'allow-queue','reviewing',false
 FROM gateway_binding_revisions WHERE publication_id='group:local';
 INSERT INTO gateway_binding_members SELECT workspace_id,project_id,access_client_id,binding_id,2,
 publication_id,publication_revision,agent_id,position,permission_ceiling FROM gateway_binding_members WHERE publication_id='group:local';
 UPDATE gateway_binding_revisions SET is_default=false,status='retired' WHERE revision=1 AND publication_id='group:local';
 UPDATE gateway_binding_revisions SET status='enabled' WHERE revision=2;
 UPDATE gateway_agent_grants SET enabled=false WHERE agent_id='remote'`)
	check(read()["mixed"], true, "offline", true, false, true)
	releaseExec(t, db, `UPDATE gateway_nodes SET heartbeat_at=now(),draining=true`)
	check(read()["direct"], true, "unknown", false, false, false)
	releaseExec(t, db, `UPDATE gateway_nodes SET draining=false`)
	check(read()["mixed"], true, "online", true, true, true)
	task, err := pa22Service(f.app, key, s).Send(t.Context(), protocol.Message{Alias: "direct", MessageID: "first", Input: []byte(`{"text":"hello"}`)})
	if err != nil {
		t.Fatal(err)
	}
	sendBlocked("full")
	full := read()
	check(full["direct"], true, "online", false, false, false)
	check(full["mixed"], true, "online", false, false, false)
	problem := full["mixed"]["error"].(crObject)
	if problem["code"] != "runtime_unavailable" || problem["retryable"] != true || array(problem, "reasons")[1] != "queue_full" {
		t.Fatal(problem)
	}
	post("claim", crObject{"request_id": "claim-first", "task_id": task.ID})
	busy := read()
	check(busy["direct"], true, "online", true, false, false)
	check(busy["mixed"], true, "online", true, false, true)
	if busy["mixed"]["reason"] != "capacity_busy" {
		t.Fatal(busy["mixed"])
	}
	releaseExec(t, db, `UPDATE gateway_agent_grants SET enabled=false WHERE agent_id='local'`)
	check(read()["mixed"], true, "unknown", false, false, false)
}

func TestCR40Inference(t *testing.T) {
	s := newOutboundScenario(t)
	check := func(want string, ready bool) {
		t.Helper()
		if err := s.g.remoteTransaction(t.Context(), func(op *operation) error {
			node := runtimeEvidence{online: "online", last: op.now, until: op.now.Add(time.Minute), ready: true}
			got, err := op.withInferenceEvidence(node, s.provider.id)
			if err == nil && (got.online != want || got.ready != ready || got.until.After(op.now.Add(30*time.Second))) {
				t.Fatalf("want %s ready=%t got %+v", want, ready, got)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	check("online", true)
	if got, _ := s.provider.poll(0, 4, 1); got.code != 200 {
		t.Fatalf("poll %d", got.code)
	}
	check("online", false)
	releaseExec(t, s.db, `UPDATE gateway_model_provider_sessions SET last_seen_at=now()-interval '30 seconds'`)
	check("unknown", false)
}

func TestCR40QueueDeadline(t *testing.T) {
	f, g, s, _ := invocationFixture(t)
	key := invocationKey(t, f, s)
	approveInvocation(t, g, key, s, "direct")
	svc := pa22Service(g, key, s)
	msg := protocol.Message{Alias: "direct", MessageID: "deadline", Input: []byte(`{"text":"hello"}`)}
	task, err := svc.Send(t.Context(), msg)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.evaluationTx(t.Context(), func(op *operation) error {
		var deadline time.Time
		if err := op.row(`SELECT m.created_at+c.timeout_seconds*interval '1 second' FROM gateway_messages m
 JOIN gateway_task_binding_pins b ON b.task_id=m.task_id
 JOIN gateway_publication_revisions r ON (r.workspace_id,r.project_id,r.publication_id,r.revision)=
 (b.workspace_id,b.project_id,b.publication_id,b.publication_revision)
 JOIN gateway_contract_versions c ON (c.workspace_id,c.project_id,c.contract_id,c.version)=
 (r.workspace_id,r.project_id,r.contract_id,r.contract_version) WHERE m.task_id=$1`, task.ID).Scan(&deadline); err != nil {
			return err
		}
		for _, step := range []struct {
			at   time.Time
			want string
		}{{deadline.Add(-time.Microsecond), "queued"}, {deadline, "failed"}} {
			op.now = step.at
			if err := op.expireBindingQueue(); err != nil {
				return err
			}
			current, err := op.task(task.ID)
			if err != nil {
				return err
			}
			if current.Status != step.want || step.want == "failed" && current.ReasonCode != "queue_timeout" {
				t.Errorf("queue deadline: %s %s", current.Status, current.ReasonCode)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	replay, err := svc.Send(t.Context(), msg)
	if err != nil || replay.ID != task.ID {
		t.Fatal("expired delivery must not create another task", err)
	}
}
