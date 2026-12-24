package main

import (
	"strings"
	"testing"

	corgi "github.com/whippet/corgi/sdks/go"
)

// pairedTask creates a task with an initial key and a supplement key.
func (f acc) pairedTask(alias, prefix string, w worker) string {
	f.t.Helper()
	task := f.send(alias, prefix+"-first", "")
	p, _ := w.request()
	w.emit(p, accInputRequired())
	f.do(accReq{method: "POST", path: "agents/" + alias + "/http/v1/message:send", body: accMessage(prefix+"-reply", accReply(task))}).json(f.t)
	p, _ = w.request()
	w.complete(p, accFullUsage())
	return task["id"].(string)
}

func (f acc) status(alias string) string {
	f.t.Helper()
	for _, item := range f.do(accReq{method: "GET", path: "agents"}).json(f.t)["items"].([]any) {
		if a := item.(map[string]any); a["alias"] == alias {
			return a["status"].(string)
		}
	}
	return "absent"
}

// stillClosed requires that only reading by task or message key works.
func (f acc) stillClosed(alias, taskID string) {
	f.t.Helper()
	base := "agents/" + alias + "/"
	for _, r := range []accReq{
		{method: "GET", path: base + ".well-known/agent-card.json"},
		{method: "GET", path: base + "http/v1/card"},
		{method: "POST", path: base + "http/v1/message:send", body: accMessage("closed", "")},
		{method: "POST", path: base + "http/v1/message:stream", body: accMessage("closed-stream", "")},
	} {
		// A refused stream may answer 200 with a single error event.
		res := f.do(r)
		if res.status == 200 && (!strings.Contains(string(res.body), `"error"`) || strings.Contains(string(res.body), `"task"`)) {
			f.t.Errorf("paused %s %s answered %s", r.method, r.path, res.body)
		}
	}
	if res := f.do(accReq{method: "GET", path: base + ".well-known/agent-card.json"}); res.status != 404 {
		f.t.Errorf("paused card: %d %s", res.status, res.body)
	}
	if n := f.count(`SELECT count(*) FROM scheduler_task_idempotency WHERE idempotency_key LIKE 'closed%'`); n != 0 {
		f.t.Errorf("a paused alias accepted %d new messages", n)
	}
}

func (f acc) recoverable(alias, taskID, prefix string) {
	f.t.Helper()
	for _, key := range []string{prefix + "-first", prefix + "-reply"} {
		if task := f.found(alias, key, taskID); task["artifacts"] != nil {
			f.t.Fatalf("a lookup returned artifacts: %v", task)
		}
	}
}

// usageAfterLookup is checked last, after the rules that existed before.
func (f acc) usageAfterLookup(alias, taskID, prefix string) {
	f.t.Helper()
	res := f.lookup(accReq{ext: accUsage}, alias, prefix+"-first")
	if res.echoes(accUsage) != 1 || res.echoes(accRecovery) != 1 {
		f.t.Fatalf("lookup with usage: %v %s", res.header, res.body)
	}
	f.wantUsage(f.get(alias, taskID, accUsage), accContent())
}

func TestAcceptanceRecoveryWhilePaused(t *testing.T) { // B1, B3, B4, B6
	cases := map[string]func(acc, string, string){
		"member disabled": func(f acc, node, _ string) {
			f.exec(`UPDATE catalog_upstream_agents SET enabled=false WHERE agent_id=$1`, node)
		},
		"group disabled": func(f acc, _, group string) {
			f.exec(`UPDATE catalog_agent_groups SET enabled=false WHERE group_id=$1`, group)
		},
		"mount revoked": nil,
	}
	for name, pause := range cases {
		t.Run(name, func(t *testing.T) {
			f := newAcc(t)
			alias, mounted, extra := "node", "", ""
			if pause == nil {
				mounted = f.resource("harness", "rules", rulesText)
				extra = "," + mounts(mounted)
			}
			node := f.agent(`{"alias":"node","name":"node","connectionMode":"outbound","role":"worker"` + extra + `}`)
			f.publish("upstreamAgent", node)
			w := f.connect(node, "worker")
			group := ""
			if name == "group disabled" {
				group, alias = f.group("team", node), "team"
			}
			id := f.pairedTask(alias, "k", w)
			if pause == nil {
				f.author.call("POST", mountProject+"/agent-resources/"+mounted+"/versions/1/revoke", `{"changeReasonCode":"leak","idempotencyKey":"r"}`, 200)
			} else {
				pause(f, node, group)
			}
			if got := f.status(alias); got != "paused" {
				t.Fatalf("directory status %s", got)
			}
			t.Run("still closed", func(t *testing.T) { // B4, B6
				g := acc{f.withT(t)}
				g.stillClosed(alias, id)
				agent := corgi.Agent{Alias: alias, CardURL: f.srv.URL + "/v1/projects/" + projectID + "/agents/" + alias + "/.well-known/agent-card.json"}
				if _, err := corgi.NewClient(f.srv.URL, f.apiKey).GetTaskByMessageID(t.Context(), agent, "k-first"); err == nil {
					t.Fatal("the existing method must still depend on the card")
				}
			})
			t.Run("lookup", func(t *testing.T) { // B1, B3
				g := acc{f.withT(t)}
				g.recoverable(alias, id, "k")
				g.unknown(accReq{}, alias, "never-sent")
				g.usageAfterLookup(alias, id, "k")
			})
		})
	}
}

