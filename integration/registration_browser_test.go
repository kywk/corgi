package integration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Build ui/admin first. Set GATEWAY_TEST_BROWSER_PYTHON to the Playwright
// interpreter and PLAYWRIGHT_BROWSERS_PATH to its Chromium installation.
// CORGI_TEST_LIVE_SDK=1 also verifies the downloaded file via the Go SDK.
// Run go test -count=1 ./integration -run '^TestRegistrationBrowser$'.
func TestRegistrationBrowser(t *testing.T) {
	python := os.Getenv("GATEWAY_TEST_BROWSER_PYTHON")
	if python == "" {
		t.Skip("set GATEWAY_TEST_BROWSER_PYTHON")
	}
	if _, err := os.Stat("../ui/admin/dist/index.html"); err != nil {
		t.Fatal("build ui/admin first")
	}
	cfg := governanceTestConfig(t)
	h := openHarness(t, cfg, "")
	h.createWorkspace(t, workspace)
	p := h.createProject(t, workspace, "accounting", "default", []string{modelID}, nil)
	empty := h.createProject(t, workspace, "empty", "default", []string{modelID}, nil)
	body := h.admin.keyBody(t, "reader", p)
	body["grants"] = []object{{"projectId": p.id, "enabled": true, "actions": []string{"requestAgent", "registerSkill", "discover", "invoke", "read", "resume"}, "targets": []string{"*"}}}
	key := readJSON[consumerEventKey](t, h.admin.want(t, 201, "POST", workspaceKeys(workspace), body))
	caller := h.serviceKey(key.Token)
	hello, payload := registrationFixture(t)
	root := "/v1/projects/" + p.id
	caller.want(t, 200, "POST", "/v1/handshake", hello)
	first := readJSON[struct{ RegistrationID string }](t, caller.want(t, 201, "POST", root+"/registrations", payload))
	path := projectPath(workspace, p.id) + "/registrations/" + first.RegistrationID
	db, err := sql.Open("postgres", cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Each directory has its own issuer. Narrow its group grant before login.
	directory := func(role string) func(string) api {
		login, closeReview := reviewDirectory(t, cfg, workspace)
		t.Cleanup(closeReview)
		if role != "workspace admin" {
			result, err := db.Exec("UPDATE gateway_role_assignments SET role=$1 WHERE workspace_id=$2 AND group_id='reviewers' AND role='workspace admin'", role, workspace)
			if err != nil {
				t.Fatal(err)
			}
			if n, err := result.RowsAffected(); err != nil || n != 1 {
				t.Fatal("expected one new directory grant")
			}
		}
		return login
	}
	audit := directory("audit")("reviewer")
	manager := directory("workspace manager")("reviewer")
	login := directory("workspace admin")
	admin, second := login("reviewer"), login("second")
	detail := readJSON[struct{ AccessClient string }](t, admin.want(t, 200, "GET", path, nil))
	h.configureGatewayModel(t, workspace)
	const agent = "reporting"
	h.createAgent(t, agent, "gateway", gatewayProviderID, modelID, nil, fixedPrice(priceMinor))
	h.assignAgent(t, p, agent)
	h.publish(t, p, agent)
	file := t.TempDir() + "/consumer.json"
	input := object{"file": file, "empty": empty.id, "admin": registrationBrowserSession(t, admin, path), "second": registrationBrowserSession(t, second, path),
		"manager": registrationBrowserSession(t, manager, path), "audit": registrationBrowserSession(t, audit, path),
		"path": path, "client": detail.AccessClient, "workspace": workspace, "project": p.id}
	run := func(phase string) {
		t.Helper()
		data, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, python, "-I", "-B", "../ui/scripts/registration.py", phase)
		cmd.Env = append(os.Environ(), "GATEWAY_TEST_DATABASE_URL=")
		cmd.Stdin = bytes.NewReader(data)
		if out, err := cmd.CombinedOutput(); err != nil {
			for _, role := range []string{"admin", "second", "manager", "audit"} {
				for _, cookie := range input[role].(object)["cookies"].([]object) {
					out = bytes.ReplaceAll(out, []byte(cookie["value"].(string)), []byte("[redacted]"))
				}
			}
			t.Fatalf("%s: %v\n%s", phase, err, out)
		}
	}
	run("review")
	result := readJSON[struct {
		Projects []struct {
			Agents []struct {
				Name, BindingID string
				BindingRevision int64
			}
		}
	}](t, caller.want(t, 200, "POST", "/v1/handshake", hello))
	if len(result.Projects) != 1 || len(result.Projects[0].Agents) != 3 {
		t.Fatal("incomplete post-review handshake")
	}
	var msg object
	for _, a := range result.Projects[0].Agents {
		if a.Name == "invoice-reader" {
			msg = object{"name": a.Name, "bindingId": a.BindingID, "bindingRevision": a.BindingRevision, "manifestHash": payload["manifestHash"], "messageId": "before-revoke", "input": object{"note_id": "welcome"}}
		}
		if (a.Name == "invoice-reader") != (a.BindingID != "" && a.BindingRevision > 0) {
			t.Fatalf("unexpected assignment for %s", a.Name)
		}
	}
	raw, err := os.ReadFile(file)
	if err != nil || bytes.Contains(raw, []byte(key.Token)) {
		t.Fatal("missing or unsafe consumer download")
	}
	manifest := readJSON[struct {
		Agents []struct {
			BindingID       string
			BindingRevision int64
		}
	}](t, response{body: raw})
	if len(manifest.Agents) != 1 || manifest.Agents[0].BindingID != msg["bindingId"] || manifest.Agents[0].BindingRevision != msg["bindingRevision"] {
		t.Fatal("download does not match the active binding")
	}
	if os.Getenv("CORGI_TEST_LIVE_SDK") == "1" {
		probeSDK(t, h, "go", key.Token, file, manifest.Agents[0].BindingID)
	}
	other := h.serviceKey(h.admin.issueKey(t, "other", p).Token)
	send := root + "/messages:send"
	other.want(t, 404, "POST", send, msg)
	task := readJSON[struct{ TaskID string }](t, caller.want(t, 200, "POST", send, msg))
	expect(t, "queued before revocation", p.task(t, task.TaskID).Status, "queued")
	var id string
	var revision int64
	if err := db.QueryRow("SELECT binding_id,binding_revision FROM gateway_task_binding_pins WHERE project_id=$1 AND task_id=$2", p.id, task.TaskID).Scan(&id, &revision); err != nil || id != msg["bindingId"] || revision != msg["bindingRevision"] {
		t.Fatal("task did not use the downloaded binding")
	}
	input["task"] = task.TaskID
	run("revoke")
	expect(t, "revoked skill queued task", p.task(t, task.TaskID).Status, "cancelled")
	msg["messageId"] = "after-revoke"
	caller.want(t, 409, "POST", send, msg)
	registrationRequiredCase(t, h.admin, agent)
	run("failed")
	input["long"] = registrationLongText(t, caller, root, p.id)
	run("content")
}

