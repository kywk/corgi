package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/internal/gateway"
)

// TestRegistrationPartialActivation covers review of this same manifest.
func TestSP75RegistrationKey(t *testing.T) {
	h := openHarness(t, governanceTestConfig(t), "")
	h.createWorkspace(t, workspace)
	p := h.createProject(t, workspace, "accounting", "default", []string{modelID}, nil)
	body := h.admin.keyBody(t, "registration", p)
	gs := grants(p.id)
	gs[0]["actions"] = append(gs[0]["actions"].([]string), "requestAgent", "registerSkill")
	body["grants"] = gs
	key := readJSON[consumerEventKey](t, h.admin.want(t, 201, "POST", workspaceKeys(workspace), body))
	caller := h.serviceKey(key.Token)
	hello, payload := registrationFixture(t)
	caller.want(t, 200, "POST", "/v1/handshake", hello)
	result := readJSON[struct{ RegistrationID string }](t, caller.want(t, 201, "POST", spRoot(p)+"/registrations", payload))
	if result.RegistrationID == "" {
		t.Fatal("missing parent registration")
	}
}

const sp75Body = "Use the installed writing guide."

var sp75Files = map[string]string{"SKILL.md": "Read references/style.md before drafting.\n", "references/style.md": "Use short sentences.\n"}

func sp75Publish(t *testing.T, admin api, p project, dir string) agentresources.ReadyPackage {
	t.Helper()
	textHash := agentresources.Digest([]byte(sp75Body))
	pkg := agentresources.Package{HostType: "codex", Version: "1.0.0", Entrypoint: "SKILL.md"}
	var canonical strings.Builder
	fmt.Fprintf(&canonical, "corgi-agent-resource-package-v1\n%s\t%s\t%s\t%s\ntools\t0\nattachments\t%d\n", pkg.HostType, pkg.Entrypoint, pkg.Version, textHash, len(sp75Files))
	for _, name := range []string{pkg.Entrypoint, "references/style.md"} {
		data := []byte(sp75Files[name])
		a := agentresources.Attachment{Path: name, SizeBytes: len(data), SHA256: agentresources.Digest(data)}
		pkg.Attachments = append(pkg.Attachments, a)
		fmt.Fprintf(&canonical, "%s\t%d\t%s\n", name, len(data), a.SHA256)
	}
	pkg.SHA256 = agentresources.Digest([]byte(canonical.String()))
	settings := gateway.AgentResourceSettings{Slug: "writing", Name: "Writing", TextBody: sp75Body, ContentFormat: "text/plain", RequiredTools: []string{}, Package: &pkg}
	root := "/v1/admin/agent-resources"
	resp := admin.want(t, 201, "POST", root, object{"kind": "skill", "change_reason_code": "initial", "idempotency_key": "create-writing", "settings": settings})
	draft := readJSON[struct{ Draft gateway.AgentResourceDraft }](t, resp).Draft
	path := root + "/" + draft.ResourceID
	for _, a := range pkg.Attachments {
		req, err := http.NewRequestWithContext(t.Context(), "PUT", admin.base+path+"/draft/attachments/"+a.SHA256+"?expected_draft_version=1", strings.NewReader(sp75Files[a.Path]))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/octet-stream")
		req.Header.Set("X-Integration-Actor", admin.actor)
		res, err := admin.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		expect(t, "upload "+a.Path, res.StatusCode, 204)
	}
	approval := object{"expected_draft_version": 1}
	check := readJSON[gateway.AgentResourcePreflight](t, admin.want(t, 200, "POST", path+"/draft/preflight", approval))
	if len(check.Blockers) > 0 {
		t.Fatalf("preflight: %+v", check.Blockers)
	}
	approval["preflight_id"] = check.PreflightID
	reviewer := admin
	reviewer.actor = "fixture-reviewer"
	reviewer.want(t, 200, "POST", path+"/draft/approve", approval)
	approval["idempotency_key"] = "publish-writing"
	ref := readJSON[agentresources.Ref](t, reviewer.want(t, 200, "POST", path+"/publish", approval))
	if err := os.Mkdir(filepath.Join(dir, "references"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, data := range sp75Files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	meta, err := json.Marshal(object{"text_sha256": textHash, "required_tools": []string{}, "package": pkg})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".corgi-package.json"), meta, 0600); err != nil {
		t.Fatal(err)
	}
	return agentresources.ReadyPackage{WorkspaceID: workspace, ProjectID: p.id, PackageRequirement: agentresources.PackageRequirement{Ref: ref, HostType: pkg.HostType, PackageSHA256: pkg.SHA256}}
}

