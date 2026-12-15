package integration

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"os"
	"os/exec"
	"testing"
)

func TestRegistrationAccessClient(t *testing.T) {
	h := openHarness(t, governanceTestConfig(t), "")
	const ws = "registration"
	h.createWorkspace(t, ws)
	p := h.createProject(t, ws, "reports", "pool", []string{"model"}, nil)
	const client = "ac_reports"
	const path = "/v1/admin/workspaces/" + ws + "/access-clients/" + client
	sample, err := os.ReadFile("../examples/embedded/access-client.json")
	if err != nil {
		t.Fatal(err)
	}
	var input object
	if err := json.Unmarshal(sample, &input); err != nil {
		t.Fatal(err)
	}
	grant := input["grants"].([]any)[0].(map[string]any)
	grant["projectId"] = p.id
	input["revision"] = h.admin.revision(t, ws)
	h.admin.want(t, 200, "PUT", path, input)
	h.admin.want(t, 409, "PUT", path, input)
	type issued struct {
		Token string
		Key   struct{ AccessClient, LineageID, ID string }
	}
	issue := func(name string, actions, targets []string, status int) issued {
		body := h.admin.keyBody(t, name, p)
		body["accessClient"] = client
		body["grants"] = []object{{"projectId": p.id, "enabled": true, "actions": actions, "targets": targets}}
		return readJSON[issued](t, h.admin.want(t, status, "POST", workspaceKeys(ws), body))
	}
	issue("excess", []string{"cancel"}, []string{"notes-summary"}, 403)
	issue("all", []string{"invoke"}, []string{"*"}, 403)
	ci := issue("ci", []string{"requestAgent", "registerSkill"}, []string{}, 201)
	service := issue("service", []string{"invoke"}, []string{"notes-summary"}, 201)
	if ci.Key.LineageID == service.Key.LineageID || ci.Key.AccessClient != client || service.Key.AccessClient != client {
		t.Fatal("expected one client with distinct credential lineages")
	}
	rotated := readJSON[issued](t, h.admin.want(t, 201, "POST", workspaceKeys(ws)+"/"+service.Key.LineageID+"/rotate", object{"revision": h.admin.revision(t, ws), "overlapDays": 1}))
	if rotated.Key.AccessClient != client || rotated.Key.LineageID != service.Key.LineageID || rotated.Key.ID == service.Key.ID {
		t.Fatal("rotation did not preserve identity and lineage")
	}
	projectPath := "/v1/projects/" + p.id
	h.serviceKey(ci.Token).want(t, 200, "GET", projectPath, nil)
	h.serviceKey(rotated.Token).want(t, 200, "GET", projectPath, nil)
	// A reduction at the Client ceiling takes effect on existing credentials.
	grant["actions"] = []string{"requestAgent", "registerSkill"}
	grant["targets"] = []string{}
	input["revision"] = h.admin.revision(t, ws)
	h.admin.want(t, 200, "PUT", path, input)
	h.serviceKey(ci.Token).want(t, 200, "GET", projectPath, nil)
	h.serviceKey(rotated.Token).want(t, 403, "GET", projectPath, nil)
}

// Use the canonical CR01 index and the original bodies independently, so
// Gateway and fixture author cannot accidentally share the same digest code.
func registrationFixture(t *testing.T) (object, object) {
	t.Helper()
	const dir = "testdata/consumer-registration/"
	var data struct {
		Manifests map[string]struct{ Canonical, Hash string }
	}
	load := func(name string, v any) {
		b, err := os.ReadFile(dir + name)
		if err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(b, v); err != nil {
			t.Fatal(err)
		}
	}
	load("cases.json", &data)
	first := data.Manifests["first.json"]
	var doc struct {
		Namespace string
		Skills    []struct{ Name, Content string }
	}
	load("first.json", &doc)
	var index object
	if err := json.Unmarshal([]byte(first.Canonical), &index); err != nil {
		t.Fatal(err)
	}
	index["manifestHash"] = first.Hash
	for _, v := range index["agents"].([]any) {
		a := v.(object)
		encoded, err := json.Marshal(a)
		if err != nil {
			t.Fatal(err)
		}
		a["requirementHash"] = fmt.Sprintf("sha256:%x", sha256.Sum256(encoded))
	}
	projected, err := json.Marshal(index)
	if err != nil {
		t.Fatal(err)
	}
	var project object
	if err = json.Unmarshal(projected, &project); err != nil {
		t.Fatal(err)
	}
	project["source"] = "manifest"
	project["ref"] = project["project"]
	delete(project, "project")
	for _, v := range index["resources"].([]any) {
		r := v.(object)
		for _, s := range doc.Skills {
			if doc.Namespace+"."+s.Name == r["name"] {
				r["content"] = s.Content
			}
		}
	}
	return object{"protocolVersion": "1.0", "capabilities": object{"required": []string{"agent_bindings"}, "optional": []string{"incremental_sync"}}, "projects": []object{project}}, index
}

