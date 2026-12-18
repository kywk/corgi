package integration

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"testing"
	"time"
)

func TestSP73ChildReceipt(t *testing.T) {
	f := newSPExecutionFixture(t)
	p := f.create(t, "execution-receipt")
	f.enable(t, p, "writer")
	id := f.send(t, p, sp6Pin(t, f, p), "receipt")
	path := spRoot(p) + "/requirements/writer/tasks/" + id
	node := f.workers[p.id]
	work := claimFixtureTask(t, node, spWorker(p), id)
	read := func() object { return readJSON[object](t, f.caller.want(t, 200, "GET", path, nil)) }
	if _, ok := read()["executionReceipt"]; ok {
		t.Fatal("claim alone produced a receipt")
	}
	finishFixtureTask(t, node, spWorker(p), work, "succeeded")
	r, ok := read()["executionReceipt"].(object)
	if !ok || len(r) != 8 {
		t.Fatalf("missing or malformed receipt: %v", r)
	}
	spCheckFields(t, r, object{"taskId": id, "attemptId": work.AttemptID, "leaseVersion": float64(work.LeaseVersion), "nodeId": spWorker(p), "resultDigest": fmt.Sprintf("%x", sha256.Sum256([]byte(`{"summary":"fixture result"}`)))})
	for _, key := range []string{"issuedAt", "expiresAt"} {
		if _, err := time.Parse(time.RFC3339, fmt.Sprint(r[key])); err != nil {
			t.Fatal(err)
		}
	}
	verify := path + "/receipt:verify"
	spCheckFields(t, readJSON[object](t, f.caller.want(t, 200, "POST", verify, r)), object{"valid": true})
	for field := range r {
		changed := maps.Clone(r)
		changed[field] = "forged"
		wantError(t, f.caller, 403, "receipt_invalid", "POST", verify, changed)
	}
}
