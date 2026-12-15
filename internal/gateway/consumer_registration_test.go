package gateway

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

const crPath = "/v1/projects/" + projectA
const crReg = crPath + "/registrations"
const crHello = "/v1/handshake"

func crHelloRefs(refs ...string) string {
	ps := []any{}
	for _, ref := range refs {
		ps = append(ps, crProject(crDeclaration(ref, []any{}, []any{})))
	}
	return crHandshake(ps...)
}
func crHandshake(projects ...any) string {
	return crWire(crObject{"protocolVersion": "1.0", "capabilities": crObject{"required": []string{"agent_bindings"}, "optional": []string{"incremental_sync", "future"}}, "projects": projects})
}
func crProject(m crObject) crObject {
	p := without(m, "project")
	p["ref"] = m["project"]
	p["source"] = "manifest"
	r := []any{}
	for _, v := range array(m, "resources") {
		r = append(r, regIndex(v.(crObject)))
	}
	p["resources"] = r
	return p
}

func TestCR21Registration(t *testing.T) {
	g, key := crFixture(t)
	m := crFirst(t)
	p := crProject(m)
	hello := crHandshake(p)
	v := pa21Request(t, g, key, crHello, hello, 200)
	x := array(v, "projects")[0].(crObject)
	if len(array(x, "missing")) != 5 || len(array(x, "agents")) != 3 || len(array(v, "negotiated")) != 2 || x["available"] != true {
		t.Fatal(x)
	}
	if array(x, "agents")[0].(crObject)["reason"] != "unassigned" {
		t.Fatal("initial state")
	}
	pa21Request(t, g, key, crHello, strings.Replace(hello, "agent_bindings", "future-required", 1), 400)
	pa21Request(t, g, key, crHello, strings.Replace(hello, "future", "agent_bindings", 1), 400)
	pa21Request(t, g, key, crHello, strings.Replace(hello, `"protocolVersion":`, `"protocolVersion":"1.0","protocolVersion":`, 1), 400)
	for _, source := range []string{"hybrid", "discover"} {
		d := crObject{"ref": "alpha", "source": source, "manifestVersion": "1.0"}
		if source == "hybrid" {
			d = p
			d["source"] = source
		}
		v := pa21Request(t, g, key, crHello, crHandshake(d), 200)
		if array(v, "errors")[0].(crObject)["code"] != "permission_denied" {
			t.Fatal(source)
		}
	}
	pa21Request(t, g, key, crPath+"/bindings", "", 403)
	pa21Request(t, g, key, crReg, strings.Replace(crWire(m), "erp.check", "erp.other", 1), 400)
	pa21Request(t, g, key, crReg, strings.Replace(crWire(m), `"alpha"`, `"beta"`, 1), 404)
	m["accessClient"] = "ac_other"
	pa21Request(t, g, key, crReg, crWire(m), 403)
	delete(m, "accessClient")
	v = pa21Request(t, g, key, crReg, crWire(m), 201)
	id := v["registrationId"].(string)
	if len(array(v, "items")) != 9 {
		t.Fatal("expected namespace and all items")
	}
	v = pa21Request(t, g, key, crHello, hello, 200)
	x = array(v, "projects")[0].(crObject)
	if len(array(x, "missing")) != 0 || array(x, "agents")[0].(crObject)["registration"] != "pending_review" {
		t.Fatal("progress")
	}
	for _, r := range array(m, "resources") {
		delete(r.(crObject), "content")
	}
	if pa21Request(t, g, key, crReg, crWire(m), 200)["registrationId"] != id {
		t.Fatal("not idempotent")
	}
	path := crReg + "/" + id
	pa21Request(t, g, key, path, "", 200)
	releaseExec(t, g.db, `UPDATE gateway_consumers SET actions='{requestAgent}'`)
	v = pa21Request(t, g, key, path, "", 200)
	if len(array(v, "items")) != 3 || strings.Contains(crWire(v), "erp.") {
		t.Fatal("action leak")
	}
	releaseExec(t, g.db, `UPDATE gateway_consumers SET actions='{registerHarness}'`)
	pa21Request(t, g, key, path, "", 404)
}
func TestCR21Bindings(t *testing.T) {
	g, key, other := pa21Fixture(t)
	block, _ := aes.NewCipher(make([]byte, 32))
	g.cipher, _ = cipher.NewGCM(block)
	releaseExec(t, g.db, `UPDATE gateway_consumers SET actions=array_append(actions,'requestAgent');
 UPDATE gateway_access_client_projects SET actions=array_append(actions,'requestAgent')`)
	agents := []any{}
	for i := range 4 {
		agents = append(agents, crObject{"name": fmt.Sprintf("reader-%d", i)})
	}
	m := crDeclaration("alpha", agents, []any{})
	result := pa21Request(t, g, key, crReg, crWire(m), 201)
	pa21Request(t, g, other, crReg+"/"+result["registrationId"].(string), "", 404)
	releaseExec(t, g.db, `INSERT INTO gateway_agent_bindings(workspace_id,project_id,access_client_id,id,requirement_id)
 SELECT workspace_id,project_id,access_client_id,'bind_'||name,id FROM gateway_agent_requirements WHERE name<>'reader-3';
 INSERT INTO gateway_binding_revisions(workspace_id,project_id,access_client_id,binding_id,revision,requirement_id,requirement_revision,publication_id,publication_revision,candidate_hash,contract_snapshot,policy_snapshot,status)
 SELECT b.workspace_id,b.project_id,b.access_client_id,b.id,1,b.requirement_id,1,p.id,p.current_revision,'sha256:'||repeat('a',64),'{"capabilities":["read"],"inputSchema":{"type":"object"},"internal":"hidden"}','{}','enabled'
 FROM gateway_agent_bindings b JOIN gateway_publications p USING(workspace_id,project_id) WHERE p.alias='x'`)
	v := pa21Request(t, g, key, crHello, crHandshake(crProject(m)), 200)
	statuses := array(array(v, "projects")[0].(crObject), "agents")
	if len(statuses) != 4 {
		t.Fatal(statuses)
	}
	for i, raw := range statuses {
		x := raw.(crObject)
		if x["enabled"] != (i < 3) || x["available"] != false || x["ready"] != false || x["online"] != "unknown" || x["error"] == nil {
			t.Fatal(x)
		}
	}
	discover := crObject{"ref": "alpha", "manifestVersion": "1.0", "source": "discover"}
	v = pa21Request(t, g, key, crHello, crHandshake(discover), 200)
	if len(array(array(v, "projects")[0].(crObject), "agents")) != 3 {
		t.Fatal("discover")
	}
	pin := crObject{"name": "reader-0", "bindingId": "bind_reader-0", "bindingRevision": json.Number("2")}
	exact := crProject(crDeclaration("alpha", []any{pin}, []any{}))
	exact["source"] = "hybrid"
	v = pa21Request(t, g, key, crHello, crHandshake(exact), 200)
	if array(array(v, "projects")[0].(crObject), "agents")[0].(crObject)["reason"] != "binding_conflict" {
		t.Fatal("conflict")
	}
	exact["source"] = "manifest"
	v = pa21Request(t, g, key, crHello, crHandshake(exact), 200)
	unknown := array(array(v, "projects")[0].(crObject), "agents")[0].(crObject)
	if unknown["reason"] != "unassigned" || unknown["bindingId"] != nil {
		t.Fatal("revealed a different version")
	}
	path := crPath + "/bindings?limit=2"
	page := pa21Request(t, g, key, path, "", 200)
	if len(array(page, "bindings")) != 2 || strings.Contains(crWire(page), "hidden") {
		t.Fatal("binding projection")
	}
	next := path + "&cursor=" + page["nextCursor"].(string)
	if len(array(pa21Request(t, g, key, next, "", 200), "bindings")) != 1 {
		t.Fatal("pagination")
	}
	pa21Request(t, g, key, next+"x", "", 400)
	pa21Request(t, g, key, crPath+"/bindings?limit=201", "", 400)
	path = crPath + "/retirements"
	body := `{"operationId":"retire-1","bindingId":"bind_reader-0","bindingRevision":1,"reason":"unused"}`
	pa21Request(t, g, other, path, body, 404)
	pa21Request(t, g, key, path, strings.Replace(body, ":1,", ":2,", 1), 409)
	one := pa21Request(t, g, key, path, body, 201)
	two := pa21Request(t, g, key, path, body, 200)
	if one["registrationId"] != two["registrationId"] {
		t.Fatal("duplicate retirement")
	}
	pa21Request(t, g, key, path, strings.Replace(body, "unused", "changed", 1), 409)
	if len(array(pa21Request(t, g, key, crPath+"/bindings", "", 200), "bindings")) != 3 {
		t.Fatal("premature retirement")
	}
}
func TestCR21Concurrent(t *testing.T) {
	g, key := crFixture(t)
	m := crFirst(t)
	hello, body := crHandshake(crProject(m)), crWire(m)
	send := func(path, body string) (int, crObject) {
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+key)
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		var v crObject
		_ = json.Unmarshal(w.Body.Bytes(), &v)
		return w.Code, v
	}
	ch := make(chan int, 20)
	for range 20 {
		go func() {
			if code, _ := send(crHello, hello); code != 200 {
				ch <- 0
				return
			}
			code, _ := send(crReg, body)
			ch <- code
		}()
	}
	n := 0
	for range 20 {
		code := <-ch
		if code == 201 {
			n++
		} else if code != 200 {
			t.Error(code)
		}
	}
	if n != 1 {
		t.Fatal(n)
	}
}

