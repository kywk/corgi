package integration

import "testing"

// Only a change of owner and a fresh approval may separate the two batch
// confirmations. All grants and the source credential are issued over HTTP.
func TestSP4TransferAccessMatrix(t *testing.T) {
	f := newSPExecutionFixture(t)
	other := sp4Target(t, f)
	p := f.create(t, "batch-move")
	sibling := f.create(t, "stay")
	f.prepare(t, p, "writer")
	admin := f.h.admin
	restricted := admin.keyBody(t, "restricted", f.parent)
	gs := grants(f.parent.id)
	gs[0]["targets"] = []string{"reviewer"}
	restricted["grants"], restricted["accessClient"] = gs, spSource
	limited := f.caller
	limited.token = readJSON[consumerEventKey](t, admin.want(t, 201, "POST", workspaceKeys(workspace), restricted)).Token
	parent := f.parent
	parent.consumer = f.other
	f.h.assignDefault(t, parent, "writer")
	grant := spGrantChange(object{"revision": 1}, true, false, false, false)
	grant["sourceWorkspaceId"], grant["accessClient"] = workspace, "ac_audit"
	f.owner.want(t, 200, "POST", spGrantPath(p), grant)
	item := func(local project, revision int) []object {
		return []object{{"projectId": p.id, "revision": revision, "activate": true, "bindings": []object{f.proposal(t, local, "writer", "writer", true)}}}
	}
	old := item(p, 2)
	batch := spBatchPreview(t, f.owner, old)
	sp4Move(t, f, p, workspace, otherWorkspace)
	checkStale := func(code string) {
		_, rows := spBatchCall(t, f.owner, old, batch)
		if rows[0].Error == nil || rows[0].Error.Code != code {
			t.Fatalf("old confirmation expected %s, got %+v", code, rows[0])
		}
	}
	checkStale("project_inaccessible")
	peer := &spExecutionFixture{caller: f.other, parent: f.parent, db: f.db}
	peer.state(t, p, "PENDING_CONFIGURATION", 0, 0, "writer")
	target := admin
	target.actor = "fixture-target"
	worker := sp4Publish(t, f, p, otherWorkspace)
	local := p
	local.workspace = otherWorkspace
	fresh := item(local, 3)
	id, preview := spBatchIn(t, target, otherWorkspace, fresh, "")
	if preview[0].Result == nil {
		t.Fatal(preview[0].Error)
	}
	fresh[0]["previewHash"] = preview[0].Result.PreviewHash
	_, approved := spBatchIn(t, target, otherWorkspace, fresh, id)
	if approved[0].Result == nil || approved[0].Result.Activated == nil || !*approved[0].Result.Activated {
		t.Fatal("B2 batch not activated", approved[0].Error)
	}
	peer.state(t, p, "PENDING_CONFIGURATION", 0, 0, "writer")
	rotated := readJSON[consumerEventKey](t, admin.want(t, 201, "POST", workspaceKeys(workspace)+"/"+f.lineage+"/rotate", object{"revision": admin.revision(t, workspace), "overlapDays": 1}))
	f.caller.token = rotated.Token
	f.caller.want(t, 200, "GET", spDetail(sibling), nil)
	f.caller.want(t, 404, "GET", spRoot(other), nil)
	pin := f.state(t, p, "PARTIALLY_AVAILABLE", 1, 1, "writer", "reviewer")["writer"]
	for i, a := range []api{limited, peer.caller, other.consumer} {
		before := sp4Effects(t, f)
		r, err := a.request(t.Context(), "POST", spRoot(p)+"/messages:send", spMessage(pin, "borrow"))
		if err != nil {
			t.Fatal(err)
		}
		spCheckDenied(t, r)
		expect(t, "no side effects", sp4Effects(t, f), before)
		t.Logf("restricted, independent, foreign case %d HTTP %d", i, r.status)
	}
	task := f.send(t, p, pin, "after-rotation")
	node := sp4Worker(p, 2)
	finishFixtureTask(t, worker, node, claimFixtureTask(t, worker, node, task), "succeeded")
	sp4Move(t, f, p, otherWorkspace, workspace)
	checkStale("revision_conflict")
	f.state(t, p, "PENDING_CONFIGURATION", 0, 0, "writer", "reviewer")
}