func TestAcceptanceRecoveryTargetDisabled(t *testing.T) { // B1, B3
	f := newAcc(t)
	node, w := f.outbound("node", "worker")
	id := f.pairedTask("node", "k", w)
	review := f.author.call("POST", mountProject+"/reviews", `{"targetType":"upstreamAgent","targetId":"`+node+`","revision":1,"action":"disable","reason":"stop"}`, 201)
	f.reviewer.call("POST", mountProject+"/reviews/"+review["reviewId"].(string)+"/approve", `{"reason":"ok"}`, 200)
	f.stillClosed("node", id)
	f.recoverable("node", id, "k")
	// The target no longer resolves: never answer unknown.
	f.refused(accReq{}, "node", "never-sent", 403, 404)
	f.refused(accReq{}, "no-such-alias", "k-first", 403, 404)
	f.usageAfterLookup("node", id, "k")
}

func TestAcceptanceRecoveryAfterNewVersion(t *testing.T) { // B1, B2
	f := newAcc(t)
	node, w := f.outbound("node", "worker")
	up := newAccUpstream(t)
	remote := f.direct("remote", up)
	group := f.group("team", node)
	id := f.pairedTask("team", "k", w)
	republish := func(revision string, members ...string) {
		f.author.call("PUT", mountProject+"/groups/"+group, `{"expectedRevision":`+revision+`,"draft":{"alias":"team","name":"v","agentIds":["`+strings.Join(members, `","`)+`"]}}`, 200)
		live := f.author.call("GET", mountProject+"/groups/"+group, "", 200)["publishableRevision"].(float64)
		review := f.author.call("POST", mountProject+"/reviews", `{"targetType":"group","targetId":"`+group+`","revision":`+accNumber(live)+`,"action":"publish","reason":"go"}`, 201)
		f.reviewer.call("POST", mountProject+"/reviews/"+review["reviewId"].(string)+"/approve", `{"reason":"ok"}`, 200)
	}
	// The new version has a Direct member. The old task stays pinned to its own.
	republish("1", node, remote)
	f.recoverable("team", id, "k")
	f.refused(accReq{}, "team", "never-sent", 403)
	f.exec(`UPDATE catalog_upstream_agents SET enabled=false WHERE agent_id=$1`, remote)
	f.recoverable("team", id, "k")
	f.usageAfterLookup("team", id, "k")
}

