package gateway

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
)

func testAgentResourcePackageFixture(t *testing.T) fixture {
	alpha := Scope{WorkspaceID: "alpha"}
	f := newPostgresFixture(t)
	f.config.LeaseTTL = 30 * time.Second
	admin := releaseTestAdmin(map[string][]RoleAssignment{
		policyTestAuthor: {{Role: workbenchSuperadmin}}, policyTestReviewer: {{Role: workbenchSuperadmin}},
		"author":         {{Role: workbenchWorkspaceAdmin, Scope: alpha}},
		"editor":         {{Role: workbenchWorkspaceAdmin, Scope: alpha}},
		"reviewer":       {{Role: workbenchWorkspaceAdmin, Scope: alpha}},
		"auditor":        {{Role: workbenchAudit, Scope: alpha}},
		"workspace-only": {{Role: workbenchWorkspaceAdmin, Scope: Scope{WorkspaceID: "beta"}}},
		"root":           {{Role: workbenchSuperadmin}},
	})
	admin.AgentResourcePolicyHostApprovals = resourceNodeAdmin("worker").AgentResourcePolicyHostApprovals
	f = f.withReleaseAdmin(admin)
	p := basicPolicy()
	p.ModelRequestBudget = 100
	f.project("alpha", p, p, fixtureQA, fixtureOther)
	f.project("beta", p, p, fixtureQA, fixtureOther)
	return f
}

func testAgentResourcePackageCreate(key string, settings AgentResourceSettings) map[string]any {
	return map[string]any{"kind": "skill", "settings": settings, "change_reason_code": "initial", "idempotency_key": key}
}