func TestRegistrationConcurrentFirstContact(t *testing.T) {
	cfg := governanceTestConfig(t)
	h := openHarness(t, cfg, "")
	const ws = "onboarding"
	h.createWorkspace(t, ws)
	p := h.createProject(t, ws, "accounting", "pool", []string{"model"}, nil)
	issue := func(name string) api {
		key := h.admin.keyBody(t, name, p)
		key["grants"] = []object{{"projectId": p.id, "enabled": true, "actions": []string{"requestAgent", "registerSkill"}, "targets": []string{}}}
		issued := readJSON[consumerEventKey](t, h.admin.want(t, 201, "POST", workspaceKeys(ws), key))
		return h.serviceKey(issued.Token)
	}
	a, other := issue("ci"), issue("unrelated")
	hello, body := registrationFixture(t)
	const handshake = "/v1/handshake"
	path := "/v1/projects/" + p.id + "/registrations"
	a.want(t, 400, "POST", handshake, object{"projects": []string{p.id}})
	result := readJSON[struct {
		Projects []struct {
			ID              string
			Missing, Agents []object
		}
	}](t, a.want(t, 200, "POST", handshake, hello))
	if len(result.Projects) != 1 || result.Projects[0].ID != p.id || len(result.Projects[0].Missing) != 5 || len(result.Projects[0].Agents) != 3 {
		t.Fatalf("incomplete plan: %v", result)
	}
	db, err := sql.Open("postgres", cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	count := func(want int) {
		t.Helper()
		var n int
		if err := db.QueryRow("SELECT count(*) FROM gateway_registrations WHERE workspace_id=$1", ws).Scan(&n); err != nil || n != want {
			t.Fatalf("registrations: %d, want %d: %v", n, want, err)
		}
	}
	count(0)
	tampered := body["resources"].([]any)[0].(object)
	original := tampered["content"]
	tampered["content"] = original.(string) + "\n"
	a.want(t, 400, "POST", path, body)
	tampered["content"] = original
	count(0)
	const workers = 20
	type outcome struct {
		r   response
		err error
	}
	ch := make(chan outcome, workers)
	start := make(chan struct{})
	for range workers {
		go func() {
			<-start
			r, err := a.request(t.Context(), "POST", handshake, hello)
			if err == nil && r.status == 200 {
				r, err = a.request(t.Context(), "POST", path, body)
			}
			ch <- outcome{r, err}
		}()
	}
	close(start)
	created := 0
	id := ""
	for range workers {
		out := <-ch
		if out.err != nil || out.r.status != 201 && out.r.status != 200 {
			t.Errorf("registration HTTP %d: %v", out.r.status, out.err)
			continue
		}
		if out.r.status == 201 {
			created++
		}
		var receipt struct {
			RegistrationID string
			Items          []struct{ Kind, Name, Status string }
		}
		if err := json.Unmarshal(out.r.body, &receipt); err != nil || receipt.RegistrationID == "" {
			t.Errorf("missing receipt: %v", err)
			continue
		}
		if id == "" {
			id = receipt.RegistrationID
		}
		if id != receipt.RegistrationID || len(receipt.Items) != 9 {
			t.Errorf("expected one receipt with 3 agents, 5 skills and a namespace, got %v", receipt)
		}
		for _, item := range receipt.Items {
			if item.Status != "pending_review" {
				t.Errorf("unexpected automatic decision: %v", item)
			}
		}
	}
	if created != 1 {
		t.Fatalf("created %d, want 1", created)
	}
	count(1)
	a.want(t, 200, "GET", path+"/"+id, nil)
	other.want(t, 404, "GET", path+"/"+id, nil)
	a.want(t, 403, "GET", "/v1/projects/"+p.id+"/bindings", nil)
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM gateway_registration_candidates WHERE workspace_id=$1`, ws).Scan(&n); err != nil || n != 9 {
		t.Fatalf("candidate quota: %d, want 9: %v", n, err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM gateway_registration_namespaces WHERE workspace_id=$1`, ws).Scan(&n); err != nil || n != 0 {
		t.Fatalf("unexpected namespace grant: %d: %v", n, err)
	}
}

