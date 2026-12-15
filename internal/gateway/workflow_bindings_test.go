package gateway

import (
	"testing"

	"github.com/whippet/corgi/internal/testdb"
)

func TestCR32RunBindings(t *testing.T) {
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
	start := ea7StartBody("workflow")
	start.ApproverID = policyTestReviewer
	start.ParentAgentID, start.SummaryAgentID, start.DraftAgentID = "parent", "summary", "draft"
	def := linearDefinition{Scope: s, ID: "handoff", Revision: 1, Published: 1, Graph: linearFixture(t).Graph}
	releaseExec(t, db, `INSERT INTO gateway_linear_definitions VALUES($1,$2,'handoff',1,$3,'{}')`, s.WorkspaceID, s.ProjectID, reviewJSON(def))
	linear := map[string]any{"definition_id": "handoff", "version": 1, "input": "demo", "idempotency_key": "linear"}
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