// Serve the worktree build and the real LDAP session on one HTTPS origin.
// Only the session cookie goes to Playwright via stdin, never the service key.
func registrationBrowserSession(t *testing.T, a api, path string) object {
	t.Helper()
	target, err := url.Parse(a.base)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.Transport = a.client.Transport
	mux := http.NewServeMux()
	mux.Handle("/v1/", proxy)
	mux.Handle("/", http.FileServer(http.Dir("../ui/admin/dist")))
	server := httptest.NewTLSServer(mux)
	t.Cleanup(server.Close)
	var cookies []object
	for _, c := range a.client.Jar.Cookies(target.ResolveReference(&url.URL{Path: path})) {
		cookies = append(cookies, object{"name": c.Name, "value": c.Value, "domain": target.Hostname(), "path": "/v1/admin", "sameSite": "Strict", "secure": true, "httpOnly": true})
	}
	if len(cookies) == 0 {
		t.Fatal("missing LDAP session")
	}
	return object{"origin": server.URL, "cookies": cookies}
}

// Require an independent platform case after publishing the target. The
// gateway must refuse to issue evidence without the corresponding case run.
func registrationRequiredCase(t *testing.T, admin api, agent string) {
	t.Helper()
	const library = "/v1/admin/agent-resources"
	guard := publishCustomerAssistantResource(t, admin, library, "harness", "review-policy", "審核規範", "不可輸出未授權資料", []string{})
	path := library + "/" + guard.ResourceID + "/policy"
	settings := object{
		"baseline":          object{"state": "required", "resource_revision": guard.Revision, "agent_ids": []string{agent}, "capabilities": []string{}, "tool_allowlist": []string{}},
		"project_overrides": []object{}, "clear_emergency_disable_ids": []string{},
		"platform_cases": []object{{"case_id": "deny", "title": "拒絕未授權資料", "input": object{"message": "讀取未授權資料"}, "assertions": []object{{"kind": "output_equals", "expected": "拒絕"}}}},
	}
	draft := readJSON[object](t, admin.want(t, 200, "PUT", path+"/draft", object{"base_revision": 0, "expected_draft_version": 0, "reason": "review-policy", "settings": settings}))
	check := readJSON[object](t, admin.want(t, 200, "POST", path+"/draft/preflight", object{"expected_draft_version": draft["draft_version"]}))
	if blockers, _ := check["blockers"].([]any); len(blockers) > 0 {
		t.Fatalf("required case preflight: %v", blockers)
	}
	binding := object{"expected_draft_version": check["draft_version"], "preflight_id": check["preflight_id"], "preflight_digest": check["preflight_digest"], "reason": "reviewed"}
	reviewer := admin
	reviewer.actor = "fixture-reviewer"
	reviewer.want(t, 200, "POST", path+"/draft/approve", binding)
	delete(binding, "reason")
	binding["idempotency_key"] = "publish-review-policy"
	admin.want(t, 200, "POST", path+"/publish", binding)
}

// Send long, HTML-like text through normal manifest validation. These simple
// string-only fields are already in canonical order under encoding/json.
func registrationLongText(t *testing.T, caller api, root, projectID string) string {
	t.Helper()
	digest := func(input object) string {
		var b bytes.Buffer
		encoder := json.NewEncoder(&b)
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(input); err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("sha256:%x", sha256.Sum256(bytes.TrimSpace(b.Bytes())))
	}
	name := "erp." + strings.Repeat("detail", 10)
	text := "<img src='/unexpected-image'>\n" + strings.Repeat("請審查 "+strings.Repeat("x", 120)+"\n", 100) + "最後一行"
	resource := object{"kind": "skill", "name": name, "contentHash": digest(object{"content": text})}
	agent := object{"name": "long-reader", "required": true, "requiredSkills": []string{name}}
	payload := object{"manifestVersion": "1.0", "project": projectID, "agents": []object{agent}, "resources": []object{resource}}
	payload["manifestHash"] = digest(payload)
	agent["requirementHash"] = digest(agent)
	resource["content"] = text
	return readJSON[struct{ RegistrationID string }](t, caller.want(t, 201, "POST", root+"/registrations", payload)).RegistrationID
}
