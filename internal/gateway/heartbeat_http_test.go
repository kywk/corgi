package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type heartbeatResponse struct {
	tag  string
	data crObject
}

func heartbeatCall(t *testing.T, g *Gateway, key, path, body, tag string, want int) heartbeatResponse {
	t.Helper()
	method := "GET"
	if body != "" {
		method = "POST"
	}
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+key)
	r.Header.Set("Content-Type", "application/json")
	if tag != "" {
		r.Header.Set("If-None-Match", tag)
	}
	w := httptest.NewRecorder()
	g.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s expected %d, got %d", method, want, w.Code)
	}
	h := w.Header()
	got := heartbeatResponse{tag: h.Get("ETag")}
	if want < 400 {
		if _, err := http.ParseTime(h.Get("Date")); err != nil || h.Get("Cache-Control") != "private, no-cache" || (got.tag != "") != (method == "GET") {
			t.Fatal("invalid heartbeat headers")
		}
	}
	if want == 304 {
		if tag != got.tag || w.Body.Len() != 0 || h.Get("Content-Type") != "" {
			t.Fatal("invalid 304")
		}
		return got
	}
	var err error
	got.data, err = regObject(w.Body.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if want >= 400 && got.data["error"].(crObject)["traceId"] == nil {
		t.Fatal("missing problem")
	}
	return got
}

func TestCR40Heartbeat(t *testing.T) {
	g, key, other := pa21Fixture(t)
	releaseExec(t, g.db, `UPDATE gateway_consumers SET actions=array_append(actions,'requestAgent');
 UPDATE gateway_access_client_projects SET actions=array_append(actions,'requestAgent')`)
	m := crDeclaration("alpha", []any{crObject{"name": "reader"}, crObject{"name": "writer"}}, []any{})
	pa21Request(t, g, key, crReg, crWire(m), 201)
	hash := regString(m, "manifestHash")
	path := pa21Alpha + "?manifestHash=" + hash
	now := time.Now().UTC()
	g.clock = func() time.Time { return now }
	first := heartbeatCall(t, g, key, path, "", "", 200)
	if first.data["id"] != projectA || first.data["accessClient"] == nil || len(first.data) != 5 || len(array(first.data, "agents")) != 2 || array(first.data, "agents")[0].(crObject)["registration"] != "pending_review" {
		t.Fatal("invalid saved snapshot")
	}
	now = now.Add(10 * time.Second)
	heartbeatCall(t, g, key, path, "", first.tag, 304)
	now = now.Add(20 * time.Second)
	heartbeatCall(t, g, key, path, "", first.tag, 200)
	empty := heartbeatCall(t, g, key, pa21Alpha, "", first.tag, 200)
	if len(array(empty.data, "agents")) != 0 {
		t.Fatal("unbound publications leaked")
	}
	heartbeatCall(t, g, key, pa21Alpha+"?manifestHash=bad", "", first.tag, 400)
	heartbeatCall(t, g, key, "/v1/projects/"+projectB+"/availability?manifestHash="+hash, "", first.tag, 404)
	heartbeatCall(t, g, other, path, "", first.tag, 403)
	heartbeatCall(t, g, "invalid", path, "", first.tag, 401)
	releaseExec(t, g.db, `UPDATE gateway_consumers SET actions=array_append(actions,'discover') WHERE NOT 'discover'=ANY(actions);
 UPDATE gateway_access_client_projects SET actions=array_append(actions,'discover') WHERE NOT 'discover'=ANY(actions)`)
	heartbeatCall(t, g, other, path, "", first.tag, 404)
	heartbeatCall(t, g, other, pa21Alpha, "", empty.tag, 200)
	now = now.Add(89 * time.Second)
	heartbeatCall(t, g, key, pa21Alpha, "", empty.tag, 304)
	now = now.Add(time.Second)
	heartbeatCall(t, g, key, pa21Alpha, "", empty.tag, 200)
	releaseExec(t, g.db, `UPDATE gateway_access_client_projects SET actions='{invoke}'`)
	heartbeatCall(t, g, key, path, "", first.tag, 403)
}