func TestRegistrationLiveSDK(t *testing.T) {
	if os.Getenv("CORGI_TEST_LIVE_SDK") != "1" {
		t.Skip("set CORGI_TEST_LIVE_SDK=1 with all three SDK toolchains installed")
	}
	for _, lang := range []string{"go", "java", "node"} {
		t.Run(lang, func(t *testing.T) {
			h := openHarness(t, governanceTestConfig(t), "")
			const ws = "sdk-registration"
			h.createWorkspace(t, ws)
			p := h.createProject(t, ws, "accounting", "pool", []string{"model"}, nil)
			key := h.admin.keyBody(t, "ci", p)
			key["grants"] = []object{{"projectId": p.id, "enabled": true, "actions": []string{"requestAgent", "registerSkill"}, "targets": []string{}}}
			issued := readJSON[consumerEventKey](t, h.admin.want(t, 201, "POST", workspaceKeys(ws), key))
			cert := t.TempDir() + "/gateway.pem"
			if err := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: h.public.Certificate().Raw}), 0600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(t.Context(), "bash", "sdk_registration/live.sh", lang)
			cmd.Env = append(os.Environ(), "SSL_CERT_FILE="+cert, "NODE_EXTRA_CA_CERTS="+cert, "CR_TEST_ENDPOINT="+h.public.URL, "CR_TEST_KEY="+issued.Token)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
		})
	}
}

// The same application may be delivered again after the reviewer has acted.
// A retry must not reset a rejected candidate or disturb unrelated items.
func TestRegistrationRejectedRetry(t *testing.T) {
	h := openHarness(t, governanceTestConfig(t), "")
	const ws = "retry-review"
	h.createWorkspace(t, ws)
	p := h.createProject(t, ws, "accounting", "pool", []string{"model"}, nil)
	body := h.admin.keyBody(t, "ci", p)
	body["grants"] = []object{{"projectId": p.id, "enabled": true, "actions": []string{"requestAgent", "registerSkill"}, "targets": []string{}}}
	key := readJSON[consumerEventKey](t, h.admin.want(t, 201, "POST", workspaceKeys(ws), body))
	caller := h.serviceKey(key.Token)
	_, payload := registrationFixture(t)
	path := "/v1/projects/" + p.id + "/registrations"
	type item struct {
		ItemID, Name, Status string
		Revision             int64
	}
	type receipt struct {
		RegistrationID string
		Items          []item
	}
	first := readJSON[receipt](t, caller.want(t, 201, "POST", path, payload))
	review := projectPath(ws, p.id) + "/registrations/" + first.RegistrationID
	// A consumer token alone must never grant management operations.
	unprivileged := h.admin
	unprivileged.actor = ""
	unprivileged.token = key.Token
	unprivileged.want(t, 401, "GET", review, nil)
	detail := readJSON[receipt](t, h.admin.want(t, 200, "GET", review, nil))
	var target item
	for _, i := range detail.Items {
		if i.Name == "invoice-writer" {
			target = i
		}
	}
	if target.ItemID == "" || target.Status != "pending_review" || target.Revision < 1 {
		t.Fatalf("missing review item: %+v", target)
	}
	change := object{"itemId": target.ItemID, "expectedRevision": target.Revision, "action": "reject", "reason": "outside reporting scope"}
	decision := object{"operationId": "review-1", "items": []object{change}}
	h.admin.want(t, 200, "POST", review+"/decisions", decision)
	h.admin.want(t, 200, "POST", review+"/decisions", decision)
	change["reason"] = "different request"
	h.admin.want(t, 409, "POST", review+"/decisions", decision)
	again := readJSON[receipt](t, caller.want(t, 200, "POST", path, payload))
	if again.RegistrationID != first.RegistrationID || len(again.Items) != 9 {
		t.Fatalf("retry changed application: %+v", again)
	}
	rejected := 0
	for _, i := range again.Items {
		if i.ItemID == target.ItemID && i.Status == "rejected" {
			rejected++
			continue
		}
		if i.Status != "pending_review" {
			t.Errorf("decision affected unrelated item: %+v", i)
		}
	}
	if rejected != 1 {
		t.Error("retry reopened a rejected requirement")
	}
}