func TestSP75WorkerSkill(t *testing.T) {
	binary := fixtureBinary(t, "CORGI_INTEGRATION_WORKER_MCP")
	f := newSPExecutionFixture(t)
	p := f.create(t, "writing")
	const node = "writing-worker"
	const agent = "local-writer"
	f.hosts = append(f.hosts, fixtureResourceHost(p, node, "external"))
	h := openHarness(t, f.h.cfg, "", f.hosts...)
	f.route(t, h)
	f.owner = spControlAdmins(t, h.cfg, f.hosts...)("owner")

	policy := fixturePolicy(p.pool, []string{modelID}, nil)
	h.admin.want(t, 200, "PUT", projectPath(workspace, p.id)+"/policy", object{"expected_version": 1, "limits": policy, "policy": policy})
	h.assignAgent(t, p, "reviewer")
	dir := t.TempDir()
	ready := sp75Publish(t, h.admin, p, dir)
	h.createAgent(t, agent, "external", spOtherProvider, modelID, nil, fixedPrice(priceMinor))
	h.assignAgent(t, p, agent)
	sp75RequireSkill(t, h, p, agent, ready.Ref)
	h.publish(t, p, "reviewer", agent)
	token := h.issueNode(t, node, p.pool, "self_managed", "external", p)
	domain := newDomain(t, p.id, p.consumer, false)
	cfg := h.nodeConfig(node, "external", p.nodeProject(domain.config()))
	caps := fixtureResourceCapabilities()
	caps.PackageHosts = []string{ready.HostType}
	cfg["worker_pools"] = []object{{"pool_id": "qa", "capacity": 1, "provider_id": spOtherProvider, "model": modelID, "host": object{"command": []string{"/bin/true"}, "working_dir": t.TempDir(), "agent_resource_capabilities": caps}}}
	cfg["state_dir"] = filepath.Join(t.TempDir(), "state")
	cfg["package_installations"] = []object{{"workspace_id": workspace, "project_id": p.id, "ref": ready.Ref, "host_type": ready.HostType, "package_sha256": ready.PackageSHA256, "install_dir": dir}}
	m := startStdio(t, command(t, binary, token, cfg))
	defer m.close(t)
	m.ok(t, "check_in", object{"agent_resource_capabilities": caps})
	f.configure(t, p, "writer", agent, true)
	pin := f.state(t, p, "PARTIALLY_AVAILABLE", 1, 1, "writer", "reviewer")["writer"]
	msg := spMessage(pin, "writing-task")
	send := func() object {
		return readJSON[object](t, f.caller.want(t, 200, "POST", spRoot(p)+"/messages:send", msg))
	}
	first := send()
	expect(t, "initial status", first["status"], "queued")
	a := readJSON[struct {
		Assignment struct {
			workerAssignment
			Paths []struct {
				agentresources.PackageRequirement
				Path string `json:"entrypoint_path"`
			} `json:"package_entrypoints"`
		}
	}](t, m.ok(t, "claim", object{})).Assignment
	expect(t, "child", a.Project, p.id)
	expect(t, "workspace", a.Workspace, workspace)
	expect(t, "agent", a.AgentID, agent)
	expect(t, "task", first["taskId"], any(a.TaskID))
	expect(t, "entrypoints", len(a.Paths), 1)
	expect(t, "pinned package", a.Paths[0].PackageRequirement, ready.PackageRequirement)
	manifest := a.Resources
	if manifest == nil || !manifest.VerifyText() {
		t.Fatal("invalid resource manifest")
	}
	entries := manifest.InstructionLayers[0].Entries
	expect(t, "local skill count", len(entries), 1)
	e := entries[0]
	if e.Ref == nil || *e.Ref != ready.Ref || e.Package == nil || e.Package.SHA256 != ready.PackageSHA256 || e.Package.Version != "1.0.0" || e.TextBody != sp75Body {
		t.Fatal("unexpected child skill")
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, "entrypoint", a.Paths[0].Path, filepath.Join(resolved, "SKILL.md"))
	files := map[string]string{}
	for _, file := range e.Package.Attachments {
		want, ok := sp75Files[file.Path]
		if !ok {
			t.Fatal("unknown file")
		}
		data, err := os.ReadFile(filepath.Join(filepath.Dir(a.Paths[0].Path), file.Path))
		if err != nil {
			t.Fatal(err)
		}
		expect(t, file.Path, string(data), want)
		expect(t, file.Path+" digest", agentresources.Digest(data), file.SHA256)
		files[file.Path] = string(data)
	}
	expect(t, "distinct files", len(files), len(sp75Files))
	m.ok(t, "resources_loaded", object{"attempt_id": a.AttemptID, "event_id": "writing-loaded", "status": "loaded", "manifest_sha256": manifest.ManifestSHA256, "policy_snapshot_digest": manifest.PolicySnapshotDigest})
	m.ok(t, "finish", object{"attempt_id": a.AttemptID, "status": "succeeded", "output": fmt.Sprintf(`{"summary":%q}`, files["references/style.md"])})
	path := spRoot(p) + "/requirements/writer/tasks/" + a.TaskID
	evidence := readJSON[object](t, f.caller.want(t, 200, "GET", path+"/resources", nil))
	var digests []any
	for _, file := range e.Package.Attachments {
		digests = append(digests, object{"path": file.Path, "sha256": file.SHA256})
	}
	spCheckFields(t, evidence, object{"skills": []any{object{"name": "platform.writing", "version": "1.0.0", "manifestSha256": manifest.ManifestSHA256, "loaded": true, "files": digests}}})
	replay := send()
	r, ok := replay["executionReceipt"].(object)
	if !ok {
		t.Fatal("replay omitted execution receipt")
	}
	spCheckFields(t, readJSON[object](t, f.caller.want(t, 200, "POST", path+"/receipt:verify", r)), object{"valid": true})
	spCheckFields(t, replay, object{"taskId": a.TaskID, "contextId": first["contextId"], "status": "completed", "output": object{"summary": sp75Files["references/style.md"]}})
	f.checkCounts(t, p, spExecutionCounts{Tasks: 1, Dispatches: 1, Receipts: 1})
}