func TestCR21LimitsAndNamespace(t *testing.T) {
	g, key := crFixture(t)
	g.registrationsPerMinute = 1
	m := crFirst(t)
	a := resolvePA12(t, g, key, "alpha", "/", nil)
	releaseExec(t, g.db, `INSERT INTO gateway_registration_namespaces(workspace_id,project_id,name) VALUES('one',$1,'erp')`, projectA)
	p := crProject(m)
	v := pa21Request(t, g, key, crHello, crHandshake(p), 200)
	x := array(v, "projects")[0].(crObject)
	if len(array(x, "missing")) != 0 || len(array(x, "errors")) != 5 {
		t.Fatal("namespace leak")
	}
	only := crDeclaration("alpha", []any{}, array(m, "resources"))
	pa21Request(t, g, key, crReg, crWire(only), 403)
	releaseExec(t, g.db, `INSERT INTO gateway_namespace_grants(workspace_id,project_id,namespace,access_client_id,can_submit) VALUES('one',$1,'erp',$2,true)`, projectA, a.accessClientID)
	v = pa21Request(t, g, key, crReg, crWire(m), 201)
	if len(array(v, "items")) != 8 {
		t.Fatal("namespace already owned")
	}
	r := httptest.NewRequest("POST", crReg, strings.NewReader(crWire(only)))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+key)
	w := httptest.NewRecorder()
	g.ServeHTTP(w, r)
	if w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Fatal("retry", w.Code)
	}
	pa21Request(t, g, key, crReg, crWire(m), 200)
	releaseExec(t, g.db, "UPDATE gateway_namespace_grants SET can_submit=false")
	progress := pa21Request(t, g, key, crReg+"/"+v["registrationId"].(string), "", 200)
	if len(array(progress, "items")) != 3 {
		t.Fatal("namespace revoked")
	}
}
func TestCR21Content(t *testing.T) {
	g, key := crFixture(t)
	skill := func(content string) crObject {
		return crDeclaration("alpha", []any{}, []any{crObject{"name": "erp.check", "version": "1.0.0", "kind": "skill", "content": content}})
	}
	for _, s := range []string{"#!/bin/sh\nexit", "https://localhost/private", projectLivePrefix + strings.Repeat("a", 43)} {
		pa21Request(t, g, key, crReg, crWire(skill(s)), 400)
	}
	body := strings.Repeat("文", 10922) + "ab"
	pa21Request(t, g, key, crReg, crWire(skill(body+"c")), 413)
	pa21Request(t, g, key, crReg, crWire(skill(body)), 201)
	v := pa21Request(t, g, key, crReg, crWire(skill("different")), 201)
	if !strings.Contains(crWire(v), "suggestion") {
		t.Fatal("ambiguous version")
	}
	m := skill("different")
	array(m, "resources")[0].(crObject)["version"] = "2.0.0"
	pa21Request(t, g, key, crReg, crWire(m), 200)
	bad := crDeclaration("alpha", []any{crObject{"name": "read", "inputSchema": crObject{"$ref": "https://example.invalid/schema"}}}, []any{})
	pa21Request(t, g, key, crReg, crWire(bad), 400)
	cycle := crDeclaration("alpha", []any{}, []any{crObject{"kind": "skill", "name": "erp.a", "content": "a", "requiredSkills": []any{"erp.a"}}})
	pa21Request(t, g, key, crReg, crWire(cycle), 400)
}
func TestCR21Vectors(t *testing.T) {
	raw, err := os.ReadFile("../../integration/testdata/consumer-registration/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	cases, err := regObject(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range array(cases, "vectors") {
		tc := v.(crObject)
		s, err := crCanonical(tc["input"], "", false)
		if err != nil || s != tc["canonical"] || crHash(s) != tc["hash"] {
			t.Error(tc["id"], err)
		}
	}
	for _, tc := range []struct {
		condition, label string
		match            bool
	}{{"^0.2.3", "0.2.10", true}, {"^0.2.3", "0.3.0", false}, {"^0.0.0", "0.0.1", false}, {"^1.2.0", "1.1.99", false}, {"1.0.0", "1.0.0", true}} {
		if regVersionMatch(tc.condition, tc.label) != tc.match {
			t.Error(tc)
		}
	}
}