func TestCR40Query(t *testing.T) {
	g, key := crFixture(t)
	m := crDeclaration("alpha", []any{crObject{"name": "reader"}}, []any{})
	d := without(array(m, "agents")[0].(crObject), "required")
	query := crObject{"manifestHash": m["manifestHash"], "agents": []any{crObject{"name": "unknown", "requirementHash": d["requirementHash"]}, d}}
	path := pa21Alpha + "/query"
	call := func(want int) []any {
		return array(heartbeatCall(t, g, key, path, crWire(query), `"ignored"`, want).data, "agents")
	}
	if call(200)[1].(crObject)["reason"] != "unassigned" {
		t.Fatal("unsaved")
	}
	pa21Request(t, g, key, crReg, crWire(m), 201)
	agents := call(200)
	x := agents[0].(crObject)
	if len(agents) != 2 || x["name"] != "unknown" || x["reason"] != "unassigned" || x["registration"] != nil || agents[1].(crObject)["registration"] != "pending_review" {
		t.Fatal("selector order or isolation")
	}
	query["includeDiscovered"] = true
	call(403)
	query["includeDiscovered"] = false
	d["bindingId"] = "bind_other"
	call(400)
	d["bindingRevision"] = 1
	if call(200)[1].(crObject)["reason"] != "unassigned" {
		t.Fatal("unknown pin revealed registration")
	}
	d["requirementHash"] = regDigest("other")
	if call(200)[1].(crObject)["reason"] != "unassigned" {
		t.Fatal("unknown pin")
	}
	query["alias"] = "x"
	call(400)
	releaseExec(t, g.db, `UPDATE gateway_consumers SET actions='{registerSkill}'`)
	call(403)
}

func TestCR40Evidence(t *testing.T) {
	op := operation{now: time.Now().UTC(), request: httptest.NewRequest("GET", pa21Alpha, nil)}
	status := op.initialAgentStatus("reader", "", nil, false, true)
	status["online"] = "online"
	status["onlineValidUntil"] = op.now.Add(12 * time.Second)
	snapshot := crObject{"agents": []crObject{status}}
	tag, _ := op.heartbeatETag(snapshot, "")
	op.request.Header.Set("If-None-Match", tag)
	check := func(want bool) {
		t.Helper()
		if _, ok := op.heartbeatETag(snapshot, ""); ok != want {
			t.Fatalf("expected match %v", want)
		}
	}
	op.now = op.now.Add(10 * time.Second)
	status["statusValidUntil"] = op.now.Add(90 * time.Second)
	check(true)
	op.actor.keyID = "different"
	check(false)
	op.actor.keyID = ""
	op.request.Header.Set("Corgi-Instance-Id", "other")
	check(false)
	op.request.Header.Del("Corgi-Instance-Id")
	status["ready"] = true
	check(false)
	status["ready"] = false
	status["onlineValidUntil"] = op.now.Add(3 * time.Second)
	check(false)
	status["onlineValidUntil"] = op.now.Add(2 * time.Second)
	op.now = op.now.Add(2 * time.Second)
	check(false)
}

func TestCR40PinnedQuery(t *testing.T) {
	f := newReviewFixture(t, false)
	items, _ := f.prepare()
	f.call("reviewer", f.path+"/decisions", f.batch("enable", items), 200)
	first := heartbeatCall(t, f.g, f.key, pa21Alpha, "", "", 200)
	agent := array(first.data, "agents")[0].(crObject)
	if agent["name"] != "read" || agent["bindingId"] == nil || agent["enabled"] != true {
		t.Fatal("missing approved binding")
	}
	m := crDeclaration("alpha", []any{crObject{"name": "read"}}, []any{})
	d := without(array(m, "agents")[0].(crObject), "required")
	d["bindingId"], d["bindingRevision"] = agent["bindingId"], agent["bindingRevision"]
	query := crObject{"manifestHash": m["manifestHash"], "agents": []any{d}}
	call := func() []any {
		return array(heartbeatCall(t, f.g, f.key, pa21Alpha+"/query", crWire(query), first.tag, 200).data, "agents")
	}
	if call()[0].(crObject)["bindingId"] != agent["bindingId"] {
		t.Fatal("pin missing")
	}
	d["bindingRevision"] = 99
	if x := call()[0].(crObject); x["reason"] != "unassigned" || x["registration"] != nil || x["bindingId"] != nil {
		t.Fatal("pin leak")
	}
	query["includeDiscovered"] = true
	query["agents"] = []any{crObject{"name": "unknown", "requirementHash": d["requirementHash"]}}
	if xs := call(); len(xs) != 2 || xs[1].(crObject)["name"] != "read" {
		t.Fatal("hybrid discovery")
	}
	releaseExec(t, f.g.db, `UPDATE gateway_access_client_projects SET targets='{x}'`)
	if xs := array(heartbeatCall(t, f.g, f.key, pa21Alpha, "", first.tag, 200).data, "agents"); len(xs) != 0 {
		t.Fatal("hidden binding")
	}
}