// Only this child's local Agent requires the published platform Skill.
func sp75RequireSkill(t *testing.T, h harness, p project, agent string, ref agentresources.Ref) {
	t.Helper()
	path := "/v1/admin/agent-resources/" + ref.ResourceID + "/policy"
	rule := object{"state": "required", "resource_revision": ref.Revision, "agent_ids": []string{agent}, "capabilities": []string{}}
	settings := object{"clear_emergency_disable_ids": []string{}, "baseline": object{"state": "blocked"}, "project_overrides": []object{{"workspace_id": workspace, "project_id": p.id, "rule": rule}}}
	h.admin.want(t, 200, "PUT", path+"/draft", object{"reason": "writing", "base_revision": 0, "expected_draft_version": 0, "settings": settings})
	check := readJSON[object](t, h.admin.want(t, 200, "POST", path+"/draft/preflight", object{"expected_draft_version": 1}))
	if blockers, _ := check["blockers"].([]any); len(blockers) > 0 {
		t.Fatalf("policy preflight: %v", blockers)
	}
	binding := object{"expected_draft_version": 1, "preflight_id": check["preflight_id"], "preflight_digest": check["preflight_digest"], "reason": "reviewed"}
	reviewer := h.admin
	reviewer.actor = "fixture-reviewer"
	reviewer.want(t, 200, "POST", path+"/draft/approve", binding)
	delete(binding, "reason")
	binding["idempotency_key"] = "writing-policy"
	h.admin.want(t, 200, "POST", path+"/publish", binding)
}