func TestCR21ManifestSize(t *testing.T) {
	local := crObject{"manifestVersion": "1.0", "project": "alpha", "namespace": "erp"}
	for field, count := range map[string]int{"agents": 100, "skills": 200, "harnesses": 50} {
		for i := range count {
			d := crObject{"name": fmt.Sprintf("item-%03d", i)}
			if field == "agents" {
				d["required"] = true
			} else {
				d["content"] = "a"
			}
			local[field] = append(array(local, field), d)
		}
	}
	left := manifestBytes - len(crWire(local))
	resources := []any{}
	for _, field := range []string{"skills", "harnesses"} {
		for _, v := range array(local, field) {
			d := v.(crObject)
			n := min(left, 32767)
			left -= n
			d["content"] = "a" + strings.Repeat("a", n)
			d["kind"] = "skill"
			if field == "harnesses" {
				d["kind"] = "harness"
			}
			d["name"] = "erp." + regString(d, "name")
			resources = append(resources, d)
		}
	}
	m := crDeclaration("alpha", array(local, "agents"), resources)
	if err := checkRegistration(m); err != nil {
		t.Fatal(err)
	}
	resources[199].(crObject)["content"] = "aa"
	if err := checkRegistration(crDeclaration("alpha", array(local, "agents"), resources)); err != errRegistrationSize {
		t.Fatal(err)
	}
}
