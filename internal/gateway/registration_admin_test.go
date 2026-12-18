package gateway

import (
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const crAdmin = "/v1/admin/workspaces/one/projects/" + projectA

type reviewFixture struct {
	t                 *testing.T
	g                 *Gateway
	sessions          map[string]string
	path, client, key string
}

func newReviewFixture(t *testing.T, resources bool) *reviewFixture {
	return newVersionedReviewFixture(t, resources, "")
}

func newVersionedReviewFixture(t *testing.T, resources bool, version string) *reviewFixture {
	g, key, _ := pa21Fixture(t)
	g.ldap = &ldapLogin{issuer: "fixture", configID: "registration"}
	f := &reviewFixture{t: t, g: g, key: key, sessions: map[string]string{}}
	for _, id := range []string{"reviewer", "other", "manager"} {
		role := workbenchWorkspaceAdmin
		if id == "manager" {
			role = workbenchWorkspaceManager
		}
		f.sessions[id] = rand.Text()
		releaseExec(t, g.db, `INSERT INTO gateway_admin_actors(id,issuer,subject) VALUES($1,'fixture',$1)`, id)
		releaseExec(t, g.db, `INSERT INTO gateway_sessions(token_hash,expires_at,source,actor_id,ldap_config_id) VALUES($1,now()+interval '1 hour','ldap',$2,'registration')`, tokenHash(f.sessions[id]), id)
		releaseExec(t, g.db, `INSERT INTO gateway_role_assignments(id,role,actor_id,workspace_id) VALUES($1,$2,$1,'one')`, id, role)
	}
	releaseExec(t, g.db, `UPDATE gateway_projects SET policy='{"capabilities":["work"],"model_ids":["assist"]}';
 UPDATE gateway_consumers SET actions=actions||'{requestAgent,registerSkill}'::text[];
 UPDATE gateway_access_client_projects SET actions=actions||'{requestAgent,registerSkill}'::text[]`)
	a := crObject{"name": "read"}
	r := []any{}
	if resources {
		a["requiredSkills"] = []any{"erp.check"}
		r = append(r, crObject{"kind": "skill", "name": "erp.check", "content": "check"})
	}
	if version != "" {
		r[0].(crObject)["version"] = version
	}
	m := crDeclaration("alpha", []any{a}, r)
	v := pa21Request(t, g, key, crReg, crWire(m), 201)
	f.path = crAdmin + "/registrations/" + regString(v, "registrationId")
	f.client = regString(f.call("reviewer", f.path, nil, 200), "accessClient")
	return f
}
func (f *reviewFixture) call(actor, path string, body crObject, want int) crObject {
	f.t.Helper()
	method := "GET"
	if body != nil {
		method = "POST"
	}
	r := httptest.NewRequest(method, path, strings.NewReader(crWire(body)))
	r.Header.Set("Content-Type", "application/json")
	r.AddCookie(&http.Cookie{Name: adminCookie, Value: f.sessions[actor]})
	w := httptest.NewRecorder()
	f.g.mux.ServeHTTP(w, r)
	var out crObject
	if json.Unmarshal(w.Body.Bytes(), &out) != nil || w.Code != want {
		f.t.Fatalf("%s %s got %d want %d %s", method, path, w.Code, want, w.Body.String())
	}
	if want < 300 {
		kind := "Review"
		switch {
		case strings.HasSuffix(path, "/decisions"):
			kind = "Registration"
		case strings.HasSuffix(path, "/preview"):
			kind = "Candidates"
		case strings.Contains(path, "/trials/") || strings.HasSuffix(path, "/test"):
			kind = "Evidence"
		case strings.HasSuffix(path, "/actions"):
			kind = "Effect"
		case strings.HasSuffix(path, "/export"):
			kind = "ExportResult"
		case strings.Contains(path, "registrations?"):
			kind = "Queue"
		}
		schemas, err := registrationSchemas()
		if err != nil {
			f.t.Fatal(err)
		}
		if err := schemas[kind].Validate(out); err != nil {
			f.t.Fatal(err)
		}
	}
	return out
}
func (f *reviewFixture) batch(op string, items []any) crObject {
	return crObject{"operationId": op, "items": items}
}
func (f *reviewFixture) prepare() ([]any, string) {
	f.t.Helper()
	views := array(f.call("reviewer", f.path, nil, 200), "items")
	review, preview := []any{}, []any{}
	for _, raw := range views {
		v := raw.(crObject)
		id := v["itemId"]
		s := crObject{"itemId": id, "expectedRevision": 1, "reason": "review", "action": "review"}
		if v["kind"] == "namespace" {
			s["action"] = "assign_namespace"
			s["ownerId"] = "reviewer"
			s["submitters"] = []string{f.client}
		} else {
			preview = append(preview, crObject{"itemId": id, "expectedRevision": 2})
		}
		review = append(review, s)
	}
	f.call("manager", f.path+"/decisions", f.batch("review"+f.path[len(f.path)-8:], review), 403)
	f.call("reviewer", f.path+"/decisions", f.batch("review"+f.path[len(f.path)-8:], review), 200)
	f.call("reviewer", f.path+"/decisions", f.batch("review"+f.path[len(f.path)-8:], review), 200)
	f.call("reviewer", f.path+"/decisions", f.batch("review"+f.path[len(f.path)-8:], review[:0]), 400)
	v := f.call("manager", f.path+"/preview", crObject{"items": preview}, 200)
	selected := []any{}
	for _, raw := range array(v, "candidates") {
		s := raw.(crObject)
		if s["candidateId"] == "group:team" || strings.HasPrefix(regString(s, "candidateId"), "res_") {
			selected = append(selected, without(s, "missing", "permissions"))
		}
	}
	if len(selected) != len(preview) {
		f.t.Fatal(v)
	}
	req := f.batch("test"+f.path[len(f.path)-8:], selected)
	req["policyRevision"] = 2
	f.call("manager", f.path+"/test", req, 409)
	req["policyRevision"] = 1
	trial := f.call("manager", f.path+"/test", req, 202)
	f.call("reviewer", f.path+"/trials/"+regString(trial, "trialId"), nil, 200)
	f.call("reviewer", f.path+"/trials/unknown", nil, 404)
	ev := regString(trial, "evidenceId")
	if ev == "" {
		f.t.Fatal(trial)
	}
	for _, raw := range selected {
		s := raw.(crObject)
		s["expectedRevision"] = 3
		s["action"] = "approve_and_enable"
		s["reason"] = "verified"
		s["evidenceId"] = ev
	}
	return selected, ev
}
func TestCR31Lifecycle(t *testing.T) {
	f := newReviewFixture(t, true)
	f.call("manager", crAdmin+"/registrations?kind=agent&limit=1", nil, 200)
	if strings.Contains(crWire(f.call("manager", f.path, nil, 200)), `"content":`) {
		t.Fatal("body leak")
	}
	f.call("reviewer", strings.Replace(f.path, projectA, projectB, 1), nil, 404)
	items, ev := f.prepare()
	result := f.call("reviewer", f.path+"/decisions", f.batch("approve", items), 200)
	var pin crObject
	var resource string
	for _, raw := range array(result, "items") {
		v := raw.(crObject)
		if v["status"] != "enabled" {
			t.Fatal(result)
		}
		if v["kind"] == "agent" {
			pin = crObject{"bindingId": v["bindingId"], "bindingRevision": v["bindingRevision"]}
		} else {
			resource = regString(v, "suggestion")
		}
	}
	path := crAdmin + "/access-clients/" + f.client + "/export"
	body := crObject{"bindings": []crObject{pin}, "operationId": "export"}
	exported := f.call("reviewer", path, body, 200)
	if exported["skills"] != nil {
		t.Fatal("consumer body leak")
	}
	body["mode"] = "development"
	f.call("reviewer", path, body, 409)
	body["operationId"] = "dev"
	if len(array(f.call("reviewer", path, body, 200), "skills")) != 1 {
		t.Fatal("development export")
	}
	binding := crAdmin + "/bindings/" + regString(pin, "bindingId") + "/actions"
	action := func(path, verb, op string, status int) crObject {
		req := crObject{"operationId": op, "expectedRevision": 1, "action": verb, "reason": "maintenance"}
		if verb == "enable" {
			req["evidenceId"] = ev
		}
		return f.call("other", path, req, status)
	}
	action(binding, "disable", "disable", 200)
	releaseExec(t, f.g.db, "UPDATE gateway_role_assignments SET revoked_at=now() WHERE actor_id='reviewer'")
	action(binding, "enable", "denied", 403)
	releaseExec(t, f.g.db, "INSERT INTO gateway_role_assignments(id,role,actor_id,workspace_id) VALUES('again','workspace admin','reviewer','one')")
	action(binding, "enable", "enable", 200)
	rpath := crAdmin + "/resources/" + resource + "/actions"
	action(rpath, "disable", "pause", 200)
	action(rpath, "enable", "restore", 200)
	v := action(rpath, "revoke", "stop", 200)
	if len(array(v["impact"].(crObject), "bindings")) != 1 {
		t.Fatal(v)
	}
	action(rpath, "enable", "invalid", 409)
	action(binding, "retire", "retire", 200)
	action(binding, "revoke", "revoke", 200)
	action(binding, "enable", "invalid", 409)
}

func TestCR31DualReview(t *testing.T) {
	f := newReviewFixture(t, false)
	releaseExec(t, f.g.db, "INSERT INTO gateway_release_governance(workspace_id,project_id,enabled) VALUES('one',$1,true)", projectA)
	items, ev := f.prepare()
	s := items[0].(crObject)
	s["action"] = "approve"
	submit := func(actor, id string, status int) crObject {
		result := f.call(actor, f.path+"/decisions", f.batch(id, items), status)
		if status != 200 {
			return nil
		}
		return array(result, "items")[0].(crObject)
	}
	v := submit("reviewer", "first", 200)
	if v["status"] != "testing" || v["bindingId"] != nil {
		t.Fatal(v)
	}
	s["expectedRevision"] = v["revision"]
	submit("reviewer", "again", 403)
	s["dispatchPolicy"] = "allow-queue"
	submit("other", "expanded", 409)
	s["dispatchPolicy"] = "require-online"
	v = submit("other", "second", 200)
	if v["status"] != "approved" {
		t.Fatal(v)
	}
	f.call("other", crAdmin+"/bindings/"+regString(v, "bindingId")+"/actions", crObject{"operationId": "enable", "expectedRevision": 1, "action": "enable", "reason": "checked", "evidenceId": ev}, 200)
}
func TestCR31DispatchPolicy(t *testing.T) {
	f := newReviewFixture(t, false)
	items, ev := f.prepare()
	s := items[0].(crObject)
	submit := func(id string, status int) crObject {
		return f.call("reviewer", f.path+"/decisions", f.batch(id, items), status)
	}
	s["dispatchPolicy"] = "unknown"
	submit("invalid", 400)
	s["dispatchPolicy"] = "allow-queue"
	s["action"] = "reject"
	submit("reject", 400)
	s["action"] = "approve_and_enable"
	v := array(submit("queue", 200), "items")[0].(crObject)
	var ok bool
	err := f.g.db.QueryRow(`SELECT b.dispatch_policy='allow-queue'
 AND b.policy_snapshot->>'dispatchPolicy'=b.dispatch_policy
 AND b.candidate_hash=d.outcome->>'hash'
 AND b.candidate_hash<>t.snapshots->d.item_id->>'hash'
 FROM gateway_binding_revisions b JOIN gateway_registration_decisions d
 ON d.outcome->>'bindingId'=b.binding_id AND d.action='approve'
 JOIN gateway_registration_trials t ON t.evidence_id=$2
 WHERE b.binding_id=$1 AND b.status='enabled'`, v["bindingId"], ev).Scan(&ok)
	if err != nil || !ok {
		t.Fatal("dispatch policy or hash mismatch", err)
	}
	path := crAdmin + "/bindings/" + regString(v, "bindingId") + "/actions"
	for _, action := range []string{"disable", "enable"} {
		body := crObject{"operationId": action, "expectedRevision": 1, "action": action, "reason": "checked"}
		if action == "enable" {
			body["evidenceId"] = ev
		}
		f.call("other", path, body, 200)
	}
	for _, raw := range array(f.call("other", f.path, nil, 200), "history") {
		event := raw.(crObject)
		if event["action"] == "approve" && event["dispatchPolicy"] == "allow-queue" {
			return
		}
	}
	t.Fatal("missing dispatch policy in review history")
}

func TestCR31RejectionAndScope(t *testing.T) {
	f := newReviewFixture(t, false)
	keyCall(t, f.g, "alice", "GET", f.path, "", 403)
	pa21Request(t, f.g, f.key, f.path, "", 401)
	item := array(f.call("reviewer", f.path, nil, 200), "items")[0].(crObject)
	s := crObject{"itemId": item["itemId"], "expectedRevision": 1, "action": "reject", "reason": "not applicable"}
	f.call("reviewer", f.path+"/decisions", f.batch("invalid", []any{s}), 409)
	for i, action := range []string{"review", "reject", "reopen"} {
		s["action"] = action
		s["expectedRevision"] = i + 1
		f.call("reviewer", f.path+"/decisions", f.batch(action, []any{s}), 200)
		if action == "reject" {
			m := crDeclaration("alpha", []any{crObject{"name": "read"}}, []any{})
			if array(pa21Request(t, f.g, f.key, crReg, crWire(m), 200), "items")[0].(crObject)["status"] != "rejected" {
				t.Fatal("reopened on retry")
			}
		}
	}
}
func TestCR31StaleAndPartial(t *testing.T) {
	f := newReviewFixture(t, true)
	items, _ := f.prepare()
	for _, raw := range items {
		s := raw.(crObject)
		if s["candidateId"] == "group:team" {
			s["expectedRevision"] = 1
		}
	}
	result := f.call("reviewer", f.path+"/decisions", f.batch("partial", items), 200)
	views := array(result, "items")
	if len(views) != 2 || views[0].(crObject)["status"] != "enabled" || views[1].(crObject)["error"] == nil {
		t.Fatal(views)
	}
	releaseExec(t, f.g.db, "UPDATE gateway_projects SET policy_version=policy_version+1")
	for _, raw := range items {
		s := raw.(crObject)
		if s["candidateId"] == "group:team" {
			s["expectedRevision"] = 3
			f.call("reviewer", f.path+"/decisions", f.batch("stale", []any{s}), 409)
		}
	}
}
func TestCR31Derive(t *testing.T) {
	f := newReviewFixture(t, true)
	items, _ := f.prepare()
	for _, raw := range items {
		s := raw.(crObject)
		s["action"] = "derive"
		delete(s, "evidenceId")
	}
	v := f.call("reviewer", f.path+"/decisions", f.batch("derive", items), 200)
	for _, raw := range array(v, "items") {
		i := raw.(crObject)
		if i["error"] != nil {
			t.Fatal(v)
		}
		if i["kind"] == "skill" && i["status"] != "changes_requested" {
			t.Fatal(i)
		}
		if i["kind"] == "agent" {
			s := crObject{"itemId": i["itemId"], "expectedRevision": 4, "candidateId": "group:team", "candidateRevision": 1}
			req := f.batch("retest", []any{s})
			req["policyRevision"] = 1
			f.call("reviewer", f.path+"/test", req, 409)
		}
	}
}

func TestCR31ExplicitDerivative(t *testing.T) {
	f := newReviewFixture(t, true)
	items, _ := f.prepare()
	var managed string
	for _, raw := range items {
		s := raw.(crObject)
		if !strings.HasPrefix(regString(s, "candidateId"), "res_") {
			continue
		}
		s["action"] = "derive"
		delete(s, "evidenceId")
		v := f.call("reviewer", f.path+"/decisions", f.batch("derive", []any{s}), 200)
		managed = regString(array(v, "items")[0].(crObject), "suggestion")
	}
	tx, now, err := f.g.transaction(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	op := operation{ctx: t.Context(), tx: tx, gateway: f.g, now: now}
	op.actor.WorkspaceID = "one"
	op.actor.ProjectID = projectA
	op.actor.accessClientID = f.client
	op.actor.Actor = Actor{Kind: "human", ID: "other"}
	r := storedAgentResource{AgentResource: AgentResource{ResourceID: managed, ProjectID: projectA, Kind: "skill"}, workspaceID: "one", draftVersion: 1}
	d, err := op.openAgentResourceDraft(r, false)
	if err != nil || !d.ReviewRequired {
		t.Fatal(err)
	}
	settings := d.Settings
	settings.TextBody = "managed instructions"
	d.replaceSettings(settings, "registration", now)
	if _, err := op.commitAgentResourceVersion(r, d, nil); err != nil {
		t.Fatal(err)
	}
	k := resourceKey{"skill", "erp.check"}
	pin, err := op.grantedResource(k, nil)
	if err != nil || pin.Status == "enabled" {
		t.Fatal("floating reference accepted derivative", err)
	}
	pin, err = op.grantedResource(k, crObject{"revision": 2})
	if err != nil || pin.Status != "enabled" {
		t.Fatal("explicit reference failed", err)
	}
}
func TestCR31SelfReview(t *testing.T) {
	f := newReviewFixture(t, false)
	items, _ := f.prepare()
	s := items[0].(crObject)
	s["action"] = "derive"
	delete(s, "evidenceId")
	f.call("reviewer", f.path+"/decisions", f.batch("derive", items), 200)
	s["expectedRevision"] = 4
	req := f.batch("retest", []any{without(s, "action", "reason")})
	req["policyRevision"] = 1
	v := f.call("reviewer", f.path+"/test", req, 202)
	s["action"] = "approve"
	s["evidenceId"] = v["evidenceId"]
	s["expectedRevision"] = 5
	f.call("reviewer", f.path+"/decisions", f.batch("self", items), 403)
	f.call("other", f.path+"/decisions", f.batch("approve", items), 200)
}

func TestCR31ConcurrentVersions(t *testing.T) {
	f := newReviewFixture(t, true)
	items, _ := f.prepare()
	f.call("reviewer", f.path+"/decisions", f.batch("activate", items), 200)
	before := f.call("reviewer", f.path, nil, 200)
	m := crDeclaration("alpha", []any{crObject{"name": "read", "requiredSkills": []any{"erp.check"}}}, []any{crObject{"kind": "skill", "name": "erp.check", "content": "check again"}})
	v := pa21Request(t, f.g, f.key, crReg, crWire(m), 201)
	for _, raw := range array(v, "items") {
		if raw.(crObject)["status"] != "pending_review" {
			t.Fatal("reused old approval", raw)
		}
	}
	var first string
	for _, raw := range array(before, "items") {
		if i := raw.(crObject); i["kind"] == "agent" {
			first = regString(i, "bindingId")
		}
	}
	if first == "" {
		t.Fatal("missing prior binding")
	}
	f.path = crAdmin + "/registrations/" + regString(v, "registrationId")
	items, _ = f.prepare()
	result := f.call("reviewer", f.path+"/decisions", f.batch("activate2", items), 200)
	for _, raw := range array(result, "items") {
		if i := raw.(crObject); i["kind"] == "agent" && (i["bindingId"] != first || i["bindingRevision"] != float64(2)) {
			t.Fatal(i)
		}
	}
	var count int
	if err := f.g.db.QueryRow("SELECT count(*) FROM gateway_binding_revisions WHERE binding_id=$1 AND status='enabled'", first).Scan(&count); err != nil || count != 2 {
		t.Fatal(count, err)
	}
	change := func(action, op string, rev, status int) {
		f.call("reviewer", crAdmin+"/bindings/"+first+"/actions", crObject{"operationId": op, "expectedRevision": rev, "action": action, "reason": "route standard calls"}, status)
	}
	change("set_default", "first", 1, 200)
	change("set_default", "first", 1, 200)
	change("set_default", "conflict", 2, 409)
	change("clear_default", "clear", 1, 200)
	change("set_default", "next", 2, 200)
	if err := f.g.db.QueryRow("SELECT revision FROM gateway_binding_revisions WHERE binding_id=$1 AND is_default", first).Scan(&count); err != nil || count != 2 {
		t.Fatal(count, err)
	}
}

func TestCR31ExpiredEvidence(t *testing.T) {
	f := newReviewFixture(t, true)
	items, evidence := f.prepare()
	// Preserve the immutable trial and vary only the validity window.
	releaseExec(t, f.g.db, `INSERT INTO gateway_registration_trials
 (workspace_id,project_id,access_client_id,registration_id,id,evidence_id,actor_id,snapshots,case_versions,result,created_at,expires_at)
 SELECT workspace_id,project_id,access_client_id,registration_id,'trial_expired','ev_expired',actor_id,snapshots,case_versions,result,
 clock_timestamp()-interval '25 hours',clock_timestamp()-interval '1 hour'
 FROM gateway_registration_trials WHERE evidence_id=$1`, evidence)
	f.call("reviewer", f.path+"/trials/trial_expired", nil, 200)
	item := items[0].(crObject)
	item["evidenceId"] = "ev_expired"
	out := f.call("reviewer", f.path+"/decisions", f.batch("expired", items[:1]), 409)
	if !strings.Contains(crWire(out), "evidence_expired") {
		t.Fatal(out)
	}
	item["evidenceId"] = evidence
	f.call("reviewer", f.path+"/decisions", f.batch("valid", items), 200)
}
