package gateway

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

func TestAgentResourceLibraryPostgres(t *testing.T) {
	alpha := Scope{WorkspaceID: "alpha"}
	f := newPostgresFixture(t).withReleaseAdmin(releaseTestAdmin(map[string][]RoleAssignment{
		"root":            {{Role: workbenchSuperadmin}},
		"author":          {{Role: workbenchWorkspaceAdmin, Scope: alpha}},
		"editor":          {{Role: workbenchWorkspaceAdmin, Scope: alpha}},
		"reviewer":        {{Role: workbenchWorkspaceAdmin, Scope: alpha}},
		"second-reviewer": {{Role: workbenchSuperadmin}},
		"audit":           {{Role: workbenchAudit, Scope: alpha}},
		"operator":        {{Role: workbenchWorkspaceManager, Scope: alpha}},
		"workspace-admin": {{Role: workbenchWorkspaceAdmin, Scope: Scope{WorkspaceID: "beta"}}},
	}))
	p := Policy{}
	f.project("alpha", p, p, fixtureQA)
	f.project("beta", p, p, fixtureQA)
	t.Run("scoped resource library", func(t *testing.T) {
		f.t = t
		testScopedAgentResourceLibrary(t, f)
	})
	t.Run("governed publication", func(t *testing.T) {
		f.t = t
		testGovernedAgentResourceLibrary(t, f, alpha)
	})
}

const alphaAgentResourcesPath = "/admin/workspaces/alpha/projects/" + fixtureQA + "/agent-resources"
const betaAgentResourcesPath = "/admin/workspaces/beta/projects/" + fixtureQA + "/agent-resources"
const platformAgentResourcesPath = "/admin/agent-resources"

func agentResourceTestSettings(body string) AgentResourceSettings {
	return AgentResourceSettings{
		Slug: "summary", Name: "QA Summary", Description: "", ContentFormat: "text/plain",
		TextBody: body, RequiredTools: []string{"notes.read", "notes.search"},
	}
}

func agentResourceTestCreate(key string, settings AgentResourceSettings) map[string]any {
	return map[string]any{"kind": "harness", "settings": settings, "change_reason_code": "initial", "idempotency_key": key}
}

func agentResourceTestPut(base, expected int64, settings AgentResourceSettings) map[string]any {
	return map[string]any{"base_revision": base, "expected_draft_version": expected, "settings": settings, "change_reason_code": "edited"}
}

func agentResourceTestPublish(expected int64, key string) map[string]any {
	return map[string]any{"expected_draft_version": expected, "idempotency_key": key}
}

