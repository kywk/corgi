package gateway

import (
	"net/http"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/internal/modelmeter"
	"github.com/whippet/corgi/internal/testdb"
)

func TestCR32RunBindings(t *testing.T) {
	f, s, key, start, linear := runPolicyFixture(t)
	db := f.app.db
	peer := unpack[issuedKey](t, f.releaseWant(201, "POST", invocationKeys, policyTestAuthor, map[string]any{
		"revision": invocationRevision(t, f), "name": "peer", "environment": "non_prod", "owner": "alice", "owningTeam": "team",
		"accessClient": key.Key.AccessClient, "grants": []keyGrant{invocationGrant(s)},
	}))
	approve := func(id, name string) testdb.BindingPin {
		return approvedBinding(t, f.app, testdb.BindingTarget{WorkspaceID: s.WorkspaceID, ProjectID: s.ProjectID, LineageID: key.Key.LineageID, Alias: "alias-" + id, Name: name})
	}
	approve("parent", "parent")
	summary := approve("summary", "summary")
	const w = "/projects/work/workflow-runs"
	const l = "/projects/work/linear-runs"
	reject := func() {
		t.Helper()
		f.want(409, "POST", w, key.Token, "", start)
		f.want(409, "POST", l, key.Token, "", linear)
	}
	reject()
	draft := approve("draft", "draft")
	releaseExec(t, db, "UPDATE gateway_binding_revisions SET is_default=false WHERE binding_id=$1", draft.ID)
	reject()
	releaseExec(t, db, "UPDATE gateway_binding_revisions SET is_default=true WHERE binding_id=$1", draft.ID)
	wr := unpack[workflowRun](t, f.want(201, "POST", w, key.Token, "", start))
	lr := unpack[linearRun](t, f.want(200, "POST", l, key.Token, "", linear))
	wp, lp := w+"/"+wr.ID, l+"/"+lr.ID
	for _, path := range []string{wp, lp} {
		f.want(404, "GET", path, peer.Token, "", nil)
		f.want(404, "POST", path+"/cancel", peer.Token, "", map[string]any{})
	}
	f.want(404, "GET", "/projects/other/workflow-runs/"+wr.ID, key.Token, "", nil)
	f.want(404, "GET", "/projects/other/linear-runs/"+lr.ID, key.Token, "", nil)
	releaseExec(t, db, "UPDATE gateway_binding_revisions SET is_default=false WHERE binding_id=$1", summary.ID)
	approve("summary", "replacement")
	f.want(200, "POST", w, key.Token, "", start)
	f.want(200, "POST", l, key.Token, "", linear)
	dispatch := ea7Dispatch("first", true)
	node := map[string]string{"node_id": "summary"}
	releaseExec(t, db, "UPDATE gateway_binding_revisions SET is_default=false,status='disabled' WHERE binding_id=$1", draft.ID)
	f.want(409, "POST", wp+"/steps/1/dispatch", key.Token, "", dispatch)
	f.want(409, "POST", lp+"/dispatch", key.Token, "", node)
	f.releaseWant(409, "POST", "/admin/workflow-runs/"+wr.ID+"/approval", policyTestReviewer, map[string]int{"workflow_version": 7, "approval_version": 1})
	releaseExec(t, db, "UPDATE gateway_binding_revisions SET status='enabled' WHERE binding_id=$1", draft.ID)
	f.want(202, "POST", wp+"/steps/1/dispatch", key.Token, "", dispatch)
	f.want(200, "POST", lp+"/dispatch", key.Token, "", node)
	var tasks, slots int
	if err := db.QueryRow(`SELECT count(*) FROM gateway_run_binding_pins WHERE run_id IN ($1,$2)`, wr.ID, lr.ID).Scan(&slots); err != nil || slots != 5 {
		t.Fatal(slots, err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM gateway_execution_binding_pins b JOIN gateway_tasks t ON t.id=b.task_id WHERE b.binding_id=$1 AND cardinality(t.tools)=0`, summary.ID).Scan(&tasks); err != nil || tasks != 2 {
		t.Fatal(tasks, err)
	}
	releaseExec(t, db, "UPDATE gateway_consumers SET targets=ARRAY['alias-summary','alias-parent'] WHERE lineage_id=$1 AND project_id=$2", key.Key.LineageID, s.ProjectID)
	for _, path := range []string{wp, lp} {
		f.want(404, "GET", path, key.Token, "", nil)
	}
	releaseExec(t, db, "UPDATE gateway_consumers SET targets=ARRAY['alias-summary','alias-parent','alias-draft'] WHERE lineage_id=$1 AND project_id=$2", key.Key.LineageID, s.ProjectID)
	for _, path := range []string{wp, lp} {
		f.want(200, "GET", path, key.Token, "", nil)
	}
	for _, status := range []string{"disabled", "revoked"} {
		releaseExec(t, db, "UPDATE gateway_binding_revisions SET status=$2 WHERE binding_id=$1", summary.ID, status)
		reject()
		f.want(409, "POST", wp+"/steps/1/dispatch", key.Token, "", dispatch)
		f.want(409, "POST", lp+"/dispatch", key.Token, "", node)
		report := workflowReport{WorkflowVersion: 7, EventID: "event", TaskID: "task", AttemptID: "attempt", Outcome: "unknown"}
		f.want(409, "POST", wp+"/reports", key.Token, "", report)
		f.want(409, "POST", lp+"/reports", key.Token, "", map[string]string{"task_id": "task", "attempt_id": "attempt", "outcome": "unknown"})
		f.want(409, "POST", wp+"/steps/1/resume", key.Token, "", map[string]any{"input": "more", "idempotency_key": "resume"})
		for _, path := range []string{wp, lp} {
			f.want(409, "GET", path, key.Token, "", nil)
			f.want(409, "POST", path+"/cancel", key.Token, "", map[string]any{})
		}
	}
}

func TestCR32RunGroup(t *testing.T) {
	f, _, s, _ := invocationFixture(t)
	key := invocationKey(t, f, s)
	target := testdb.BindingTarget{WorkspaceID: s.WorkspaceID, ProjectID: s.ProjectID, LineageID: key.Key.LineageID, Alias: "direct"}
	approvedBinding(t, f.app, target)
	def := linearDefinition{Scope: s, ID: "handoff", Revision: 1, Published: 1, Graph: linearFixture(t).Graph}
	def.Graph.Nodes[1].Target = &WorkbenchTarget{"group", "local"}
	def.Graph.Nodes[3].Target = &WorkbenchTarget{"agent", "local"}
	releaseExec(t, f.app.db, `INSERT INTO gateway_linear_definitions VALUES($1,$2,'handoff',1,$3,'{}')`, s.WorkspaceID, s.ProjectID, reviewJSON(def))
	const path = "/projects/work/linear-runs"
	start := map[string]any{"definition_id": "handoff", "version": 1, "input": "demo", "idempotency_key": "group"}
	f.want(409, "POST", path, key.Token, "", start)
	target.Alias = "mixed"
	group := approvedBinding(t, f.app, target)
	run := unpack[linearRun](t, f.want(200, "POST", path, key.Token, "", start))
	f.want(200, "POST", path+"/"+run.ID+"/dispatch", key.Token, "", map[string]string{"node_id": "summary"})
	var ok bool
	if err := f.app.db.QueryRow(`SELECT binding_id=$2 AND d.candidate_ids=ARRAY['local']::text[]
 FROM gateway_run_binding_pins p JOIN gateway_dispatches d USING(task_id)
 WHERE p.run_id=$1 AND p.node_id='summary'`, run.ID, group.ID).Scan(&ok); err != nil || !ok {
		t.Fatal(ok, err)
	}
	f.want(200, "POST", path+"/"+run.ID+"/cancel", key.Token, "", map[string]any{})
}

func runPolicyFixture(t *testing.T) (fixture, Scope, issuedKey, startWorkflow, map[string]any) {
	t.Helper()
	f := newPostgresFixture(t).withReleaseAdmin(releaseTestAdmin(map[string][]RoleAssignment{policyTestAuthor: superadmin, policyTestReviewer: superadmin}))
	f.project("team", basicPolicy(), basicPolicy())
	s := invocationProject(t, f, "work")
	other := invocationProject(t, f, "other")
	db := f.app.db
	seedReleaseFixtureModel(t, db, s.WorkspaceID)
	for _, id := range []string{"parent", "summary", "draft"} {
		a := releaseFixtureAgent(id)
		if id == "parent" {
			a.ModelRequests = 3
		}
		a.Tools = []string{"records.read"}
		f.want(201, "POST", companyAgentCatalogPath, testAdmin, "", a)
		seedConsumerAgent(t, db, s, id)
	}
	publishResourceBindings(t, f, s, 0, aliasTestContract(), "alias-", "parent", "summary", "draft")
	key := invocationKey(t, f, s, other)
	start := ea7StartBody("workflow")
	start.ApproverID = policyTestReviewer
	start.ParentAgentID, start.SummaryAgentID, start.DraftAgentID = "parent", "summary", "draft"
	def := linearDefinition{Scope: s, ID: "handoff", Revision: 1, Published: 1, Graph: linearFixture(t).Graph}
	releaseExec(t, db, `INSERT INTO gateway_linear_definitions VALUES($1,$2,'handoff',1,$3,'{}')`, s.WorkspaceID, s.ProjectID, reviewJSON(def))
	linear := map[string]any{"definition_id": "handoff", "version": 1, "input": "demo", "idempotency_key": "linear"}

	return f, s, key, start, linear
}

func TestCR40RunDispatchPolicy(t *testing.T) {
	for _, policy := range []string{"require-online", "allow-queue"} {
		t.Run(policy, func(t *testing.T) {
			f, s, key, start, linear := runPolicyFixture(t)
			db := f.app.db
			for _, id := range []string{"parent", "summary", "draft"} {
				approvedBinding(t, f.app, testdb.BindingTarget{
					WorkspaceID: s.WorkspaceID, ProjectID: s.ProjectID, LineageID: key.Key.LineageID,
					Alias: "alias-" + id, Name: id, RequireOnline: policy == "require-online" && id == "summary",
				})
			}
			const w = "/projects/work/workflow-runs"
			const l = "/projects/work/linear-runs"
			releaseExec(t, db, `UPDATE gateway_projects SET policy=policy||'{"max_concurrency":1}'::jsonb WHERE id=$1`, s.ProjectID)
			if policy == "require-online" {
				checkFault(t, f.want(409, "POST", w, key.Token, "", start), "runtime_unavailable")
				checkFault(t, f.want(409, "POST", l, key.Token, "", linear), "runtime_unavailable")
				f = f.withResourceHosts(routeNodeDirect, []Scope{s}, "worker")
				f.base = f.start()
				registerRunWorker(t, f, s)
			}
			wr := unpack[workflowRun](t, f.want(201, "POST", w, key.Token, "", start))
			lr := unpack[linearRun](t, f.want(200, "POST", l, key.Token, "", linear))
			wp, lp := w+"/"+wr.ID, l+"/"+lr.ID
			dispatch := ea7Dispatch("first", true)
			node := map[string]string{"node_id": "summary"}

			if policy == "require-online" {
				releaseExec(t, db, `UPDATE gateway_nodes SET heartbeat_at=now()-interval '31 seconds' WHERE id='worker'`)
				checkFault(t, f.want(409, "POST", wp+"/steps/1/dispatch", key.Token, "", dispatch), "runtime_unavailable")
				checkFault(t, f.want(409, "POST", lp+"/dispatch", key.Token, "", node), "runtime_unavailable")
				return
			}
			first := unpack[workflowRun](t, f.want(202, "POST", wp+"/steps/1/dispatch", key.Token, "", dispatch))
			checkFault(t, f.want(409, "POST", lp+"/dispatch", key.Token, "", node), "runtime_unavailable")
			f.want(200, "POST", w, key.Token, "", start)
			replayed := unpack[workflowRun](t, f.want(202, "POST", wp+"/steps/1/dispatch", key.Token, "", dispatch))
			if replayed.Steps[0].TaskID != first.Steps[0].TaskID {
				t.Fatal("workflow replay replaced task")
			}
			checkRunQueueDeadline(t, f.app, first.Steps[0].TaskID)
			queued := unpack[linearRun](t, f.want(200, "POST", lp+"/dispatch", key.Token, "", node))
			f.want(200, "POST", l, key.Token, "", linear)
			again := unpack[linearRun](t, f.want(200, "POST", lp+"/dispatch", key.Token, "", node))
			if again.Steps[0].Task != queued.Steps[0].Task || !again.Deadline.Equal(*queued.Deadline) {
				t.Fatal("linear replay changed task or deadline")
			}
			checkRunQueueDeadline(t, f.app, queued.Steps[0].Task)
		})
	}
}

func registerRunWorker(t *testing.T, f fixture, s Scope) string {
	t.Helper()
	project := NodeProject{WorkspaceID: s.WorkspaceID, ProjectID: s.ProjectID}
	token := unpack[issuedKey](t, f.want(201, "POST", "/admin/nodes", testAdmin, "", crObject{
		"id": "worker", "name": "worker", "kind": "worker", "mode": "managed", "model_route": routeNodeDirect,
		"pool_id": "shared", "capacity": 1, "projects": []NodeProject{project},
	})).Token
	report := crObject{"kind": "worker", "model_route": routeNodeDirect, "capabilities": []string{"work"},
		"ready_models":                []ProjectReadyModels{{NodeProject: project, ModelIDs: []string{"assist"}}},
		"agent_resource_capabilities": resourceCapabilities(agentresources.MaxResolveBytes)}
	got, err := f.exchange("POST", "/nodes/worker/register", token, "", report, func(r *http.Request) { r.Header.Set(modelmeter.AccountingHeader, "1") })
	if err != nil || got.code != 200 {
		t.Fatalf("register: %d %v", got.code, err)
	}
	return token
}

func checkRunQueueDeadline(t *testing.T, g *Gateway, id string) {
	t.Helper()
	if err := g.evaluationTx(t.Context(), func(op *operation) error {
		var created time.Time
		if err := op.row("SELECT created_at FROM gateway_tasks WHERE id=$1", id).Scan(&created); err != nil {
			return err
		}
		deadline := created.Add(time.Duration(aliasTestContract().Timeout) * time.Second)
		for _, at := range []time.Time{deadline.Add(-time.Microsecond), deadline} {
			op.now = at
			if err := op.expire(); err != nil {
				return err
			}
			task, err := op.task(id)
			if err != nil {
				return err
			}
			if at.Before(deadline) && task.Status != "queued" || at.Equal(deadline) && (task.Status != "failed" || task.ReasonCode != "queue_timeout") {
				t.Errorf("unexpected queue status at %v: %s %s", at, task.Status, task.ReasonCode)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
