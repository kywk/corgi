package integration

import (
	"net/http"
	"os"
	"sync"
	"testing"
	"time"
)

// The example process never receives the destination workspace or an
// administrator credential. Its sole connection outlives both handoffs.
func TestSubprojectLiveTransfer(t *testing.T) {
	if os.Getenv("CORGI_TEST_LIVE_SDK") != "1" {
		t.Skip("set CORGI_TEST_LIVE_SDK=1 to run the transfer examples")
	}
	for _, lang := range []string{"go", "java", "node"} {
		t.Run(lang, func(t *testing.T) {
			f := newSPExecutionFixture(t)
			other := sp4Target(t, f)
			external := "transfer-" + lang
			p := f.create(t, external)
			f.enable(t, p, "writer")
			proxy := f.h.proxy
			send, next, done := startSPExample(t, lang, proxy.base, f.token, external, "SP4")
			ids := next("SP4_A1", 2)
			expect(t, "original project", ids[0], p.id)
			f.finish(t, p, ids[1])
			source, target := f.h.admin, f.h.admin
			source.actor, target.actor = "fixture-source", "fixture-target"
			path := projectPath(workspace, p.id) + "/transfers"
			current := readJSON[object](t, source.want(t, 200, "GET", path, nil))
			proposal := spControlCase{Headers: map[string]string{"Idempotency-Key": "move-" + p.id}, Body: object{"targetWorkspaceId": otherWorkspace, "epoch": current["epoch"], "revision": current["revision"], "reason": "handoff", "acceptImmediately": false}}
			transfer := proposal.post(t, source, path, 200, "")
			expect(t, "request", transfer["status"], any("pending"))
			send("PENDING")
			next("SP4_PENDING", 0)
			// Hold an actual A1 heartbeat response until the transfer commits.
			// No response or validator is synthesized by the proxy.
			held, release := make(chan int, 1), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			defer unblock()
			proxy.mu.Lock()
			proxy.pauseReply = func(r *http.Response) {
				if r.Request.URL.Path == spRoot(p)+"/availability" {
					select {
					case held <- r.StatusCode:
					case <-release:
						return
					}
					<-release
				}
			}
			proxy.mu.Unlock()
			select {
			case status := <-held:
				if status != 200 && status != 304 {
					t.Fatalf("pending heartbeat HTTP %d", status)
				}
				t.Logf("delaying A1 heartbeat HTTP %d until B2", status)
			case <-done:
				t.Fatal("connection closed while pending")
			case <-time.After(15 * time.Second):
				t.Fatal("missing background heartbeat")
			}
			decision := object{"epoch": current["epoch"], "revision": current["revision"], "reason": "take ownership"}
			target.want(t, 200, "POST", "/v1/admin/workspaces/"+otherWorkspace+"/transfers/"+transfer["transferId"].(string)+"/accept", decision)
			proxy.mu.Lock()
			proxy.pauseReply = nil
			proxy.mu.Unlock()
			unblock()
			spCheckDenied(t, f.caller.want(t, 404, "GET", spRoot(other), nil))
			spCheckDenied(t, other.consumer.want(t, 404, "GET", spRoot(p), nil))
			for _, phase := range []struct {
				w, marker, result string
				epoch             int
			}{{otherWorkspace, "B2", "SP4_SENT", 2}, {workspace, "A3", "SP4_RETURN", 3}} {
				if phase.epoch == 3 {
					sp4Move(t, f, p, otherWorkspace, workspace)
				}
				send(phase.marker)
				next("SP4_"+phase.marker, 0)
				f.state(t, p, "PENDING_CONFIGURATION", 0, 0, "writer", "reviewer")
				worker := sp4Prepare(t, f, p, phase.w)
				send("ENABLE")
				task := next(phase.result, 1)[0]
				node := sp4Worker(p, phase.epoch)
				work := claimFixtureTask(t, worker, node, task)
				finishFixtureTask(t, worker, node, work, "succeeded")
				var count int
				err := f.db.QueryRowContext(t.Context(), `SELECT count(*) FROM gateway_tasks WHERE project_id=$1 AND workspace_id=$2 AND subproject_epoch=$3 AND source_workspace_id=$4 AND source_lineage_id=$5`, p.id, phase.w, phase.epoch, workspace, f.lineage).Scan(&count)
				if err != nil || count != 1 {
					t.Fatalf("%s task count %d: %v", phase.marker, count, err)
				}
				t.Logf("%s original connection, one task and receipt %s", phase.marker, task)
			}
			send("CLOSE")
			next("SP4_CLOSED", 0)
			next("", 0)
			<-done
			expect(t, "successful sends", proxy.count(spRoot(p)+"/messages:send", 200), 3)
		})
	}
}