func testAgentResourceBinaryRequest(f fixture, want int, method, path, actor, token string, data []byte, headers http.Header) wireResponse {
	f.t.Helper()
	r, err := http.NewRequest(method, f.base+"/v1"+path, bytes.NewReader(data))
	if err != nil {
		f.t.Fatal(err)
	}
	r.Header.Set("Content-Type", agentResourceBinaryType)
	if actor != "" {
		releaseTestActor(actor)(r)
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	for key, values := range headers {
		r.Header[key] = values
	}
	client := &http.Client{Timeout: 5 * time.Second}
	w, err := client.Do(r)
	if err != nil {
		f.t.Fatal(err)
	}
	defer w.Body.Close()
	body, err := io.ReadAll(w.Body)
	if err != nil || w.StatusCode != want {
		f.t.Fatalf("%s %s returned %d %s (%v), want %d", method, path, w.StatusCode, body, err, want)
	}
	if want == http.StatusOK && (w.Header.Get("Content-Type") != agentResourceBinaryType ||
		w.Header.Get("Cache-Control") != "no-store" || w.Header.Get("Content-Length") != strconv.Itoa(len(body))) {
		f.t.Fatalf("unexpected binary headers: %v", w.Header)
	}
	return wireResponse{code: w.StatusCode, body: body}
}

func TestAgentResourcePackageRegistryPostgres(t *testing.T) {
	f := testAgentResourcePackageFixture(t)
	data := []byte{0x00, 0xff, 0x11, '\r', '\n'}
	settings := testAgentResourcePackageSettings(data)
	create := testAgentResourcePackageCreate("package", settings)
	checkFault(t, f.want(403, "POST", alphaAgentResourcesPath, testAdmin, "", create), "forbidden")
	checkFault(t, f.releaseWant(400, "POST", alphaAgentResourcesPath, "author", agentResourceTestCreate("harness-package", settings)), "invalid_request")
	created := unpack[createdAgentResource](t, f.releaseWant(201, "POST", alphaAgentResourcesPath, "author", create))
	if !created.Draft.ReviewRequired || created.Draft.Settings.Package.SHA256 != settings.Package.SHA256 {
		t.Fatalf("initial draft lacks package settings or dual approval: %+v", created.Draft)
	}
	path := alphaAgentResourcesPath + "/" + created.Resource.ResourceID
	digest := settings.Package.Attachments[0].SHA256
	uploadPath := path + "/draft/attachments/" + digest + "?expected_draft_version=1"
	checkFault(t, f.want(403, "PUT", path+"/draft", testAdmin, "", agentResourceTestPut(0, 1, agentResourceTestSettings("plain"))), "forbidden")
	checkFault(t, f.want(403, "POST", path+"/draft/preflight", testAdmin, "", map[string]int{"expected_draft_version": 1}), "forbidden")
	before := unpack[AgentResourcePreflight](t, f.releaseWant(200, "POST", path+"/draft/preflight", "author", map[string]int{"expected_draft_version": 1}))
	if before.DraftVersion != 1 || len(before.Blockers) != 1 || before.Blockers[0].Code != "resource_attachment_missing" ||
		before.Blockers[0].Field != "/settings/package/attachments/0/sha256" {
		t.Fatalf("missing declared attachment preflight: %+v", before)
	}
	checkFault(t, testAgentResourceBinaryRequest(f, 404, "PUT", strings.Replace(uploadPath, alphaAgentResourcesPath, betaAgentResourcesPath, 1), "root", "", data, nil), "not_found")
	checkFault(t, testAgentResourceBinaryRequest(f, 403, "PUT", uploadPath, "auditor", "", data, nil), "forbidden")
	checkFault(t, testAgentResourceBinaryRequest(f, 403, "PUT", uploadPath, "", testAdmin, data, nil), "forbidden")
	checkFault(t, testAgentResourceBinaryRequest(f, 400, "PUT", uploadPath, "author", "", data, http.Header{"Content-Encoding": {"gzip"}}), "invalid_request")
	checkFault(t, testAgentResourceBinaryRequest(f, 409, "PUT", uploadPath, "author", "", []byte("wrong"), nil), "resource_digest_mismatch")
	testAgentResourceBinaryRequest(f, 204, "PUT", uploadPath, "author", "", data, nil)
	testAgentResourceBinaryRequest(f, 204, "PUT", uploadPath, "author", "", data, nil)

	other := unpack[createdAgentResource](t, f.releaseWant(201, "POST", alphaAgentResourcesPath, "author", testAgentResourcePackageCreate("second-package", settings)))
	otherPath := alphaAgentResourcesPath + "/" + other.Resource.ResourceID
	otherPreflight := unpack[AgentResourcePreflight](t, f.releaseWant(200, "POST", otherPath+"/draft/preflight", "author", map[string]int{"expected_draft_version": 1}))
	if len(otherPreflight.Blockers) != 1 || otherPreflight.Blockers[0].Code != "resource_attachment_missing" {
		t.Fatal("a shared blob incorrectly verified another draft's attachment")
	}
	testAgentResourceBinaryRequest(f, 204, "PUT", otherPath+"/draft/attachments/"+digest+"?expected_draft_version=1", "author", "", data, nil)
	checkFault(t, f.releaseWant(409, "POST", path+"/draft/approve", "reviewer", map[string]any{
		"expected_draft_version": 1, "preflight_id": before.PreflightID,
	}), "version_conflict")
	after := unpack[AgentResourcePreflight](t, f.releaseWant(200, "POST", path+"/draft/preflight", "author", map[string]int{"expected_draft_version": 1}))
	if after.DraftVersion != 2 || after.PreflightID == before.PreflightID || len(after.Blockers) != 0 {
		t.Fatalf("upload failed to invalidate the prior preflight: %+v", after)
	}
	checkFault(t, testAgentResourceBinaryRequest(f, 409, "PUT", uploadPath, "author", "", data, nil), "version_conflict")
	checkFault(t, f.want(403, "POST", path+"/publish", testAdmin, "", agentResourceTestPublish(2, "anonymous")), "forbidden")
	checkFault(t, f.releaseWant(409, "POST", path+"/publish", "author", agentResourceTestPublish(2, "unreviewed")), "invalid_state")
	settings.Name = "Edited display name"
	f.releaseWant(200, "PUT", path+"/draft", "editor", agentResourceTestPut(0, 2, settings))
	p := unpack[AgentResourcePreflight](t, f.releaseWant(200, "POST", path+"/draft/preflight", "editor", map[string]int{"expected_draft_version": 3}))
	if len(p.Blockers) != 0 {
		t.Fatalf("metadata edit lost the unchanged attachment: %+v", p)
	}
	approve := map[string]any{"expected_draft_version": 3, "preflight_id": p.PreflightID}
	for _, actor := range []string{"author", "editor"} {
		checkFault(t, f.releaseWant(403, "POST", path+"/draft/approve", actor, approve), "forbidden")
	}
	f.releaseWant(200, "POST", path+"/draft/approve", "reviewer", approve)
	checkFault(t, f.releaseWant(403, "POST", path+"/publish", "root", agentResourceTestPublish(3, "wrong-publisher")), "forbidden")
	publish := agentResourceTestPublish(3, "publish")
	first := f.releaseWant(200, "POST", path+"/publish", "author", publish)
	if again := f.releaseWant(200, "POST", path+"/publish", "author", publish); !bytes.Equal(first.body, again.body) {
		t.Fatal("publish replay changed the version response")
	}
	downloadPath := path + "/versions/1/attachments/" + digest
	if got := testAgentResourceBinaryRequest(f, 200, "GET", downloadPath, "author", "", nil, nil); !bytes.Equal(got.body, data) {
		t.Fatal("admin download changed attachment bytes")
	}
	checkFault(t, testAgentResourceBinaryRequest(f, 403, "GET", downloadPath, "auditor", "", nil, nil), "forbidden")
	checkFault(t, testAgentResourceBinaryRequest(f, 404, "GET", downloadPath, "workspace-only", "", nil, nil), "not_found")
	checkFault(t, testAgentResourceBinaryRequest(f, 404, "GET", strings.Replace(downloadPath, alphaAgentResourcesPath, betaAgentResourcesPath, 1), "root", "", nil, nil), "not_found")
	checkFault(t, testAgentResourceBinaryRequest(f, 400, "GET", downloadPath, "author", "", nil, http.Header{"Range": {"bytes=0-1"}}), "invalid_request")

	db := f.releaseDB()
	var blobs, uploads int
	if err := db.QueryRow(`SELECT count(*) FROM gateway_agent_resource_blobs`).Scan(&blobs); err != nil || blobs != 1 {
		t.Fatalf("content addressing stored %d blobs: %v", blobs, err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM gateway_audit WHERE action='agent_resource.attachment.upload'
		AND outcome='ok' AND resource_id=$1 AND draft_version=1 AND change_reason_code='initial'`, created.Resource.ResourceID).
		Scan(&uploads); err != nil || uploads != 1 {
		t.Fatalf("successful upload audit count = %d: %v", uploads, err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	op := operation{tx: tx, ctx: context.Background()}
	ready := agentresources.ReadyPackage{WorkspaceID: "alpha", ProjectID: fixtureQA, PackageRequirement: agentresources.PackageRequirement{
		Ref: agentresources.Ref{ResourceID: created.Resource.ResourceID, Revision: 1}, HostType: "codex", PackageSHA256: settings.Package.SHA256,
	}}
	capabilities := agentresources.Capabilities{PackageHosts: []string{"codex"}, ReadyPackages: []agentresources.ReadyPackage{ready}}
	node := Node{Projects: []NodeProject{{"alpha", fixtureQA}, {"beta", fixtureQA}}}
	if err := op.validateAgentResourcePackageCapabilities(node, &capabilities); err != nil {
		t.Fatal(err)
	}
	capabilities.ReadyPackages[0].WorkspaceID = "beta"
	if err := op.validateAgentResourcePackageCapabilities(node, &capabilities); err != errNotFound {
		t.Fatalf("another Project resolved a private ready package: %v", err)
	}
	capabilities.ReadyPackages[0] = ready
	capabilities.ReadyPackages[0].PackageSHA256 = strings.Repeat("0", 64)
	var fault *apiError
	if err := op.validateAgentResourcePackageCapabilities(node, &capabilities); !errors.As(err, &fault) || fault.status != 400 {
		t.Fatalf("published digest mismatch returned %v", err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO gateway_agent_resource_revocations (resource_id,revision,revocation) VALUES ($1,1,'{}')`, created.Resource.ResourceID); err != nil {
		t.Fatal(err)
	}
	testAgentResourceBinaryRequest(f, 200, "GET", downloadPath, "author", "", nil, nil)
}

func TestAgentResourceAttemptAssetsPostgres(t *testing.T) {
	f := testAgentResourcePackageFixture(t)
	data := []byte("attachment bytes\x00")
	settings := testAgentResourcePackageSettings(data)
	settings.RequiredTools = []string{"records.read"}
	setTestAgentResourcePackageDigest(&settings)
	created := unpack[createdAgentResource](t, f.releaseWant(201, "POST", alphaAgentResourcesPath, "author", testAgentResourcePackageCreate("asset-package", settings)))
	ref := agentresources.Ref{ResourceID: created.Resource.ResourceID, Revision: 1}
	path := alphaAgentResourcesPath + "/" + ref.ResourceID
	digest := settings.Package.Attachments[0].SHA256
	testAgentResourceBinaryRequest(f, 204, "PUT", path+"/draft/attachments/"+digest+"?expected_draft_version=1", "author", "", data, nil)
	p := unpack[AgentResourcePreflight](t, f.releaseWant(200, "POST", path+"/draft/preflight", "author", map[string]int{"expected_draft_version": 1}))
	f.releaseWant(200, "POST", path+"/draft/approve", "reviewer", map[string]any{"expected_draft_version": 1, "preflight_id": p.PreflightID})
	f.releaseWant(200, "POST", path+"/publish", "reviewer", agentResourceTestPublish(1, "asset-package-release"))
	seedResourceGatewayModel(t, f, "alpha")
	a := resourceGatewayAgent(testAgent)
	a.Tools = []string{"records.read"}
	f.want(201, "POST", companyAgentCatalogPath, testAdmin, "", a)
	const assignmentPath = "/admin/workspaces/alpha/projects/" + fixtureQA + "/agents/" + testAgent
	f.want(200, "PUT", assignmentPath, testAdmin, "", map[string]any{
		"allow_project_customization": true,
		"agent_resource_delegation":   agentresources.Delegation{UseProjectSkills: true},
	})
	f.want(200, "PATCH", assignmentPath, testAdmin, "", map[string]any{
		"agent_resources": agentresources.Customization{
			HarnessRefs: []agentresources.Ref{}, ProjectSkillRefs: []agentresources.Ref{ref},
			ManualSkills: []agentresources.ManualSkill{},
		},
	})
	publishResourceTestAgents(t, f, Scope{WorkspaceID: "alpha", ProjectID: fixtureQA}, 0, testAgent)
	owner := f.key("alpha", fixtureQA).Token
	project := NodeProject{WorkspaceID: "alpha", ProjectID: fixtureQA}
	worker := resourceTestNode(f, "worker", project)
	f.want(200, "POST", "/nodes/worker/register", worker, "", resourceNodeReport(nil))
	otherToken := resourceTestNode(f, "other", project)
	db := f.releaseDB()
	extractAsset := func(a assignment) string {
		t.Helper()
		m := a.PolicyAgentResources
		if m == nil || !m.VerifyText() || len(m.InstructionLayers[1].Entries) != 1 {
			t.Fatalf("unexpected package manifest: %+v", m)
		}
		entry := m.InstructionLayers[1].Entries[0]
		if entry.Ref == nil || *entry.Ref != ref || entry.Package == nil {
			t.Fatalf("unexpected package pin: %+v", entry)
		}
		id := entry.Package.Attachments[0].AssetID
		if !validID(id) || id == digest {
			t.Fatalf("assignment did not provide an attempt-scoped asset ID: %q", id)
		}
		return id
	}
	assetPath := func(node string, a assignment, id string, lease int64) string {
		return fmt.Sprintf("/nodes/%s/attempts/%s/agent-resources/attachments/%s?lease_version=%d", node, a.AttemptID, id, lease)
	}
	msg := f.approveResourceMessage(owner, resourceTaskInput("first-package-task", testAgent), "records.read")
	id := f.invoke(owner, msg, nil)
	f.claim(204, "worker", worker, "no-package-yet")
	if got := f.adminTask(id); got.ReasonCode != reasonResourcePolicyHostNotReady {
		t.Fatalf("unexpected missing package reason: %+v", got)
	}
	f.beatWant(200, "/nodes/worker", worker, map[string]any{
		"agent_resource_capabilities": agentresources.Capabilities{
			ManifestVersions: []int{2}, ContentFormats: []string{"text/plain"}, MaxResolvedTextBytes: 32768,
			RuntimeCapabilities: []string{agentresources.LayeredLoad},
			PackageHosts:        []string{settings.Package.HostType},
			ReadyPackages: []agentresources.ReadyPackage{{
				WorkspaceID: "alpha", ProjectID: fixtureQA,
				PackageRequirement: agentresources.PackageRequirement{
					Ref: ref, HostType: settings.Package.HostType, PackageSHA256: settings.Package.SHA256,
				},
			}},
		},
	})
	first := f.claim(200, "worker", worker, "first-claim")
	asset := extractAsset(first)
	if replay := f.claim(200, "worker", worker, "first-claim"); extractAsset(replay) != asset {
		t.Fatal("replaying the same attempt changed its asset handle")
	}
	firstPath := assetPath("worker", first, asset, first.LeaseVersion)
	if got := testAgentResourceBinaryRequest(f, 200, "GET", firstPath, "", worker, nil, nil); !bytes.Equal(got.body, data) {
		t.Fatal("attempt download changed attachment bytes")
	}
	checkFault(t, testAgentResourceBinaryRequest(f, 404, "GET", assetPath("other", first, asset, first.LeaseVersion), "", otherToken, nil, nil), "not_found")
	checkFault(t, testAgentResourceBinaryRequest(f, 404, "GET", assetPath("worker", first, digest, first.LeaseVersion), "", worker, nil, nil), "not_found")
	checkFault(t, testAgentResourceBinaryRequest(f, 409, "GET", assetPath("worker", first, asset, first.LeaseVersion+1), "", worker, nil, nil), "stale_lease")
	f.cancelSeed(id)
	checkFault(t, testAgentResourceBinaryRequest(f, 409, "GET", firstPath, "", worker, nil, nil), "stale_lease")
	f.finishPublished("worker", worker, first, "cancelled", "")
	checkFault(t, testAgentResourceBinaryRequest(f, 409, "GET", firstPath, "", worker, nil, nil), "stale_lease")
	msg.MessageID = "next-package-task"
	f.invoke(owner, msg, nil)
	second := f.claim(200, "worker", worker, "second-claim")
	newAsset := extractAsset(second)
	if newAsset == asset {
		t.Fatal("a new attempt inherited the previous handle")
	}
	checkFault(t, testAgentResourceBinaryRequest(f, 404, "GET", assetPath("worker", second, asset, second.LeaseVersion), "", worker, nil, nil), "not_found")
	secondPath := assetPath("worker", second, newAsset, second.LeaseVersion)
	if _, err := db.Exec(`UPDATE gateway_node_projects SET project_id='` + fixtureOther + `' WHERE node_id='worker'`); err != nil {
		t.Fatal(err)
	}
	checkFault(t, testAgentResourceBinaryRequest(f, 404, "GET", secondPath, "", worker, nil, nil), "not_found")
	if _, err := db.Exec(`UPDATE gateway_node_projects SET project_id='` + fixtureQA + `' WHERE node_id='worker'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO gateway_agent_resource_revocations (resource_id,revision,revocation) VALUES ($1,1,'{}')`, ref.ResourceID); err != nil {
		t.Fatal(err)
	}
	checkFault(t, testAgentResourceBinaryRequest(f, 409, "GET", secondPath, "", worker, nil, nil), "stale_lease")
}
