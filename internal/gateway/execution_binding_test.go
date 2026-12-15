package gateway

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/internal/modelmeter"
	"github.com/whippet/corgi/internal/protocol"
	"github.com/whippet/corgi/internal/testdb"
)

func TestCR32bSharedSkill(t *testing.T) {
	g, _, _ := remoteFixture(t)
	db := g.db
	const p = projectA
	releaseExec(t, db, `
 INSERT INTO gateway_access_clients(workspace_id,id,enabled,name) VALUES ('w','ac_other',true,'other');
 INSERT INTO gateway_access_client_projects(workspace_id,access_client_id,project_id,enabled,actions,targets)
 VALUES ('w','ac_other','`+p+`',true,'{invoke,resume,read}','{*}');
 INSERT INTO gateway_consumers(access_client_id,id,workspace_id,project_id,enabled,actions,targets)
 VALUES ('ac_other','other','w','`+p+`',true,'{invoke,resume}','{work}');
 INSERT INTO gateway_principals VALUES ('w','`+p+`','other','u','service','service','other');
 INSERT INTO gateway_contexts VALUES ('w','`+p+`','other','u','ctx');
 UPDATE gateway_binding_revisions SET is_default=false;`)
	for _, consumer := range []string{"c", "other"} {
		testdb.ApproveBinding(t, db, testdb.BindingTarget{WorkspaceID: "w", ProjectID: p, Alias: "work", ConsumerID: consumer})
	}
	releaseExec(t, db, `
 INSERT INTO gateway_registration_namespaces VALUES ('w','`+p+`','erp');
 INSERT INTO gateway_namespace_grants(workspace_id,project_id,namespace,access_client_id,can_reference)
 SELECT workspace_id,project_id,'erp',access_client_id,true FROM gateway_access_client_projects;
 INSERT INTO gateway_registration_resources VALUES ('w','`+p+`','res','erp','skill','read');
 INSERT INTO gateway_registration_candidates (workspace_id,project_id,access_client_id,id,kind,full_name,behavior_hash,declaration,status)
 VALUES ('w','`+p+`','ac_service','skill','skill','erp.read','sha256:'||repeat('a',64),'{}','enabled');
 INSERT INTO gateway_registration_resource_revisions(workspace_id,project_id,resource_id,revision,content_hash,source_client_id,candidate_id,status)
 VALUES ('w','`+p+`','res',1,'sha256:'||repeat('a',64),'ac_service','skill','enabled');
 INSERT INTO gateway_binding_revisions
 SELECT workspace_id,project_id,access_client_id,binding_id,2,requirement_id,requirement_revision,
 publication_id,publication_revision,candidate_hash,contract_snapshot,policy_snapshot,dispatch_policy,'reviewing',false
 FROM gateway_binding_revisions WHERE is_default;
 INSERT INTO gateway_binding_members SELECT m.workspace_id,m.project_id,m.access_client_id,m.binding_id,2,
 m.publication_id,m.publication_revision,m.agent_id,m.position,m.permission_ceiling
 FROM gateway_binding_members m JOIN gateway_binding_revisions b ON b.binding_id=m.binding_id AND b.is_default;
 INSERT INTO gateway_binding_resources(workspace_id,project_id,access_client_id,binding_id,binding_revision,resource_id,resource_revision,source,position)
 SELECT workspace_id,project_id,access_client_id,binding_id,2,'res',1,'project',1 FROM gateway_binding_revisions WHERE is_default;
 UPDATE gateway_binding_revisions SET status='enabled' WHERE revision=2;
 INSERT INTO gateway_tasks(workspace_id,project_id,user_id,capability,tools,model_requests,input,background,policy_version,status,created_at,updated_at,
 id,consumer_id,principal_id,publication_id,publication_revision,a2a_context_id,agent_id,agent_snapshot)
 SELECT 'w','`+p+`','u','work','{}',0,'original','',1,'queued',now(),now(),id,c,'u','pub',1,'ctx','r1','{"agent_id":"r1"}'
 FROM (VALUES ('missing','c'),('live','c'),('queued','other')) jobs(id,c);
 UPDATE gateway_tasks SET updated_at=now()+interval '1 hour' WHERE id='queued';
 INSERT INTO gateway_messages SELECT 'w','`+p+`',consumer_id,'u','pub',id,id,1,'send','hash' FROM gateway_tasks;
 INSERT INTO gateway_task_binding_pins
 SELECT t.workspace_id,t.project_id,c.access_client_id,c.id,'u','pub',1,t.id,b.binding_id,2,'a2a',NULL,'{}'
 FROM gateway_tasks t JOIN gateway_consumers c ON c.id=t.consumer_id
 JOIN gateway_binding_revisions b ON b.access_client_id=c.access_client_id AND b.is_default WHERE t.id<>'missing';`)
	dispatch := func(want, status string) {
		t.Helper()
		got := ""
		worked, err := g.dispatchRemote(t.Context(), remoteTestExchange(func(r RemoteRequest) (RemoteReport, error) {
			got = r.Operation
			return RemoteReport{Delivery: "delivered", Status: status, RemoteTaskID: "up", RemoteContextID: "ctx"}, nil
		}))
		if err != nil || got != want || worked != (want != "") {
			t.Fatalf("dispatch %q want %q worked=%v: %v", got, want, worked, err)
		}
	}
	action := func(name string) {
		t.Helper()
		err := g.remoteTransaction(t.Context(), func(op *operation) error {
			op.actor.WorkspaceID, op.actor.ProjectID, op.actor.Actor.ID = "w", p, "reviewer"
			op.gate = "resource.manage"
			op.request = httptest.NewRequest("POST", "/", nil)
			op.request.SetPathValue("resourceId", "res")
			q := reviewRequest{operation: op, scope: Scope{WorkspaceID: "w", ProjectID: p}, operationID: name, input: crObject{"action": name, "expectedRevision": 1, "reason": "fixture"}}
			out, err := q.action()
			if err == nil && len(out["impact"].(reviewEffects).Clients) != 2 {
				t.Fatal("missing affected client")
			}
			return err
		})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	// The first exchange proves no delivery. Disabling its shared Skill
	// during that exchange must pause the retry on the next approved member.
	worked, err := g.dispatchRemote(t.Context(), remoteTestExchange(func(r RemoteRequest) (RemoteReport, error) {
		if r.AgentID != "r1" || r.Operation != "send" {
			t.Fatal("unexpected first dispatch")
		}
		action("disable")
		return RemoteReport{Delivery: "not_delivered"}, nil
	}))
	if !worked || err != nil {
		t.Fatalf("initial dispatch: %v %v", worked, err)
	}
	dispatch("", "")
	action("retire")
	dispatch("send", "running")
	action("revoke")
	var valid bool
	if err := db.QueryRow(`SELECT
 (SELECT status='queued' FROM gateway_tasks WHERE id='missing') AND
 (SELECT status='cancelled' FROM gateway_tasks WHERE id='queued') AND
 (SELECT status='cancelling' FROM gateway_tasks WHERE id='live') AND
 (SELECT count(DISTINCT agent_id)=2 FROM gateway_task_binding_members WHERE task_id='live') AND
 (SELECT count(*)=1 FROM gateway_task_binding_revocations WHERE outcome='unconfirmed')`).Scan(&valid); err != nil || !valid {
		t.Fatalf("revocation: %v %v", valid, err)
	}
	if err := g.remoteTransaction(t.Context(), func(op *operation) error {
		if err := op.checkExecutionBinding("live", "r2", true); err != errPolicy {
			t.Fatalf("revoked execution: %v", err)
		}
		trace, err := op.taskTrace(adminTask{Task: Task{WorkspaceID: "w", ProjectID: p, ID: "live"}})
		if err == nil && !bytes.Contains(trace, []byte("remote_ack_pending")) {
			t.Fatal("missing pending acknowledgement")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	dispatch("cancel", "cancelled")
	dispatch("", "")
	if err := db.QueryRow("SELECT count(*)=2 FROM gateway_task_binding_revocations WHERE outcome='confirmed'").Scan(&valid); err != nil || !valid {
		t.Fatalf("confirm: %v %v", valid, err)
	}
}

func TestCR32bManagedLease(t *testing.T) {
	f, g, s, other := invocationFixture(t)
	key := invocationKey(t, f, s, other)
	pin := approvedBinding(t, f.app, testdb.BindingTarget{WorkspaceID: s.WorkspaceID, ProjectID: s.ProjectID, LineageID: key.Key.LineageID, Alias: "direct"})
	task, err := pa22Service(g, key, s).Send(t.Context(), protocol.Message{Alias: "direct", MessageID: "managed", Input: []byte(`{"text":"hello"}`)})
	if err != nil {
		t.Fatal(err)
	}
	// Stop the original sweeper before starting the Gateway with its approved worker.
	f.app.stop()
	f.app.background.Wait()
	f = f.withResourceHosts(routeNodeDirect, []Scope{s}, "direct")
	f.base = f.start()
	project := NodeProject{WorkspaceID: s.WorkspaceID, ProjectID: s.ProjectID}
	token := unpack[struct {
		Token string `json:"token"`
	}](t, f.want(201, "POST", "/admin/nodes", testAdmin, "", map[string]any{
		"id": "direct", "name": "direct", "kind": "worker", "mode": "managed", "model_route": routeNodeDirect,
		"pool_id": "shared", "capacity": 1, "projects": []NodeProject{project},
	})).Token
	request := func(path string, body any, code int) wireResponse {
		t.Helper()
		got, err := f.exchange("POST", "/nodes/direct/"+path, token, "", body, func(r *http.Request) { r.Header.Set(modelmeter.AccountingHeader, "1") })
		if err != nil || got.code != code {
			t.Fatalf("%s got %d want %d: %v %s", path, got.code, code, err, got.body)
		}
		return got
	}
	request("register", map[string]any{"kind": "worker", "model_route": routeNodeDirect, "capabilities": []string{"work"},
		"ready_models":                []ProjectReadyModels{{NodeProject: project, ModelIDs: []string{"assist"}}},
		"agent_resource_capabilities": resourceCapabilities(agentresources.MaxResolveBytes)}, 200)
	claim := map[string]string{"request_id": "first", "task_id": task.ID}
	releaseExec(t, g.db, "UPDATE gateway_binding_revisions SET is_default=false,status='disabled' WHERE binding_id=$1", pin.ID)
	request("claim", claim, 204)
	releaseExec(t, g.db, "UPDATE gateway_binding_revisions SET status='enabled' WHERE binding_id=$1", pin.ID)
	a := unpack[map[string]assignment](t, request("claim", claim, 200))["assignment"]
	releaseExec(t, g.db, "UPDATE gateway_binding_revisions SET status='disabled' WHERE binding_id=$1", pin.ID)
	beat := map[string]any{"leases": []map[string]any{{"attempt_id": a.AttemptID, "lease_version": a.LeaseVersion}}}
	before := unpack[nodeHeartbeat](t, f.beat("/nodes/direct", token, beat))
	if len(before.Assignments) != 1 || before.Assignments[0].CancelRequested {
		t.Fatalf("disabled running attempt was interrupted %+v", before.Assignments)
	}
	if err := f.app.remoteTransaction(t.Context(), func(op *operation) error {
		op.actor.WorkspaceID, op.actor.ProjectID, op.actor.Actor.ID = s.WorkspaceID, s.ProjectID, "reviewer"
		op.request = httptest.NewRequest("POST", "/", nil)
		op.request.SetPathValue("bindingId", pin.ID)
		q := reviewRequest{operation: op, scope: s, operationID: "stop", input: crObject{"action": "revoke", "expectedRevision": 1, "reason": "fixture"}}
		_, err := q.action()
		return err
	}); err != nil {
		t.Fatal(err)
	}
	after := unpack[nodeHeartbeat](t, f.beat("/nodes/direct", token, beat))
	if len(after.Assignments) != 1 || !after.Assignments[0].CancelRequested || !after.Assignments[0].ExpiresAt.Equal(before.Assignments[0].ExpiresAt) {
		t.Fatal("revoked attempt was renewed or did not request stop")
	}
	request("attempts/"+a.AttemptID+"/model/reserve", map[string]any{"lease_version": a.LeaseVersion, "request_id": "blocked", "request_sha256": strings.Repeat("a", 64)}, 409)
	request("attempts/"+a.AttemptID+"/tool-grants", map[string]any{"lease_version": a.LeaseVersion, "call_id": "tool", "tool_id": "read", "arguments": map[string]any{}}, 409)
	request("attempts/"+a.AttemptID+"/finish", map[string]any{"lease_version": a.LeaseVersion, "status": "cancelled", "reclaimed": true}, 200)
	var ok bool
	if err := g.db.QueryRow("SELECT EXISTS(SELECT FROM gateway_task_binding_revocations WHERE task_id=$1 AND outcome='confirmed')", task.ID).Scan(&ok); err != nil || !ok {
		t.Fatalf("missing confirmation %v", err)
	}
}