func testScopedAgentResourceLibrary(t *testing.T, f fixture) {
	const author = "author"
	checkFault(t, f.want(401, "GET", alphaAgentResourcesPath, "bad-key", "", nil), "unauthenticated")
	checkFault(t, f.releaseWant(404, "GET", alphaAgentResourcesPath, "workspace-admin", nil), "not_found")
	settings := agentResourceTestSettings(strings.Repeat("界", 10922) + "\r\n")
	create := agentResourceTestCreate("create-one", settings)
	issued := f.releaseWant(201, "POST", alphaAgentResourcesPath, author, create)
	created := unpack[createdAgentResource](t, issued)
	id := created.Resource.ResourceID
	path := alphaAgentResourcesPath + "/" + id
	digest := sha256.Sum256([]byte(settings.TextBody))
	if !validID(id) || created.Resource.Scope != "project" || created.Resource.ProjectID != fixtureQA ||
		created.Resource.LatestRevision != 0 || created.Draft.DraftVersion != 1 || created.Draft.ReviewRequired ||
		created.Draft.TextSizeBytes != 32768 || created.Draft.TextSHA256 != hex.EncodeToString(digest[:]) ||
		created.Draft.Settings.TextBody != settings.TextBody {
		t.Fatal("initial resource, draft or UTF-8 fingerprint differs from the create request")
	}
	if replay := f.releaseWant(201, "POST", alphaAgentResourcesPath, author, create); !bytes.Equal(issued.body, replay.body) {
		t.Fatal("create replay changed the response")
	}
	reordered := settings
	reordered.RequiredTools = []string{"notes.search", "notes.read"}
	checkFault(t, f.releaseWant(409, "POST", alphaAgentResourcesPath, author, agentResourceTestCreate("create-one", reordered)), "idempotency_conflict")
	tooLarge := settings
	tooLarge.TextBody += "!"
	overflow := unpack[map[string]AgentResourceProblem](t, f.releaseWant(413, "POST", alphaAgentResourcesPath, author, agentResourceTestCreate("large", tooLarge)))["error"]
	if overflow.Code != "resource_content_too_large" || overflow.Field != "/settings/text_body" ||
		overflow.LimitBytes != 32768 || overflow.ActualBytes == nil || *overflow.ActualBytes != 32769 {
		t.Fatalf("unexpected size error: %+v", overflow)
	}
	invalidText := agentResourceTestSettings("NUL\x00here")
	checkFault(t, f.releaseWant(400, "POST", alphaAgentResourcesPath, author, agentResourceTestCreate("nul", invalidText)), "invalid_request")
	short := agentResourceTestSettings("Same slug in each scope.\n")
	short.RequiredTools = []string{}
	invalidUnicode := agentResourceTestCreate("invalid-unicode", short)
	invalidUnicode["settings"] = json.RawMessage(`{"slug":"summary","name":"Summary","description":"","content_format":"text/plain","text_body":"\ud800","required_tools":[]}`)
	checkFault(t, f.releaseWant(400, "POST", alphaAgentResourcesPath, author, invalidUnicode), "invalid_request")
	f.releaseWant(201, "POST", alphaAgentResourcesPath, author, agentResourceTestCreate("create-two", short))
	f.want(201, "POST", betaAgentResourcesPath, testAdmin, "", agentResourceTestCreate("create-one", short))
	platform := unpack[createdAgentResource](t, f.want(201, "POST", platformAgentResourcesPath, testAdmin, "", agentResourceTestCreate("create-one", short)))
	if platform.Resource.Scope != "platform" || platform.Resource.ProjectID != "" {
		t.Fatalf("unexpected platform scope: %+v", platform.Resource)
	}
	checkFault(t, f.want(404, "GET", betaAgentResourcesPath+"/"+id+"/versions/invalid", testAdmin, "", nil), "not_found")
	checkFault(t, f.releaseWant(404, "GET", alphaAgentResourcesPath+"/"+platform.Resource.ResourceID, author, nil), "not_found")
	checkFault(t, f.releaseWant(403, "GET", path+"/draft", "audit", nil), "forbidden")
	query := "?limit=1&q=+SuMMaRy+"
	page := unpack[agentResourcePage](t, f.releaseWant(200, "GET", alphaAgentResourcesPath+query, "audit", nil))
	if len(page.Resources) != 1 || page.NextCursor == "" || page.Resources[0].ProjectID != fixtureQA {
		t.Fatalf("unexpected first page: %+v", page)
	}
	cursor := "&cursor=" + url.QueryEscape(page.NextCursor)
	next := unpack[agentResourcePage](t, f.releaseWant(200, "GET", alphaAgentResourcesPath+query+cursor, "audit", nil))
	if len(next.Resources) != 1 || next.NextCursor != "" || next.Resources[0].ResourceID == page.Resources[0].ResourceID {
		t.Fatalf("unexpected second page: %+v", next)
	}
	checkFault(t, f.want(400, "GET", betaAgentResourcesPath+query+cursor, testAdmin, "", nil), "invalid_request")
	checkFault(t, f.releaseWant(400, "GET", alphaAgentResourcesPath+query+cursor+"&status=active", author, nil), "invalid_request")

	start := make(chan struct{})
	results := make(chan wireResponse, 2)
	for _, name := range []string{"First edit", "Second edit"} {
		candidate := settings
		candidate.Name = name
		go func() {
			<-start
			response, err := f.exchange("PUT", path+"/draft", "", "", agentResourceTestPut(0, 1, candidate), releaseTestActor(author))
			if err != nil {
				response.body = []byte(err.Error())
			}
			results <- response
		}()
	}
	close(start)
	var saved int
	for range 2 {
		result := <-results
		switch result.code {
		case 200:
			saved++
		case 409:
			checkFault(t, result, "version_conflict")
		default:
			t.Fatalf("unexpected concurrent draft result: %d %s", result.code, result.body)
		}
	}
	if saved != 1 {
		t.Fatalf("draft CAS accepted %d updates, want one", saved)
	}
	publish := agentResourceTestPublish(2, "publish-one")
	first := f.releaseWant(200, "POST", path+"/publish", author, publish)
	version := unpack[AgentResourceVersion](t, first)
	if version.Revision != 1 || version.PreviousRevision != 0 || version.DraftVersion != 2 || version.Settings == nil ||
		version.Settings.TextBody != settings.TextBody || version.Status != "published" {
		t.Fatal("published revision did not preserve the draft")
	}
	checkFault(t, f.releaseWant(404, "GET", path+"/draft", author, nil), "not_found")
	checkFault(t, f.releaseWant(409, "POST", path+"/publish", "editor", publish), "version_conflict")
	checkFault(t, f.releaseWant(409, "POST", path+"/publish", author, agentResourceTestPublish(1, "publish-one")), "idempotency_conflict")
	for _, actor := range []string{"audit"} {
		metadata := unpack[AgentResourceVersion](t, f.releaseWant(200, "GET", path+"/versions/1", actor, nil))
		if metadata.Settings != nil || metadata.TextSHA256 != version.TextSHA256 {
			t.Fatalf("version projection for %s exposed settings or lost metadata", actor)
		}
	}
	checkFault(t, f.releaseWant(409, "PUT", path+"/draft", author, agentResourceTestPut(0, 0, short)), "version_conflict")
	draft := unpack[AgentResourceDraft](t, f.releaseWant(200, "PUT", path+"/draft", author, agentResourceTestPut(1, 0, short)))
	current := unpack[AgentResource](t, f.releaseWant(200, "GET", path, author, nil))
	if draft.DraftVersion != 3 || draft.BaseRevision != 1 || current.Name != version.Name {
		t.Fatal("closed draft counter or published display metadata changed unexpectedly")
	}
	f.releaseWant(200, "POST", path+"/publish", author, agentResourceTestPublish(3, "publish-two"))
	history := unpack[agentResourceVersionPage](t, f.releaseWant(200, "GET", path+"/versions?limit=1", author, nil))
	if len(history.Versions) != 1 || history.Versions[0].Revision != 2 || history.Versions[0].Settings != nil || history.NextBeforeRevision != 2 {
		t.Fatalf("unexpected version history: %+v", history)
	}
	previous := unpack[agentResourceVersionPage](t, f.releaseWant(200, "GET", path+"/versions?before_revision=2", author, nil))
	if len(previous.Versions) != 1 || previous.Versions[0].Revision != 1 || previous.NextBeforeRevision != 0 {
		t.Fatalf("unexpected previous revision page: %+v", previous)
	}
	archive := map[string]string{"change_reason_code": "retired", "idempotency_key": "archive-one"}
	archived := f.releaseWant(200, "POST", path+"/archive", author, archive)
	archivedResource := unpack[AgentResource](t, archived)
	if archivedResource.Archive == nil || archivedResource.Status != "archived" || archivedResource.LatestRevision != 2 {
		t.Fatalf("unexpected archived resource: %+v", archivedResource)
	}
	if replay := f.releaseWant(200, "POST", path+"/archive", author, archive); !bytes.Equal(archived.body, replay.body) {
		t.Fatal("archive replay changed the response")
	}
	if replay := f.releaseWant(200, "POST", path+"/publish", author, publish); !bytes.Equal(first.body, replay.body) {
		t.Fatal("publish replay changed the response after a second publication and archive")
	}
	checkFault(t, f.releaseWant(409, "PUT", path+"/draft", author, agentResourceTestPut(2, 0, short)), "resource_archived")
	checkFault(t, f.releaseWant(409, "POST", path+"/publish", author, agentResourceTestPublish(3, "publish-new")), "resource_archived")
	checkFault(t, f.releaseWant(409, "POST", path+"/archive", author, map[string]string{"change_reason_code": "retired", "idempotency_key": "new-archive"}), "resource_archived")
	checkAgentResourceLookup(t, f, id, version)
	audit := f.want(200, "GET", "/admin/audit?workspace_id=alpha&project_id="+fixtureQA+"&limit=200", testAdmin, "", nil)
	counts := map[string]int{}
	for _, e := range unpack[map[string][]AuditEvent](t, audit)["events"] {
		if e.ResourceID == id && e.Outcome == "ok" {
			counts[e.Action]++
			if e.ChangeReasonCode == "" || e.Actor == nil || e.Actor.Role != workbenchWorkspaceAdmin {
				t.Fatalf("resource audit is missing reason or scoped actor: %+v", e)
			}
		}
	}
	if counts["agent_resource.create"] != 1 || counts["agent_resource.publish"] != 2 || counts["agent_resource.archive"] != 1 ||
		bytes.Contains(audit.body, []byte("text_body")) {
		t.Fatalf("unexpected resource audit events: %v", counts)
	}
	events := unpack[auditEventPage](t, f.releaseWant(200, "GET", "/admin/audit/events?workspace_id=alpha&project_id="+fixtureQA+"&action=agent_resource.publish&outcome=ok&q="+
		url.QueryEscape(id), "audit", nil))
	if len(events.Events) != 2 || events.Events[0].ResourceID != id || events.Events[1].ResourceID != id {
		t.Fatalf("enterprise audit did not expose the resource metadata: %+v", events.Events)
	}
}