func TestAcceptanceRecoveryDirectStaysRefused(t *testing.T) { // B2, B4
	f := newAcc(t)
	node, _ := f.outbound("node", "worker")
	up := newAccUpstream(t)
	remote := f.direct("remote", up)
	f.group("mixed", node, remote)
	up.answer("TASK_STATE_INPUT_REQUIRED")
	direct := f.send("remote", "d-first", "")
	mixed := f.send("mixed", "m-first", "")
	f.refused(accReq{}, "remote", "d-first", 403)
	f.refused(accReq{}, "mixed", "m-first", 403)

	f.exec(`UPDATE catalog_upstream_agents SET enabled=false WHERE agent_id=$1`, remote)
	before := up.calls()
	// Disabled members stay invisible to dispatch, reads, cancel and resume.
	f.refused(accReq{}, "remote", "d-first", 403)
	f.refused(accReq{}, "mixed", "m-first", 403)
	f.refused(accReq{}, "mixed", "never-sent", 403) // the published version has a Direct member
	id := direct["id"].(string)
	f.do(accReq{method: "GET", path: "agents/remote/http/v1/tasks/" + id})
	for _, r := range []accReq{
		{path: "agents/remote/http/v1/message:send", body: accMessage("d-reply", accReply(direct))},
		{path: "agents/remote/http/v1/message:send", body: accMessage("d-new", "")},
	} {
		r.method = "POST"
		if res := f.do(r); res.status == 200 {
			t.Errorf("a disabled Direct Agent accepted %s: %s", r.body, res.body)
		}
	}
	f.do(accReq{method: "POST", path: "agents/remote/http/v1/tasks/" + id + ":cancel", body: `{}`})
	f.do(accReq{method: "POST", path: "agents/mixed/http/v1/tasks/" + mixed["id"].(string) + ":cancel", body: `{}`})
	f.do(accReq{method: "POST", path: "agents/mixed/http/v1/message:send", body: accMessage("m-second", "")})
	if after := up.calls(); after != before {
		t.Fatalf("a disabled Direct Agent was called %d times", after-before)
	}
}

func TestAcceptanceRecoveryIsolation(t *testing.T) { // B5
	f := newAcc(t)
	node, w := f.outbound("node", "worker")
	id := f.pairedTask("node", "k", w)
	other := f.key("ac_other", "other-key")
	sibling := f.key("ac_client", "second-key")
	noRead := f.key("ac_client", "write-only")
	f.exec(`UPDATE identity_api_key_projects SET policy=jsonb_build_object('projectId',project_id,'enabled',true,'actions',jsonb_build_array('invoke','resume','discover','cancel'),'targets',jsonb_build_array()) WHERE key_id='write-only'`)
	res := f.do(accReq{method: "POST", path: "subprojects", body: `{"externalProjectId":"ext","name":"Child"}`, header: map[string]string{"Idempotency-Key": "child"}})
	if res.status != 201 {
		t.Fatalf("child: %d %s", res.status, res.body)
	}
	child := res.json201(t)["id"].(string)

	check := func() {
		t.Helper()
		f.unknown(accReq{key: other}, "node", "k-first")
		f.unknown(accReq{key: other}, "node", "k-reply")
		f.unknown(accReq{project: child}, "node", "k-first")
		for _, key := range []string{"k-first", "never-sent"} {
			f.refused(accReq{key: noRead}, "node", key, 403)
			f.refused(accReq{key: "gw_wrong"}, "node", key, 401, 403)
			f.refused(accReq{key: other, project: child}, "node", key, 401, 403)
		}
		f.found("node", "k-first", id)
		if r := f.lookup(accReq{key: sibling}, "node", "k-first"); r.header.Get("Corgi-Lookup") != "found" {
			t.Fatalf("another key of the same client: %d %s", r.status, r.body)
		}
	}
	check()
	f.exec(`UPDATE catalog_upstream_agents SET enabled=false WHERE agent_id=$1`, node)
	check()
	f.exec(`UPDATE identity_api_keys SET revoked_at=now() WHERE key_id='second-key'`)
	for _, key := range []string{"k-first", "never-sent"} {
		f.refused(accReq{key: sibling}, "node", key, 401, 403)
	}
}

// The lookup waits on a table lock while the key is revoked. The second
// authorization check must refuse the answer.
func TestAcceptanceRecoveryRevokedDuringLookup(t *testing.T) { // B5
	for name, c := range map[string]struct {
		key    string
		paused bool
	}{
		"found": {key: "k-first"}, "unknown": {key: "never-sent"},
		"paused-found": {"k-first", true}, "paused-unknown": {"never-sent", true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAcc(t)
			node, w := f.outbound("node", "worker")
			f.pairedTask("node", "k", w)
			if c.paused {
				f.exec(`UPDATE catalog_upstream_agents SET enabled=false WHERE agent_id=$1`, node)
			}
			res := f.lookupAcrossRevocation(c.key)
			if res.status == 200 || res.header.Get("Corgi-Lookup") != "" || strings.Contains(string(res.body), `"tasks"`) {
				t.Fatalf("after revocation: %d %s", res.status, res.body)
			}
		})
	}
}
