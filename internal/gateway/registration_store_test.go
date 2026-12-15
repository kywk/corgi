package gateway

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestCR20Schemas(t *testing.T) {
	b, err := os.ReadFile("../../contracts/openapi-consumer-registration.json")
	if err != nil {
		t.Fatal(err)
	}
	var spec, defs crObject
	if json.Unmarshal(b, &spec) != nil || json.Unmarshal(bytes.ReplaceAll(registrationSchema, []byte("#/$defs/"), []byte("#/components/schemas/")), &defs) != nil {
		t.Fatal("invalid schema")
	}
	schemas := spec["components"].(crObject)["schemas"].(crObject)
	for name, d := range defs {
		if !reflect.DeepEqual(schemas[name], d) {
			t.Fatal(name)
		}
	}
	if _, err = registrationSchemas(); err != nil {
		t.Fatal(err)
	}
}
func crFixture(t *testing.T) (*Gateway, string) {
	g := keyFixture(t)
	g.protocolRoutes()
	grant := strings.Replace(grantA, `"invoke"],"targets":["x"]`, `"requestAgent","registerSkill","registerHarness"],"targets":[]`, 1)
	v := keyCall(t, g, "alice", "POST", keyPath, strings.Replace(keyIssueBody, grantA+","+grantB, grant, 1), 201)
	return g, v["token"].(string)
}
func crWire(m crObject) string { b, _ := json.Marshal(m); return string(b) }
func crDeclaration(project string, agents, resources []any) crObject {
	a, r := []any{}, []any{}
	for _, raw := range agents {
		d := raw.(crObject)
		if d["required"] == nil {
			d["required"] = true
		}
		x := without(d, "requirementHash")
		d["requirementHash"] = regDigest(x)
		a = append(a, x)
	}
	for _, raw := range resources {
		d := raw.(crObject)
		d["contentHash"] = regDigest(without(d, "name", "kind", "version", "contentHash"))
		r = append(r, regIndex(d))
	}
	m := crObject{"manifestVersion": "1.0", "project": project, "agents": a, "resources": r}
	m["manifestHash"] = regDigest(m)
	m["agents"] = agents
	m["resources"] = resources
	return m
}
func crFirst(t *testing.T) crObject {
	b, err := os.ReadFile("../../integration/testdata/consumer-registration/first.json")
	if err != nil {
		t.Fatal(err)
	}
	m, err := regObject(b)
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range array(m, "skills") {
		r := raw.(crObject)
		r["kind"] = "skill"
		r["name"] = "erp." + regString(r, "name")
	}
	m = crDeclaration("accounting", array(m, "agents"), array(m, "skills"))
	if m["manifestHash"] != "sha256:f7ea2b636c3507efc6e252bb0596673c3d885fe7f0a2d69905a03716dbcc7fae" {
		t.Fatal("first digest")
	}
	return crDeclaration("alpha", array(m, "agents"), array(m, "resources"))
}
func TestCR20Manifest(t *testing.T) {
	m := crFirst(t)
	r := httptest.NewRequest("POST", "/", strings.NewReader(crWire(m)))
	r.Header.Set("Content-Type", "application/json")
	in, err := registrationInput(r, "Register")
	if err != nil {
		t.Fatal(err)
	}
	if err = checkRegistration(in); err != nil {
		t.Fatal(err)
	}
	array(in, "resources")[0].(crObject)["content"] = "changed"
	if checkRegistration(in) != errRegistrationHash {
		t.Fatal("tamper")
	}
	for _, s := range []string{`{"x":1,"x":1}`, `{"x":"\ud800"}`, `{}`, `null`} {
		r := httptest.NewRequest("POST", "/", strings.NewReader(s))
		r.Header.Set("Content-Type", "application/json")
		if _, err = registrationInput(r, "Register"); err == nil {
			t.Fatal("accepted invalid JSON")
		}
	}
}
func crSubmit(g *Gateway, key, body string) (reply, error) {
	r := httptest.NewRequest("POST", "/v1/projects/"+projectA+"/registrations", strings.NewReader(body))
	r.SetPathValue("project", projectA)
	r.Header.Set("Authorization", "Bearer "+key)
	r.Header.Set("Content-Type", "application/json")
	return g.execute(r, gateConsumer, "", func(op *operation) (reply, error) {
		m, err := registrationInput(r, "Register")
		if err != nil {
			return reply{}, err
		}
		plan, err := op.planRegistration(m, true)
		if err != nil {
			return reply{}, err
		}
		return op.saveRegistration(m, plan)
	})
}
func TestCR20Concurrent(t *testing.T) {
	g, key := crFixture(t)
	body := crWire(crFirst(t))
	type result struct {
		reply
		err error
	}
	ch := make(chan result, 20)
	for range 20 {
		go func() { r, err := crSubmit(g, key, body); ch <- result{r, err} }()
	}
	created := 0
	ids := map[any]bool{}
	for range 20 {
		r := <-ch
		if r.err != nil {
			t.Error(r.err)
			continue
		}
		if r.status == 201 {
			created++
		}
		m := r.body.(crObject)
		ids[m["registrationId"]] = true
		if len(m["items"].([]crObject)) != 9 {
			t.Error("items")
		}
	}
	if created != 1 || len(ids) != 1 {
		t.Fatal(created, len(ids))
	}
	var n int
	if err := g.db.QueryRow("SELECT count(*) FROM gateway_registration_namespaces").Scan(&n); err != nil || n != 0 {
		t.Fatal("namespace ownership")
	}
	releaseExec(t, g.db, "UPDATE gateway_registration_candidates SET status='rejected' WHERE full_name='erp.read'")
	r, err := crSubmit(g, key, body)
	if err != nil || !strings.Contains(crWire(r.body.(crObject)), "rejected") {
		t.Fatal("reopened", err)
	}
}
func TestCR20LastQuota(t *testing.T) {
	g, key := crFixture(t)
	body := func(i int) string {
		return crWire(crDeclaration("alpha", []any{}, []any{crObject{"name": "erp.read", "kind": "skill", "content": fmt.Sprint(i)}}))
	}
	for i := range 4 {
		if _, err := crSubmit(g, key, body(i)); err != nil {
			t.Fatal(err)
		}
	}
	ch := make(chan error, 2)
	for _, i := range []int{4, 5} {
		go func() { _, err := crSubmit(g, key, body(i)); ch <- err }()
	}
	a, b := <-ch, <-ch
	if !(a == nil && b == errRegistrationQuota || b == nil && a == errRegistrationQuota) {
		t.Fatal(a, b)
	}
	if r, err := crSubmit(g, key, body(0)); err != nil || r.status != 200 {
		t.Fatal(err)
	}
}