func checkAgentResourceLookup(t *testing.T, f fixture, id string, published AgentResourceVersion) {
	t.Helper()
	db := f.releaseDB()
	if _, err := db.Exec(`UPDATE gateway_agent_resource_versions SET settings=settings WHERE resource_id=$1 AND revision=1`, id); err == nil {
		t.Fatal("database allowed a published version update")
	}
	ctx := context.Background()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	op := operation{ctx: ctx, tx: tx}
	ref := AgentResourceReference{ResourceID: id, Revision: 1}
	if _, err := op.resolveAgentResourceVersion(Scope{ProjectID: fixtureQA, WorkspaceID: "beta"}, ref); err != errNotFound {
		t.Fatalf("cross-Project reference returned %v", err)
	}
	v, err := op.resolveAgentResourceVersion(Scope{ProjectID: fixtureQA, WorkspaceID: "alpha"}, ref)
	if err != nil || v.Settings == nil || v.Settings.TextBody != published.Settings.TextBody || v.ProjectID != fixtureQA ||
		v.Scope != "project" || v.Archive == nil || v.Revocation != nil || v.Kind != "harness" || v.Status != "published" {
		t.Fatalf("unexpected B2 lookup scope or lifecycle: scope=%s owner=%s status=%s err=%v", v.Scope, v.ProjectID, v.Status, err)
	}
	// B5 will record revocations separately, leaving the fixed version unchanged.
	if _, err := tx.ExecContext(ctx, `INSERT INTO gateway_agent_resource_revocations (resource_id,revision,revocation)
		VALUES ($1,1,$2)`, id, `{"actor":{"kind":"human","id":"root"},"at":"2026-01-01T00:00:00Z","change_reason_code":"emergency"}`); err != nil {
		t.Fatal(err)
	}
	v, err = op.resolveAgentResourceVersion(Scope{ProjectID: fixtureQA, WorkspaceID: "alpha"}, ref)
	if err != nil || v.Archive == nil || v.Revocation == nil || v.Status != "revoked" || v.Settings == nil || v.TextSHA256 != published.TextSHA256 {
		t.Fatalf("B2 lookup lost immutable metadata or revocation: status=%s err=%v", v.Status, err)
	}
}

