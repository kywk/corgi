package gateway

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestPostgresAgentLifecycle(t *testing.T) {
	const owner, purpose = "actor-oidc-fixture-owner", "整理測試筆記"
	const editor, admin, auditor, redacted, scoped = "lifecycle-editor", "catalog-admin", "audit-reader", "audit-metadata", "scoped-admin"
	host := releaseTestAdmin(map[string][]RoleAssignment{
		editor:   {{Role: workbenchSuperadmin}},
		admin:    {{Role: workbenchSuperadmin}},
		auditor:  {{Role: workbenchSuperadmin}},
		redacted: {{Role: workbenchAudit, Permissions: []string{PermissionAuditExport}}},
		scoped:   {{Role: workbenchWorkspaceAdmin, Scope: Scope{WorkspaceID: "fixture-scope"}}},
	})
	f := newPostgresFixture(t).withReleaseAdmin(host)
	db := f.releaseDB()
	seedReleaseFixtureModel(t, db)
	releaseExec(t, db, `INSERT INTO gateway_admin_actors (id,issuer,subject) VALUES ($1,'https://fixture.invalid','employee')`, owner)
	releaseExec(t, db, `INSERT INTO gateway_admin_actors (id,issuer,subject) VALUES ($1,'https://fixture.invalid','limited-admin')`, admin)
	f.want(204, "PUT", "/admin/actors/"+admin+"/grant-revocations", testAdmin, "", map[string]any{
		"permission": workbenchAgentWrite, "scope": Scope{}, "revoked": true, "reason": "fixture lifecycle access",
	})
	path := companyAgentCatalogPath + "/" + testAgent
	baseConfig := map[string]any{"name": "Fixture notes", "enabled": true, "capability": "notes", "model_route": routeNodeDirect,
		"provider_id": releaseFixtureProvider, "model_id": "assist", "model_requests": 1,
		"pricing": map[string]string{"kind": "free"}}
	direct := map[string]any{"id": testAgent}
	for field, value := range baseConfig {
		direct[field] = value
	}
	f.releaseWant(201, "POST", companyAgentCatalogPath, admin, direct)
	check := func(got *AgentLifecycle, wantOwner, wantPurpose string) {
		t.Helper()
		if got == nil || lifecycleString(got.OwnerActorID) != wantOwner || lifecycleString(got.Purpose) != wantPurpose {
			t.Fatal("unexpected projected lifecycle values")
		}
	}
	readAgent := func(actor string) CompanyAgent {
		return unpack[CompanyAgent](t, f.releaseWant(200, "GET", path, actor, nil))
	}
	readDraft := func(actor string, draft ReleaseDraft) ReleaseDraft {
		return unpack[ReleaseDraft](t, f.releaseWant(200, "GET", path+"/drafts/"+draft.DraftID, actor, nil))
	}
	create := func(status int, actor string, base int, settings any) wireResponse {
		return f.releaseWant(status, "POST", path+"/drafts", actor,
			map[string]any{"base_revision": base, "change_reason_code": "lifecycle_test", "settings": settings})
	}
	command := func(status int, actor string, draft ReleaseDraft, action string) wireResponse {
		return f.releaseWant(status, "POST", path+"/drafts/"+draft.DraftID+"/"+action, actor,
			map[string]int64{"expected_draft_version": draft.DraftVersion})
	}
	change := func(status int, actor string, draft ReleaseDraft, request map[string]any) wireResponse {
		request["expected_draft_version"] = draft.DraftVersion
		return f.releaseWant(status, "PATCH", path+"/drafts/"+draft.DraftID, actor, request)
	}
	assertRedacted := func(response wireResponse) {
		t.Helper()
		for _, value := range []string{`"lifecycle":`, `"lifecycle_change":`, `"lifecycle.owner_actor_id"`, `"lifecycle.purpose"`, owner, purpose} {
			if strings.Contains(string(response.body), value) {
				t.Fatal("response disclosed lifecycle data outside its grant")
			}
		}
	}
	check(readAgent(editor).Lifecycle, "", "")
	if got := readAgent(admin); !got.LifecycleSupported || got.Lifecycle != nil {
		t.Fatal("catalog must distinguish support from field authorization")
	}
	f.releaseWant(403, "GET", path, scoped, nil)
	stale := unpack[ReleaseDraft](t, create(201, admin, 1, baseConfig))
	direct["lifecycle"] = map[string]any{"owner_actor_id": owner, "purpose": purpose}
	f.releaseWant(400, "POST", companyAgentCatalogPath, editor, direct)
	settings := map[string]any{}
	for field, value := range baseConfig {
		settings[field] = value
	}
	settings["lifecycle"] = map[string]string{"owner_actor_id": "unknown-actor", "purpose": purpose}
	create(400, editor, 1, settings)
	settings["lifecycle"] = nil
	create(400, editor, 1, settings)
	settings["lifecycle"] = direct["lifecycle"]
	create(403, admin, 1, settings)
	create(403, scoped, 1, settings)
	f.want(403, "POST", path+"/drafts", testAdmin, "", map[string]any{"base_revision": 1, "change_reason_code": "bootstrap-test", "settings": settings})
	draft := unpack[ReleaseDraft](t, create(201, editor, 1, settings))
	check(readAgent(editor).Lifecycle, "", "")
	assertRedacted(f.releaseWant(200, "GET", path+"/drafts", admin, nil))
	assertRedacted(change(200, admin, draft, map[string]any{"settings": baseConfig}))
	change(409, editor, draft, map[string]any{"settings": settings})
	draft = readDraft(editor, draft)
	_, lifecycle := projectLifecycleSettings(draft.Settings, true)
	check(lifecycle, owner, purpose)
	assertRedacted(command(200, admin, draft, "preflight"))
	proof := unpack[ReleasePreflight](t, command(200, editor, draft, "preflight"))
	if len(proof.Changes) != 2 || proof.DraftVersion != 2 {
		t.Fatal("preflight did not contain both fields for the saved draft version")
	}
	assertRedacted(command(200, admin, draft, "publish"))
	// Reopen Gateway against the same database before reading the published values.
	f = f.withReleaseAdmin(host)
	if got := readAgent(editor); got.Revision != 2 {
		t.Fatal("published catalog revision did not persist")
	} else {
		check(got.Lifecycle, owner, purpose)
	}
	version := unpack[ReleaseRevision](t, f.releaseWant(200, "GET", path+"/revisions/2", auditor, nil))
	_, lifecycle = projectLifecycleSettings(version.Settings, true)
	check(lifecycle, owner, purpose)
	if version.Settings == nil || len(version.Preflight.Changes) != 2 {
		t.Fatal("authorized reader did not receive lifecycle settings and differences")
	}
	assertRedacted(f.releaseWant(200, "GET", path+"/revisions", redacted, nil))
	assertRedacted(f.releaseWant(200, "GET", path+"/revisions/2", admin, nil))
	change(403, admin, stale, map[string]any{"base_revision": 2})
	f.releaseWant(409, "DELETE", path, admin, nil)
	f.releaseWant(200, "PATCH", path, admin, map[string]string{"name": "Direct change"})
	directRevision := unpack[ReleaseRevision](t, f.releaseWant(200, "GET", path+"/revisions/3", editor, nil))
	if directRevision.ChangeReasonCode != "direct_write" || directRevision.Target.Scope != (Scope{}) {
		t.Fatalf("unexpected direct-write revision: %+v", directRevision)
	}
	check(readAgent(editor).Lifecycle, owner, purpose)
	inherited := unpack[ReleaseDraft](t, create(201, editor, 3, baseConfig))
	_, lifecycle = projectLifecycleSettings(inherited.Settings, true)
	check(lifecycle, owner, purpose)
	settings["lifecycle"] = map[string]any{"owner_actor_id": nil}
	cleared := unpack[ReleaseDraft](t, change(200, editor, inherited, map[string]any{"settings": settings}))
	_, lifecycle = projectLifecycleSettings(cleared.Settings, true)
	check(lifecycle, "", purpose)
	command(200, editor, cleared, "preflight")
	command(200, editor, cleared, "publish")
	check(readAgent(editor).Lifecycle, "", purpose)
	const restore = "/revisions/2/restore"
	restoreRequest := map[string]any{"base_revision": 4, "change_reason_code": "lifecycle_restore"}
	f.releaseWant(403, "POST", path+restore, admin, restoreRequest)
	restored := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", path+restore, editor, restoreRequest))
	command(200, editor, restored, "preflight")
	revision := unpack[ReleaseRevision](t, command(200, editor, restored, "publish"))
	if revision.Revision != 5 || revision.RestoredFromRevision != 2 {
		t.Fatal("historical values must be restored as a new revision")
	}
	check(readAgent(editor).Lifecycle, owner, purpose)
	assertRedacted(f.releaseWant(200, "GET", "/admin/audit/events?q="+testAgent, redacted, nil))
	assertRedacted(f.releaseWant(200, "GET", "/admin/audit", admin, nil))
	page := unpack[auditEventPage](t, f.releaseWant(200, "GET", "/admin/audit/events?action=revision.rollback&q="+testAgent, auditor, nil))
	if len(page.Events) != 1 {
		t.Fatal("missing rollback audit event")
	}
	event := page.Events[0]
	if event.At.IsZero() || event.Actor == nil || event.Actor.ID != editor || event.DraftID != restored.DraftID ||
		event.DraftVersion != restored.DraftVersion || event.ChangeReasonCode != "lifecycle_restore" || event.Revision != 5 ||
		event.LifecycleChange == nil || event.LifecycleChange.BaseRevision != 4 || event.LifecycleChange.Scope != (Scope{}) {
		t.Fatal("rollback audit is missing identity, authorization or version provenance")
	}
	changes := event.LifecycleChange.Changes
	if len(changes) != 1 || changes[0].Field != "lifecycle.owner_actor_id" || string(changes[0].Before) != "null" ||
		string(changes[0].After) != fmt.Sprintf("%q", owner) {
		t.Fatal("rollback audit did not record original and restored field values")
	}
	checkpoint := unpack[auditCheckpoint](t, f.releaseWant(201, "POST", "/admin/audit/exports", auditor,
		map[string]any{"scope": Scope{}, "query": map[string]string{"action": "revision.rollback"}}))
	export := "/admin/audit/exports/" + checkpoint.ID
	assertRedacted(f.releaseWant(200, "GET", export, redacted, nil))
	delivered := unpack[auditDelivery](t, f.releaseWant(200, "GET", export, auditor, nil))
	if len(delivered.Events) != 1 || delivered.Events[0].LifecycleChange == nil {
		t.Fatal("authorized audit export omitted lifecycle data")
	}
}

func lifecycleString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func TestDecodeAgentLifecycle(t *testing.T) {
	for _, raw := range []string{`null`, `{"owner_actor_id":1}`, `{"purpose":" "}`, `{"purpose":"\u0000"}`,
		`{"name":"example"}`, `{"purpose":"` + strings.Repeat("測", agentPurposeLimit+1) + `"}`} {
		if _, err := decodeAgentLifecycle(json.RawMessage(raw), AgentLifecycle{}); err == nil {
			t.Error("invalid lifecycle accepted")
		}
	}
	if _, err := decodeAgentLifecycle(json.RawMessage(`{"purpose":"`+strings.Repeat("測", agentPurposeLimit)+`"}`), AgentLifecycle{}); err != nil {
		t.Fatal("valid purpose at the limit was rejected")
	}
}