func TestCR20Window(t *testing.T) {
	g, key := crFixture(t)
	body := func(i int) string {
		return crWire(crDeclaration("alpha", []any{crObject{"name": fmt.Sprintf("agent-%d", i)}}, []any{}))
	}
	for i := range 60 {
		if _, err := crSubmit(g, key, body(i)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := crSubmit(g, key, body(60)); err == nil {
		t.Fatal("missing limit")
	} else if limit, ok := err.(*keyRateLimitError); !ok || limit.retryAfter == "" {
		t.Fatal(err)
	}
	if r, err := crSubmit(g, key, body(0)); err != nil || r.status != 200 {
		t.Fatal(err)
	}
}
func TestCR20ClientQuota(t *testing.T) {
	g, key := crFixture(t)
	for i := range 6 {
		agents := []any{}
		for j := range 100 {
			agents = append(agents, crObject{"name": fmt.Sprintf("agent-%d-%d", i, j)})
		}
		_, err := crSubmit(g, key, crWire(crDeclaration("alpha", agents, []any{})))
		if i < 5 && err != nil || i == 5 && err != errRegistrationQuota {
			t.Fatal(i, err)
		}
	}
	var n int
	if err := g.db.QueryRow("SELECT count(*) FROM gateway_registration_candidates").Scan(&n); err != nil || n != 500 {
		t.Fatal(n, err)
	}
}
