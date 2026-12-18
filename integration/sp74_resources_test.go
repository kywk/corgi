package integration

import (
	"strings"
	"testing"
)

func TestSP74ChildResources(t *testing.T) {
	f := newSPExecutionFixture(t)
	p := f.create(t, "resource-load")
	f.enable(t, p, "writer")
	id := f.send(t, p, sp6Pin(t, f, p), "resources")
	path := spRoot(p) + "/requirements/writer/tasks/" + id + "/resources"
	wantError(t, f.caller, 409, "resource_load_unverified", "GET", path, nil)
	node := f.workers[p.id]
	work := claimFixtureTask(t, node, spWorker(p), id)
	if work.PolicyResources == nil {
		t.Fatal("fixture did not report a load")
	}
	// The fixture loads a policy but has no consumer-visible Skill mounts.
	check := func() {
		got := readJSON[object](t, f.caller.want(t, 200, "GET", path, nil))
		spCheckFields(t, got, object{"skills": []any{}})
		if len(got) != 1 {
			t.Fatal("unexpected resource metadata")
		}
	}
	check()
	finishFixtureTask(t, node, spWorker(p), work, "succeeded")
	check()
	f.mutate(t, `UPDATE gateway_attempts SET agent_resource_load_receipt=jsonb_set(agent_resource_load_receipt,'{manifest_sha256}',to_jsonb($2::text)) WHERE id=$1`, work.AttemptID, strings.Repeat("0", 64))
	wantError(t, f.caller, 409, "resource_digest_mismatch", "GET", path, nil)
	f.mutate(t, `UPDATE gateway_attempts SET agent_resource_load_receipt=NULL WHERE id=$1`, work.AttemptID)
	wantError(t, f.caller, 409, "resource_load_unverified", "GET", path, nil)
}
