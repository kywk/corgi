package integration

import (
	"os"
	"testing"
)

// This isolated regression drives the same consumer protocol as the deployment
// check. Its workers and directory are fixtures, so it cannot certify AC17.
func TestSubprojectLiveLifecycle(t *testing.T) {
	if os.Getenv("CORGI_TEST_LIVE_SDK") != "1" {
		t.Skip("set CORGI_TEST_LIVE_SDK=1 to run the lifecycle examples")
	}
	for _, lang := range []string{"go", "java", "node"} {
		t.Run(lang, func(t *testing.T) {
			f := newSPExecutionFixture(t)
			foreign := sp4Target(t, f).consumer
			external := "lifecycle-" + lang
			proxy := f.h.proxy
			send, next, done := startSPExample(t, lang, proxy.base, f.token, external, "SP5")
			p := f.child(next("SP5_CREATED", 1)[0])
			detail := readJSON[object](t, f.caller.want(t, 200, "GET", spDetail(p), nil))
			spCheckFields(t, detail, object{"externalProjectId": external, "parentProjectId": f.parent.id, "status": "PENDING_CONFIGURATION"})
			sp4Totals(t, f, 0, 0, 0, 0, 0)
			writer := func() availabilityAgent {
				return f.state(t, p, "PARTIALLY_AVAILABLE", 1, 1, "writer", "reviewer")["writer"]
			}
			sp4Price(t, f, 1000)
			f.enable(t, p, "writer")
			a := sp4Job{w: workspace, epoch: 1, price: 1000, pin: writer(), worker: f.workers[p.id]}
			send("ENABLED")
			a.id = next("SP5_A1", 1)[0]
			handshakes := proxy.count("/v1/handshake", 0)
			if handshakes == 0 {
				t.Fatal("missing SDK handshake")
			}
			a.run(t, f, p, "succeeded")
			sp4Totals(t, f, 1, 1, 0, 1, 1000)

			source, target := f.h.admin, f.h.admin
			source.actor, target.actor = "fixture-source", "fixture-target"
			sp5Transfer(t, f, p, source, target)
			send("MOVED")
			next("SP5_PENDING", 0)
			f.state(t, p, "PENDING_CONFIGURATION", 0, 0, "writer", "reviewer")
			expect(t, "only A1 sent", proxy.count(spRoot(p)+"/messages:send", 0), 1)
			path := p.httpPath("writer") + "/tasks/"
			foreign.want(t, 404, "GET", path+a.id, nil)
			target.want(t, 404, "GET", "/v1/admin/tasks/"+a.id, nil)
			wantError(t, f.caller, 409, "agent_not_configured", "POST", spRoot(p)+"/messages:send", spMessage(a.pin, "stale"))
			sp4Totals(t, f, 1, 1, 0, 1, 1000)

			sp4Price(t, f, 500)
			worker := sp4Publish(t, f, p, otherWorkspace)
			local := p
			local.workspace = otherWorkspace
			owner := &spExecutionFixture{db: f.db, caller: f.caller, owner: target}
			owner.configure(t, local, "writer", "writer", true)
			b := sp4Job{w: otherWorkspace, epoch: 2, price: 500, pin: writer(), worker: worker}
			send("RECONFIGURED")
			b.id = next("SP5_B2", 1)[0]
			b.run(t, f, p, "succeeded")
			beforeArchive := proxy.count("/v1/handshake", 0)
			sp5Archive(t, p, target)
			send("ARCHIVED")
			next("SP5_ARCHIVED", 0)
			for _, job := range []sp4Job{a, b} {
				expect(t, "archived history", proxy.count(path+job.id, 200), 1)
				var auditIDs string
				err := f.db.QueryRowContext(t.Context(), `SELECT string_agg(id::text, ',' ORDER BY id)
FROM gateway_audit WHERE workspace_id=$1 AND project_id=$2 AND task_id=$3 AND attempt_id<>''`, job.w, p.id, job.id).Scan(&auditIDs)
				if err != nil || auditIDs == "" {
					t.Fatalf("missing attempt audit for %s: %v", job.id, err)
				}
				t.Logf("epoch=%d task=%s attempt audit IDs=%s", job.epoch, job.id, auditIDs)
				job.cost(t, f, p)
				job.check(t, f, p, "succeeded")
				foreign.want(t, 404, "GET", path+job.id, nil)
			}
			access := projectPath(otherWorkspace, p.id) + "/subproject-access"
			page := readJSON[struct{ Grants []object }](t, target.want(t, 200, "GET", access, nil))
			expect(t, "creator grant", len(page.Grants), 1)
			g := page.Grants[0]
			spCheckFields(t, g, object{"sourceWorkspaceId": workspace, "accessClient": spSource, "derived": true})
			target.want(t, 200, "PATCH", access+"/"+g["grantId"].(string), spGrantChange(g, false, true, false, false))
			send("REVOKED")
			next("SP5_OK", 0)
			next("", 0)
			<-done
			for _, id := range []string{a.id, b.id} {
				expect(t, "revoked history", proxy.count(path+id, 404), 1)
			}
			// Node renews discovery on the same reference when the revision changes.
			expect(t, "history without additional handshake", proxy.count("/v1/handshake", 0), beforeArchive)
			t.Logf("handshakes before transfer=%d total=%d", handshakes, beforeArchive)
			expect(t, "exactly two SDK submissions", proxy.count(spRoot(p)+"/messages:send", 0), 2)
			sp4Totals(t, f, 2, 2, 0, 2, 1500)
		})
	}
}

func sp5Transfer(t *testing.T, f *spExecutionFixture, p project, source, target api) {
	t.Helper()
	path := projectPath(workspace, p.id) + "/transfers"
	current := readJSON[object](t, source.want(t, 200, "GET", path, nil))
	proposal := spControlCase{Headers: map[string]string{"Idempotency-Key": "move-" + p.id}, Body: object{
		"targetWorkspaceId": otherWorkspace, "epoch": current["epoch"], "revision": current["revision"], "reason": "handoff", "acceptImmediately": false,
	}}
	transfer := proposal.post(t, source, path, 200, "")
	expect(t, "request", transfer["status"], any("pending"))
	id := transfer["transferId"].(string)
	target.want(t, 200, "POST", "/v1/admin/workspaces/"+otherWorkspace+"/transfers/"+id+"/accept", object{
		"epoch": current["epoch"], "revision": current["revision"], "reason": "take ownership",
	})
	var count int
	err := f.db.QueryRowContext(t.Context(), `SELECT count(DISTINCT (workspace_id,action))
FROM gateway_audit WHERE project_id=$1 AND resource_id=$2 AND workspace_id IN ($3,$4)
AND ((actor_id=$5 AND action='subproject.transfer.request') OR (actor_id=$6 AND action='subproject.transfer.accept'))`,
		p.id, id, workspace, otherWorkspace, source.actor, target.actor).Scan(&count)
	if err != nil || count != 4 {
		t.Fatalf("transfer %s audit entries=%d: %v", id, count, err)
	}
	t.Logf("project=%s transfer=%s epoch=%v revision=%v", p.id, id, current["epoch"], current["revision"])
}

func sp5Archive(t *testing.T, p project, target api) {
	t.Helper()
	path := projectPath(otherWorkspace, p.id)
	current := readJSON[object](t, target.want(t, 200, "GET", path+"/transfers", nil))
	expect(t, "target epoch", current["epoch"], any(float64(2)))
	target.want(t, 200, "POST", path+"/subproject/archive", object{"revision": current["revision"], "reason": "closed"})
}
