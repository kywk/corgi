package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/artifact"
	"github.com/whippet/corgi/internal/protocol"
)

func TestCR32Native(t *testing.T) {
	f, g, s, b := invocationFixture(t)
	key := invocationKey(t, f, s, b)
	peer := invocationKey(t, f, s)
	path := "/v1/projects/" + s.ProjectID + "/messages:send"
	svc := pa22Service(g, key, s)
	msg := protocol.Message{Alias: "direct", MessageID: "standard", Input: []byte(`{"text":"hello"}`)}
	if _, err := svc.Send(t.Context(), msg); !errors.Is(err, protocol.ErrDenied) {
		t.Fatal(err)
	}
	pin := approveInvocation(t, g, key, s, "direct")
	body := crObject{"name": "direct", "bindingId": pin.ID, "messageId": "one", "input": crObject{"text": "hello"}}
	send := func(want int) crObject { t.Helper(); return pa21Request(t, g, key.Token, path, crWire(body), want) }
	send(400)
	body["bindingRevision"] = 2
	send(409)
	body["bindingRevision"] = 1
	pa21Request(t, g, peer.Token, path, crWire(body), 404)
	pa21Request(t, g, key.Token, strings.Replace(path, s.ProjectID, b.ProjectID, 1), crWire(body), 404)
	body["manifestHash"] = crHash("unknown")
	send(404)
	delete(body, "manifestHash")
	task := send(200)
	if task["status"] != "queued" || task["taskId"] == nil || task["contextId"] == nil {
		t.Fatal(task)
	}
	if send(200)["taskId"] != task["taskId"] {
		t.Fatal("duplicate task")
	}
	body["input"] = "different"
	send(409)
	body["input"] = crObject{"text": "hello"}
	prior, err := svc.Send(t.Context(), msg)
	if err != nil {
		t.Fatal(err)
	}
	releaseExec(t, g.db, "UPDATE gateway_binding_revisions SET is_default=false")
	if got, err := svc.Send(t.Context(), msg); err != nil || got.ID != prior.ID {
		t.Fatal(got.ID, err)
	}
	msg.MessageID = "other"
	if _, err := svc.Send(t.Context(), msg); !errors.Is(err, protocol.ErrDenied) {
		t.Fatal(err)
	}
	releaseExec(t, g.db, "UPDATE gateway_tasks SET status='waiting_input' WHERE id=$1", task["taskId"])
	r := httptest.NewRequest("POST", strings.Replace(path, ":send", ":stream", 1), strings.NewReader(crWire(body)))
	r.Header.Set("Authorization", "Bearer "+key.Token)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	g.mux.ServeHTTP(w, r)
	var event crObject
	if w.Code != 200 || w.Header().Get("Content-Type") != "text/event-stream" || json.Unmarshal([]byte(strings.TrimPrefix(w.Body.String(), "data: ")), &event) != nil || event["taskId"] != task["taskId"] || event["status"] != "input_required" {
		t.Fatal(w.Code, w.Body.String())
	}
	store, closeStore, err := g.newArtifactStore(ArtifactConfig{
		Backend: "local", LocalDir: t.TempDir(), DownloadURL: "https://example.invalid/files", SigningKey: bytes.Repeat([]byte{1}, 32),
		InlineBytes: 512, MaxBytes: 1024, TemporaryTTL: time.Minute, MaxTTL: time.Hour, LinkTTL: time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer closeStore()
	g.artifacts = store
	ref := artifact.Ref{Task: regString(task, "taskId"), Artifact: "answer"}
	if err = g.evaluationTx(t.Context(), func(op *operation) error {
		if _, err := op.exec("UPDATE gateway_tasks SET status='running' WHERE id=$1", ref.Task); err != nil {
			return err
		}
		prepared, err := g.prepareArtifact(op.ctx, op.tx, ref, []artifact.Part{{Kind: "data", MediaType: "application/json", Body: []byte(`{"result":"ok"}`)}})
		if err != nil {
			return err
		}
		if err = prepared.Attach(op.ctx, op.tx); err != nil {
			return err
		}
		_, err = op.exec("UPDATE gateway_tasks SET status='succeeded' WHERE id=$1", ref.Task)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	releaseExec(t, g.db, "UPDATE gateway_consumers SET actions='{invoke}'")
	if result := send(200); result["status"] != "completed" || result["output"] != nil {
		t.Fatal("output without read")
	}
	history := "/v1/projects/" + s.ProjectID + "/requirements/direct/tasks/" + ref.Task
	releaseExec(t, g.db, "UPDATE gateway_consumers SET actions='{cancel}'")
	pa21Request(t, g, key.Token, history, "", 403)
	if result := pa21Request(t, g, key.Token, history+":cancel", "{}", 200); result["status"] != "completed" || result["output"] != nil {
		t.Fatal("cancel without read must not deliver or consume output")
	}
	releaseExec(t, g.db, "UPDATE gateway_consumers SET actions='{invoke,read}'")
	if result := send(200); reviewJSON(result["output"]) != `{"result":"ok"}` {
		t.Fatal("missing authorized output")
	}
	if result := send(200); result["output"] != nil {
		t.Fatal("metadata delivery was not acknowledged")
	}
	if result := pa21Request(t, g, key.Token, history, "", 200); result["status"] != "completed" || result["output"] != nil {
		t.Fatal("metadata-only history must retain status without re-delivering output")
	}
	releaseExec(t, g.db, "UPDATE gateway_binding_revisions SET status='revoked'")
	send(409)
}

func TestCR32ReviewedResource(t *testing.T) {
	f := newReviewFixture(t, true)
	// The registration fixture publishes the directory directly. Supply its
	// equivalent Workbench revision for execution and a positive model budget.
	c := aliasTestContract()
	pin := workbenchAgentPin{CompanyRevision: 1, AssignmentRevision: 1, Contract: &c}
	settings := workbenchPublicationSettings{
		DirectAgentIDs: []string{"first", "second"}, Agents: map[string]workbenchAgentPin{"first": pin, "second": pin},
		Groups:  map[string]workbenchGroup{"team": {WorkbenchGroupRoute: WorkbenchGroupRoute{"ordered", []string{"first", "second"}}}},
		Aliases: []publicationBinding{{WorkbenchTarget{"agent", "first"}, "x", "x", c}, {WorkbenchTarget{"agent", "second"}, "y", "y", c}, {WorkbenchTarget{"group", "team"}, "g", "g", c}},
	}
	releaseExec(t, f.g.db, `INSERT INTO gateway_release_revisions(workspace_id,project_id,agent_id,revision,published_at,change_reason_code,settings)
 VALUES('one',$1,$2,1,now(),'publish',$3)`, projectA, workbenchPublicationSubject, reviewJSON(settings))
	releaseExec(t, f.g.db, `UPDATE gateway_projects SET policy=policy||'{"model_request_budget":10,"max_concurrency":1}'::jsonb WHERE id=$1`, projectA)
	releaseExec(t, f.g.db, "INSERT INTO gateway_policy_versions SELECT workspace_id,id,policy_version,limits,policy FROM gateway_projects WHERE id=$1", projectA)
	items, _ := f.prepare()
	for _, raw := range items {
		if item := raw.(crObject); item["candidateId"] == "group:team" {
			item["dispatchPolicy"] = "allow-queue"
		}
	}
	f.call("reviewer", f.path+"/decisions", f.batch("approve", items), 200)
	var id, hash string
	if err := f.g.db.QueryRow("SELECT binding_id,manifest_hash FROM gateway_binding_revisions CROSS JOIN gateway_client_manifests WHERE status='enabled'").Scan(&id, &hash); err != nil {
		t.Fatal(err)
	}
	body := crObject{"name": "read", "bindingId": id, "bindingRevision": 1, "manifestHash": hash, "messageId": "hello", "input": crObject{"text": "hello"}}
	send := func(want int) crObject {
		t.Helper()
		return pa21Request(t, f.g, f.key, "/v1/projects/"+projectA+"/messages:send", crWire(body), want)
	}
	task := send(200)
	var raw []byte
	if err := f.g.db.QueryRow(`SELECT agent_snapshot FROM gateway_tasks t JOIN gateway_task_binding_pins p ON t.id=p.task_id WHERE t.id=$1 AND p.resolution_source='manifest' AND p.manifest_hash=$2`, task["taskId"], hash).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var snapshot CompanyAgentSnapshot
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		t.Fatal(err)
	}
	manifest, err := snapshot.ResourcePolicy.WorkerManifest(snapshot.Resources)
	if err != nil || !manifest.VerifyText() || len(manifest.InstructionLayers[1].Entries) == 0 || manifest.InstructionLayers[1].Entries[0].TextBody != "check" {
		t.Fatal("missing reviewed instructions", err)
	}
	// Both the task column and the worker policy must drop excess tools.
	snapshot.Tools = []string{"read", "write"}
	snapshot.ResourcePolicy.Resolution.ToolAllowlist = snapshot.Tools
	if err = restrictInvocationTools(&snapshot, []string{"read"}); err != nil {
		t.Fatal(err)
	}
	manifest, err = snapshot.ResourcePolicy.WorkerManifest(snapshot.Resources)
	if err != nil || !manifest.VerifyText() || strings.Join(snapshot.Tools, ",") != "read" || strings.Join(manifest.ToolAllowlist, ",") != "read" {
		t.Fatal("tool ceiling", err)
	}
	if err = restrictInvocationTools(&snapshot, []string{"write"}); err != errPolicy {
		t.Fatal("tool expansion", err)
	}
	releaseExec(t, f.g.db, "UPDATE gateway_namespace_grants SET can_reference=false")
	send(403)
	releaseExec(t, f.g.db, "UPDATE gateway_registration_resource_revisions SET status='revoked'")
	send(409)
}
