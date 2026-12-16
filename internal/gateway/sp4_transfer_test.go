package gateway

import (
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestSP4TransferAC14Consent(t *testing.T) {
	f := newSP4Fixture(t)
	c := f.proposal("source", "team", "dest", "invalid", true)
	f.call(c, 403, 404)
	c.body["acceptImmediately"] = false
	c.key = ""
	f.call(c, 400)
	c.actor, c.key = "reader", "reader"
	f.call(c, 403, 404)
	f.call(sp4Call{actor: "target", path: f.project("team") + "/transfers"}, 404)
	f.call(sp4Call{actor: "source", path: sp4W + "dest/transfers"}, 404)
	f.call(sp4Call{actor: "reader", path: sp4W + "dest/transfers"}, 403, 404)
	for _, tc := range []struct{ action, status string }{{"reject", "rejected"}, {"cancel", "cancelled"}, {"accept", "accepted"}} {
		v := f.pending(tc.action)
		wrong := sp4Decision(v, tc.action)
		if wrong.actor == "source" {
			wrong.actor = "target"
		} else {
			wrong.actor = "source"
		}
		f.call(wrong, 404)
		out := f.decide(v, tc.action, tc.status)
		f.listed("target", "dest", out)
		// A different reason or actor must not turn into a successful replay.
		changed := sp4Decision(v, tc.action)
		changed.body["reason"] = "changed"
		f.call(changed, 409)
		changed = sp4Decision(v, tc.action)
		changed.actor = "dual"
		f.call(changed, 409)
		for _, action := range []string{"accept", "reject", "cancel"} {
			if action != tc.action {
				f.call(sp4Decision(v, action), 409)
			}
		}
		actor := "target"
		if tc.action == "cancel" {
			actor = "source"
		}
		const audit = `SELECT count(*) FROM gateway_audit a WHERE outcome='ok' AND actor_id=$1
 AND strpos(reason,$2)>0 AND project_id=$3 AND workspace_id=$4 AND resource_id=$5`
		for _, w := range []string{"team", "dest"} {
			f.count(1, audit, "source", v["reason"], f.child, w, v["transferId"])
			f.count(1, audit, actor, out["decisionReason"], f.child, w, v["transferId"])
		}
		if tc.action == "accept" {
			f.epoch("dest", 2)
		} else {
			f.epoch("team", 1)
			f.count(1, "SELECT count(*) FROM gateway_subproject_access WHERE project_id=$1 AND can_rename AND can_archive AND revision=1", f.child)
		}
	}
}

func TestSP4TransferAC14Revocation(t *testing.T) {
	f := newSP4Fixture(t)
	v := f.pending("revoke")
	for _, id := range []string{"source-team", "target-dest"} {
		releaseExec(t, f.g.db, "UPDATE gateway_role_assignments SET revoked_at=now(),revision=revision+1 WHERE id=$1", id)
		sp4Check(t, f.run(f.second, sp4Decision(v, "accept")), 403, 404)
		f.epoch("team", 1)
		f.listed("dual", "dest", v)
		releaseExec(t, f.g.db, "UPDATE gateway_role_assignments SET revoked_at=NULL,revision=revision+1 WHERE id=$1", id)
	}
	f.decide(v, "accept", "accepted")
	f.epoch("dest", 2)
}

func TestSP4TransferAC14Conflict(t *testing.T) {
	f := newSP4Fixture(t)
	c := f.proposal("source", "team", "dest", "stale", false)
	v := f.pending("pending")
	conflict := func(c sp4Call) {
		t.Helper()
		if f.call(c, 409)["error"].(crObject)["code"] != "revision_conflict" {
			t.Fatal("wrong conflict code")
		}
		f.epoch("team", 1)
	}
	for _, field := range []string{"epoch", "revision"} {
		bad := sp4Decision(v, "accept")
		bad.body[field] = v[field].(float64) + 1
		conflict(bad)
	}
	// Change the persisted revision, keeping the original decision payload intact.
	releaseExec(t, f.g.db, "UPDATE gateway_subprojects SET revision=revision+1 WHERE project_id=$1", f.child)
	conflict(sp4Decision(v, "accept"))
	conflict(c)
}

func TestSP4TransferAC14SlugRollback(t *testing.T) {
	f := newSP4Fixture(t)
	v := f.pending("collision")
	releaseExec(t, f.g.db, `INSERT INTO gateway_projects(workspace_id,id,slug,name,background,policy,policy_version,limits)
 SELECT 'dest',$1,slug,'private-target','','{}',1,limits FROM gateway_projects WHERE workspace_id='team' AND id=$2`, projectD, f.child)
	f.call(sp4Decision(v, "accept"), 409)
	f.epoch("team", 1)
	f.listed("target", "dest", v)
	f.count(0, "SELECT count(*) FROM gateway_projects WHERE workspace_id='dest' AND id=$1", f.child)
	f.count(1, "SELECT count(*) FROM gateway_subproject_access WHERE project_id=$1 AND can_rename AND can_archive AND revision=1", f.child)
	f.count(1, "SELECT count(*) FROM gateway_publications WHERE project_id=$1 AND alias='direct' AND enabled", f.child)
	f.count(0, "SELECT count(*) FROM gateway_audit WHERE outcome='ok' AND actor_id='target' AND reason LIKE '%accept-review%'")
	releaseExec(t, f.g.db, "UPDATE gateway_projects SET slug='available' WHERE workspace_id='dest' AND id=$1", projectD)
	f.decide(v, "accept", "accepted")
	f.epoch("dest", 2)
}

func TestSP4TransferAC14Race(t *testing.T) {
	for _, action := range []string{"reject", "cancel", "archive"} {
		t.Run(action, func(t *testing.T) {
			f := newSP4Fixture(t)
			v := f.pending("race")
			rival := sp4Decision(v, action)
			if action == "archive" {
				rival = sp4Call{actor: "owner", path: "/v1/projects/" + f.parent + "/subprojects/" + f.child + "/archive", body: crObject{"revision": v["revision"], "reason": "archive"}}
			}
			start := make(chan struct{})
			done := make(chan *httptest.ResponseRecorder, 1)
			go func() { <-start; done <- f.run(f.second, rival) }()
			close(start)
			a := f.run(f.g, sp4Decision(v, "accept"))
			b := <-done
			if (a.Code == 200) == (b.Code == 200) {
				t.Fatalf("accept=%d %s=%d", a.Code, action, b.Code)
			}
			if a.Code == 200 {
				sp4Check(t, a, 200)
				if action == "archive" {
					sp4Check(t, b, 403, 404, 409)
				} else {
					sp4Check(t, b, 409)
				}
				f.epoch("dest", 2)
				f.count(0, "SELECT count(*) FROM gateway_subprojects WHERE project_id=$1 AND archived_at IS NOT NULL", f.child)
			} else {
				sp4Check(t, a, 409)
				sp4Check(t, b, 200)
				f.epoch("team", 1)
				if action == "archive" {
					f.count(1, "SELECT count(*) FROM gateway_subprojects WHERE project_id=$1 AND archived_at IS NOT NULL", f.child)
					f.call(sp4Decision(v, "accept"), 409)
				}
			}
			rows := array(f.call(sp4Call{actor: "target", path: sp4W + "dest/transfers"}, 200), "transfers")
			if len(rows) != 1 || rows[0].(crObject)["transferId"] != v["transferId"] {
				t.Fatal("lost transfer")
			}
			status := "accepted"
			if b.Code == 200 {
				status = map[string]string{"reject": "rejected", "cancel": "cancelled", "archive": "cancelled"}[action]
			}
			if rows[0].(crObject)["status"] != status {
				t.Fatal("unexpected final status", rows)
			}
		})
	}
}

func TestSP4TransferAC14Immediate(t *testing.T) {
	f := newSP4Fixture(t)
	c := f.proposal("dual", "team", "dest", "immediate", true)
	v := f.call(c, 200)
	if v["status"] != "accepted" || v["projectId"] != f.child || v["epoch"] != c.body["epoch"] || v["revision"] != c.body["revision"] || !reflect.DeepEqual(v, sp4Check(t, f.run(f.second, c), 200)) {
		t.Fatal("immediate acceptance or replay failed")
	}
	f.listed("target", "dest", v)
	f.epoch("dest", 2)
}