func testGovernedAgentResourceLibrary(t *testing.T, f fixture, alpha Scope) {
	settings := agentResourceTestSettings("Named review required.\n")
	create := agentResourceTestCreate("before-governance", settings)
	created := unpack[createdAgentResource](t, f.want(201, "POST", alphaAgentResourcesPath, testAdmin, "", create))
	path := alphaAgentResourcesPath + "/" + created.Resource.ResourceID
	f.releaseWant(200, "PUT", "/admin/workspaces/alpha/projects/"+fixtureQA+"/release-governance", "root", map[string]bool{"enabled": true})
	checkFault(t, f.want(403, "POST", alphaAgentResourcesPath, testAdmin, "", create), "forbidden")
	f.want(201, "POST", platformAgentResourcesPath, testAdmin, "", agentResourceTestCreate("platform-governance-independent", settings))
	checkFault(t, f.want(403, "POST", path+"/publish", testAdmin, "", agentResourceTestPublish(1, "governed")), "forbidden")
	expected := func(version int64) map[string]int64 { return map[string]int64{"expected_draft_version": version} }
	checkFault(t, f.releaseWant(409, "POST", path+"/draft/preflight", "author", expected(1)), "invalid_state")
	draft := unpack[AgentResourceDraft](t, f.releaseWant(200, "PUT", path+"/draft", "author", agentResourceTestPut(0, 1, settings)))
	if !draft.ReviewRequired || draft.Author.ID != "author" || draft.Author.Kind != "human" {
		t.Fatalf("named adopter was not recorded: %+v", draft.Author)
	}
	f.releaseWant(200, "PUT", path+"/draft", "editor", agentResourceTestPut(0, 2, settings))
	preflight := f.releaseWant(200, "POST", path+"/draft/preflight", "author", expected(3))
	p := unpack[AgentResourcePreflight](t, preflight)
	if !p.ReviewRequired || p.DraftVersion != 3 || p.Blockers == nil || len(p.Blockers) != 0 {
		t.Fatalf("unexpected initial preflight: %+v", p)
	}
	if replay := f.releaseWant(200, "POST", path+"/draft/preflight", "author", expected(3)); !bytes.Equal(preflight.body, replay.body) {
		t.Fatal("unchanged preflight did not return its original result")
	}
	review := func(p AgentResourcePreflight) map[string]any {
		return map[string]any{"expected_draft_version": p.DraftVersion, "preflight_id": p.PreflightID}
	}
	checkFault(t, f.releaseWant(409, "POST", path+"/publish", "author", agentResourceTestPublish(3, "governed")), "invalid_state")
	for _, actor := range []string{"author", "editor"} {
		checkFault(t, f.releaseWant(403, "POST", path+"/draft/approve", actor, review(p)), "forbidden")
	}
	checkFault(t, f.releaseWant(404, "POST", path+"/draft/approve", "workspace-admin", review(p)), "not_found")
	rejection := f.releaseWant(200, "POST", path+"/draft/reject", "reviewer", review(p))
	if replay := f.releaseWant(200, "POST", path+"/draft/reject", "reviewer", review(p)); !bytes.Equal(rejection.body, replay.body) {
		t.Fatal("rejection replay changed")
	}
	checkFault(t, f.releaseWant(409, "POST", path+"/draft/approve", "reviewer", review(p)), "invalid_state")
	draft = unpack[AgentResourceDraft](t, f.releaseWant(200, "PUT", path+"/draft", "author", agentResourceTestPut(0, 3, settings)))
	if draft.State != "draft" || draft.Preflight != nil || draft.Review != nil {
		t.Fatalf("draft edit did not clear reviewed state: %s", draft.State)
	}
	p = unpack[AgentResourcePreflight](t, f.releaseWant(200, "POST", path+"/draft/preflight", "author", expected(4)))
	approval := unpack[AgentResourceReview](t, f.releaseWant(200, "POST", path+"/draft/approve", "reviewer", review(p)))
	if approval.Decision != "approved" || approval.Scope != alpha || approval.Actor.Role != workbenchWorkspaceAdmin {
		t.Fatalf("approval did not record the actual grant: %+v", approval)
	}
	db := f.releaseDB()
	if _, err := db.Exec(`INSERT INTO gateway_admin_actors (id,issuer,subject) VALUES ('reviewer','fixture','reviewer')`); err != nil {
		t.Fatal(err)
	}
	f.releaseWant(204, "PUT", "/admin/actors/reviewer/grant-revocations", "root", map[string]any{
		"permission": workbenchHarnessWrite, "scope": alpha, "revoked": true, "reason": "fixture-revocation",
	})
	checkFault(t, f.releaseWant(409, "POST", path+"/publish", "author", agentResourceTestPublish(4, "governed")), "invalid_state")
	refreshed := unpack[AgentResourcePreflight](t, f.releaseWant(200, "POST", path+"/draft/preflight", "author", expected(4)))
	if refreshed.DraftVersion != 5 || refreshed.PreflightID == p.PreflightID {
		t.Fatalf("revoked approval did not refresh preflight: %+v", refreshed)
	}
	checkFault(t, f.releaseWant(409, "POST", path+"/draft/approve", "second-reviewer", review(p)), "version_conflict")
	f.releaseWant(200, "POST", path+"/draft/approve", "second-reviewer", review(refreshed))
	published := unpack[AgentResourceVersion](t, f.releaseWant(200, "POST", path+"/publish", "second-reviewer", agentResourceTestPublish(5, "governed")))
	if published.Revision != 1 || published.Author.ID != "author" || published.PublishedBy.ID != "second-reviewer" ||
		published.Review == nil || published.Review.Scope != (Scope{}) || published.Review.Actor.Role != workbenchSuperadmin ||
		published.Settings == nil || published.Settings.TextBody != settings.TextBody {
		t.Fatalf("governed publication lost actor, review or settings for resource %s", published.ResourceID)
	}
}
