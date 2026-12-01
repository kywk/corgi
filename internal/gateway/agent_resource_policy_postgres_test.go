package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/whippet/corgi/internal/agentresources"
)

const (
	policyTestAuthor   = "person-author"
	policyTestEditor   = "person-editor"
	policyTestReviewer = "person-reviewer"
	policyTestAuditor  = "person-auditor"
	policyTestAgent    = "agent-summary"
)

func agentResourcePolicyPostgresFixture(t *testing.T) fixture {
	t.Helper()
	f := newPostgresFixture(t).withReleaseAdmin(releaseTestAdmin(map[string][]Grant{
		policyTestAuthor:   {{Role: RolePlatformAdmin}},
		policyTestEditor:   {{Role: RolePlatformAdmin}},
		policyTestReviewer: {{Role: RolePlatformAdmin}},
		policyTestAuditor:  {{Role: RoleAuditor}},
		"project-admin":    {{Role: RoleProjectAdmin, Scope: Scope{ProjectID: "project-c"}}},
		"scoped-platform":  {{Role: RolePlatformAdmin, Scope: Scope{ProjectID: "project-c"}}},
	}))
	policy := basicPolicy("qa")
	for _, projectID := range []string{"project-a", "project-b", "project-c"} {
		f.project(projectID, policy, policy)
	}
	f.addAgent(policyTestAgent, "work", routeNone, 0, "records.read")
	f.assignAgent("project-a", "qa", policyTestAgent)
	f.assignAgent("project-b", "qa", policyTestAgent)
	return f
}

func agentResourcePolicyTestResource(f fixture, collection, kind, key, text string, tools ...string) (string, agentresources.Ref) {
	f.t.Helper()
	settings := agentResourceTestSettings(text)
	settings.RequiredTools = append([]string{}, tools...)
	body := agentResourceTestCreate(key, settings)
	body["kind"] = kind
	created := unpack[createdAgentResource](f.t, f.want(201, "POST", collection, testAdmin, "", body))
	path := collection + "/" + created.Resource.ResourceID
	f.want(200, "POST", path+"/publish", testAdmin, "", agentResourceTestPublish(1, key))
	return path + "/policy", agentresources.Ref{ResourceID: created.Resource.ResourceID, Revision: 1}
}

func agentResourcePolicyTestDraft(base, expected int64, overrides ...agentresources.PlatformPolicyProjectOverride) map[string]any {
	rules := implicitAgentResourcePolicy("").Settings
	rules.ProjectOverrides = append(rules.ProjectOverrides, overrides...)
	return map[string]any{"base_revision": base, "expected_draft_version": expected, "reason": "scope-change", "settings": rules}
}

func agentResourcePolicyTestOverride(projectID string, state agentresources.PlatformPolicyState, revision int64) agentresources.PlatformPolicyProjectOverride {
	return agentresources.PlatformPolicyProjectOverride{
		ProjectID: projectID, Rule: agentresources.PlatformPolicyRule{State: state, ResourceRevision: revision},
	}
}

func agentResourcePolicyTestPreflight(f fixture, path string, version int64) agentResourcePolicyPreflight {
	f.t.Helper()
	return unpack[agentResourcePolicyPreflight](f.t,
		f.releaseWant(200, "POST", path+"/draft/preflight", policyTestAuthor, agentResourcePolicyPreflightInput{version}))
}

func agentResourcePolicyTestDecision(p agentResourcePolicyPreflight, key, reason string) map[string]any {
	body := map[string]any{"expected_draft_version": p.DraftVersion, "preflight_id": p.PreflightID, "preflight_digest": p.PreflightDigest}
	if key != "" {
		body["idempotency_key"] = key
	}
	if reason != "" {
		body["reason"] = reason
	}
	return body
}

func agentResourcePolicyTestPublish(f fixture, path string, draft wireResponse, key string) AgentResourcePolicy {
	f.t.Helper()
	d := unpack[agentResourcePolicyDraft](f.t, draft)
	p := agentResourcePolicyTestPreflight(f, path, d.DraftVersion)
	if len(p.Blockers) > 0 {
		f.t.Fatalf("unexpected policy blockers: %+v", p.Blockers)
	}
	f.releaseWant(200, "POST", path+"/draft/approve", policyTestReviewer, agentResourcePolicyTestDecision(p, "", "reviewed-impact"))
	return unpack[AgentResourcePolicy](f.t, f.releaseWant(200, "POST", path+"/publish", d.Author.ID, agentResourcePolicyTestDecision(p, key, "")))
}

func TestAgentResourcePolicyGovernancePostgres(t *testing.T) {
	f := agentResourcePolicyPostgresFixture(t)
	path, ref := agentResourcePolicyTestResource(f, platformAgentResourcesPath, "harness", "policy-governance", "Platform-only test instructions.", "records.read")
	initial := unpack[AgentResourcePolicy](t, f.releaseWant(200, "GET", path, policyTestAuditor, nil))
	if initial.Revision != 0 || initial.Settings.Baseline.State != agentresources.PlatformPolicyBlocked ||
		initial.Settings.ProjectOverrides == nil || initial.Settings.ClearEmergencyDisableIDs == nil || initial.ETag == "" {
		t.Fatalf("unexpected implicit policy: %+v", initial)
	}
	checkFault(t, f.releaseWant(404, "GET", path+"/draft", policyTestAuthor, nil), "not_found")
	checkFault(t, f.releaseWant(403, "GET", path+"/revisions", "project-admin", nil), "forbidden")
	checkFault(t, f.releaseWant(404, "GET", path+"/revisions", "scoped-platform", nil), "not_found")
	checkFault(t, f.releaseWant(403, "GET", path+"/draft", policyTestAuditor, nil), "forbidden")
	ownPath, _ := agentResourcePolicyTestResource(f, "/admin/projects/project-c/agent-resources", "harness", "project-owned", "Project-owned instructions.")
	checkFault(t, f.releaseWant(404, "GET", strings.Replace(ownPath, "/projects/project-c", "", 1), policyTestAuthor, nil), "not_found")

	a := agentResourcePolicyTestOverride("project-a", agentresources.PlatformPolicyRequired, 1)
	b := agentResourcePolicyTestOverride("project-b", agentresources.PlatformPolicyOptional, 1)
	body := agentResourcePolicyTestDraft(0, 0, a, b)
	checkFault(t, f.want(403, "PUT", path+"/draft", testAdmin, "", body), "forbidden")
	checkFault(t, f.releaseWant(400, "PUT", path+"/draft", policyTestAuthor, agentResourcePolicyTestDraft(0, 0, a, a)), "invalid_request")
	runAgentResourcePolicyMutationRace(t, f, "PUT", path+"/draft", policyTestAuthor, body, body)
	draft := unpack[agentResourcePolicyDraft](t, f.releaseWant(200, "PUT", path+"/draft", policyTestEditor, agentResourcePolicyTestDraft(0, 1, a, b)))
	p := agentResourcePolicyTestPreflight(f, path, draft.DraftVersion)
	if p.Impact.Required != 1 || p.Impact.Added == 0 || len(p.Blockers) != 0 {
		t.Fatalf("unexpected scope impact: %+v", p)
	}
	if again := agentResourcePolicyTestPreflight(f, path, draft.DraftVersion); again.PreflightID != p.PreflightID || again.PreflightDigest != p.PreflightDigest {
		t.Fatal("preflight replay changed its binding")
	}
	details := path + "/draft/preflight/" + p.PreflightID + "/impacts?limit=1"
	page := unpack[struct {
		Impacts []agentResourcePolicyImpact `json:"impacts"`
		Cursor  string                      `json:"next_cursor"`
	}](t, f.releaseWant(200, "GET", details, policyTestAuthor, nil))
	if len(page.Impacts) != 1 || page.Cursor == "" || page.Impacts[0].ProjectID != "project-a" {
		t.Fatalf("unexpected impact first page: %+v", page)
	}
	checkFault(t, f.releaseWant(400, "GET", details+"&cursor="+page.Cursor, policyTestReviewer, nil), "invalid_request")
	f.releaseWant(200, "GET", details+"&cursor="+page.Cursor, policyTestAuthor, nil)
	review := agentResourcePolicyTestDecision(p, "", "reviewed-impact")
	for _, editor := range []string{policyTestAuthor, policyTestEditor} {
		checkFault(t, f.releaseWant(403, "POST", path+"/draft/approve", editor, review), "forbidden")
	}
	accepted := f.releaseWant(200, "POST", path+"/draft/approve", policyTestReviewer, review)
	if replay := f.releaseWant(200, "POST", path+"/draft/approve", policyTestReviewer, review); !bytes.Equal(replay.body, accepted.body) {
		t.Fatal("review replay changed the receipt")
	}
	checkFault(t, f.releaseWant(403, "POST", path+"/publish", policyTestAuthor, agentResourcePolicyTestDecision(p, "third-person", "")), "forbidden")

	f.want(200, "PATCH", "/admin/company-agents/"+policyTestAgent, testAdmin, "", map[string]string{"name": "Scope revalidation fixture"})
	checkFault(t, f.releaseWant(409, "POST", path+"/publish", policyTestEditor, agentResourcePolicyTestDecision(p, "stale-review", "")), "version_conflict")
	refreshed := agentResourcePolicyTestPreflight(f, path, p.DraftVersion)
	if refreshed.DraftVersion != p.DraftVersion+1 || refreshed.PreflightDigest == p.PreflightDigest {
		t.Fatalf("changed assignment did not invalidate the review: %+v", refreshed)
	}
	f.releaseWant(200, "POST", path+"/draft/approve", policyTestReviewer, agentResourcePolicyTestDecision(refreshed, "", "reviewed-impact"))
	db := f.releaseDB()
	if _, err := db.Exec(`INSERT INTO gateway_admin_actors (id,issuer,subject) VALUES ($1,'fixture',$1)`, policyTestReviewer); err != nil {
		t.Fatal(err)
	}
	changeGrant := func(revoked bool) {
		t.Helper()
		f.want(204, "PUT", "/admin/actors/"+policyTestReviewer+"/grant-revocations", testAdmin, "", map[string]any{
			"role": RolePlatformAdmin, "scope": Scope{}, "revoked": revoked,
		})
	}
	changeGrant(true)
	checkFault(t, f.releaseWant(409, "POST", path+"/publish", policyTestEditor, agentResourcePolicyTestDecision(refreshed, "revoked-review", "")), "invalid_state")
	refreshed = agentResourcePolicyTestPreflight(f, path, refreshed.DraftVersion)
	changeGrant(false)
	f.releaseWant(200, "POST", path+"/draft/approve", policyTestReviewer, agentResourcePolicyTestDecision(refreshed, "", "reviewed-again"))
	publish1 := agentResourcePolicyTestDecision(refreshed, "publish-one", "")
	publish2 := agentResourcePolicyTestDecision(refreshed, "publish-two", "")
	winner, receipt := runAgentResourcePolicyMutationRace(t, f, "POST", path+"/publish", policyTestEditor, publish1, publish2)
	publish := []map[string]any{publish1, publish2}[winner]
	if replay := f.releaseWant(200, "POST", path+"/publish", policyTestEditor, publish); !bytes.Equal(replay.body, receipt.body) {
		t.Fatal("publish replay changed the receipt")
	}
	publish["preflight_digest"] = strings.Repeat("a", 64)
	checkFault(t, f.releaseWant(409, "POST", path+"/publish", policyTestEditor, publish), "idempotency_conflict")
	r1 := unpack[AgentResourcePolicy](t, receipt)
	if r1.Revision != 1 || r1.Review.Actor.ID != policyTestReviewer || r1.PublishedBy.ID != policyTestEditor ||
		r1.RuleForProject("project-c").State != agentresources.PlatformPolicyBlocked {
		t.Fatalf("unexpected published policy: %+v", r1)
	}
	if bytes.Contains(receipt.body, []byte("Platform-only test instructions.")) {
		t.Fatal("policy receipt included instructions")
	}
	if _, err := db.Exec(`UPDATE gateway_agent_resource_policy_versions SET reason='altered' WHERE resource_id=$1`, ref.ResourceID); err == nil {
		t.Fatal("published policy version was mutable")
	}
	if _, err := db.Exec(`INSERT INTO gateway_agent_resource_policy_project_overrides (resource_id,policy_revision,project_id,rule)
		VALUES ($1,1,'project-c','{"state":"blocked"}')`, ref.ResourceID); err == nil {
		t.Fatal("published Project override set was mutable")
	}

	if _, err := db.Exec(`INSERT INTO gateway_agent_resource_policy_selections
		(project_id,resource_id,policy_revision,selection_version,selection,actor,reason,updated_at)
		VALUES ('project-b',$1,1,1,'off','{"kind":"human","id":"project-admin"}','paused',now())`, ref.ResourceID); err != nil {
		t.Fatal(err)
	}
	r2 := agentResourcePolicyTestPublish(f, path, f.releaseWant(200, "PUT", path+"/draft", policyTestAuthor,
		agentResourcePolicyTestDraft(1, 0, a)), "lock-project-b")
	var selection string
	var selectionVersion int64
	if err := db.QueryRow(`SELECT selection,selection_version FROM gateway_agent_resource_policy_selections
		WHERE project_id='project-b' AND resource_id=$1`, ref.ResourceID).Scan(&selection, &selectionVersion); err != nil {
		t.Fatal(err)
	}
	if r2.Revision != 2 || selection != "inherit" || selectionVersion != 2 {
		t.Fatalf("policy revision %d did not reset Project selection: %s v%d", r2.Revision, selection, selectionVersion)
	}
	var events int
	if err := db.QueryRow(`SELECT count(*) FROM gateway_audit WHERE action='agent_resource_policy.publish'
		AND resource_id=$1 AND outcome='ok'`, ref.ResourceID).Scan(&events); err != nil || events != 2 {
		t.Fatalf("unexpected publication audit count %d: %v", events, err)
	}
	f.releaseWant(200, "GET", path+"/revisions?limit=1&before_revision=2", policyTestAuditor, nil)
	f.releaseWant(200, "GET", path+"/revisions/1", policyTestAuthor, nil)
}

func runAgentResourcePolicyMutationRace(t *testing.T, f fixture, method, path, actor string, a, b any) (int, wireResponse) {
	t.Helper()
	type result struct {
		wireResponse
		index int
		err   error
	}
	results := make(chan result, 2)
	for i, body := range []any{a, b} {
		go func() {
			out, err := f.exchange(method, path, "", "", body, releaseTestActor(actor))
			results <- result{out, i, err}
		}()
	}
	x, y := <-results, <-results
	if x.code != http.StatusOK {
		x, y = y, x
	}
	if x.err != nil || y.err != nil || x.code != http.StatusOK || y.code != http.StatusConflict {
		t.Fatalf("race %s %s did not yield one success: %+v, %+v", method, path, x, y)
	}
	checkFault(t, y.wireResponse, "version_conflict")
	return x.index, x.wireResponse
}

func TestAgentResourcePolicyImpactAndEmergencyPostgres(t *testing.T) {
	f := agentResourcePolicyPostgresFixture(t)
	path, _ := agentResourcePolicyTestResource(f, platformAgentResourcesPath, "harness", "protected-summary", "Protected summary instructions.", "records.read")
	a := agentResourcePolicyTestOverride("project-a", agentresources.PlatformPolicyRequired, 1)
	bad := a
	bad.Rule.ResourceRevision = 9
	p := testAgentResourcePolicyCandidate(f, path, 0, 0, bad)
	assertAgentResourcePolicyBlocker(t, p, "not_found", "/settings/project_overrides/0/rule/resource_revision")
	bad = a
	bad.Rule.AgentIDs = []string{"unknown-agent"}
	p = testAgentResourcePolicyCandidate(f, path, 0, p.DraftVersion, bad)
	assertAgentResourcePolicyBlocker(t, p, "not_found", "/settings/project_overrides/0/rule/agent_ids/0")
	bad = a
	bad.Rule.ToolAllowlist = &[]string{}
	p = testAgentResourcePolicyCandidate(f, path, 0, p.DraftVersion, bad)
	assertAgentResourcePolicyBlocker(t, p, "resource_policy_requirements_conflict", "/settings/project_overrides/0/rule/tool_allowlist")
	f.releaseWant(200, "POST", path+"/draft/reject", policyTestReviewer, agentResourcePolicyTestDecision(p, "", "tool-conflict"))
	checkFault(t, f.releaseWant(409, "POST", path+"/draft/preflight", policyTestAuthor, agentResourcePolicyPreflightInput{p.DraftVersion}), "invalid_state")
	agentResourcePolicyTestPublish(f, path, f.releaseWant(200, "PUT", path+"/draft", policyTestAuthor,
		agentResourcePolicyTestDraft(0, p.DraftVersion, a)), "protect-summary")
	otherPath, _ := agentResourcePolicyTestResource(f, platformAgentResourcesPath, "skill", "conflicting-skill", "Fixture skill.")
	bad.Rule.State = agentresources.PlatformPolicyOptional
	p = testAgentResourcePolicyCandidate(f, otherPath, 0, 0, bad)
	assertAgentResourcePolicyBlocker(t, p, "resource_policy_requirements_conflict", "/settings/project_overrides/0/rule/tool_allowlist")

	request := map[string]any{"scope": agentResourcePolicyDisableScope{Kind: "projects", ProjectIDs: []string{"project-a"}},
		"confirm": false, "reason": "incident", "idempotency_key": "disable-a"}
	checkFault(t, f.releaseWant(400, "POST", path+"/emergency-disable", policyTestAuthor, request), "invalid_request")
	request["confirm"] = true
	first := f.releaseWant(202, "POST", path+"/emergency-disable", policyTestAuthor, request)
	block := unpack[agentResourcePolicyDisable](t, first)
	if again := f.releaseWant(202, "POST", path+"/emergency-disable", policyTestAuthor, request); !bytes.Equal(again.body, first.body) {
		t.Fatal("emergency replay changed the receipt")
	}
	status := path + "/emergency-disables/" + block.DisableID
	checkFault(t, f.releaseWant(403, "GET", status, "project-admin", nil), "forbidden")
	progress := unpack[struct {
		Disable agentResourcePolicyDisable           `json:"disable"`
		Targets []agentResourcePolicyEmergencyTarget `json:"targets"`
	}](t, f.releaseWant(200, "GET", status, policyTestAuditor, nil))
	if progress.Disable.State != "active" || progress.Targets == nil || len(progress.Targets) != 0 {
		t.Fatalf("unexpected P1 emergency progress: %+v", progress)
	}
	restore := agentResourcePolicyTestDraft(1, 0)
	settings := restore["settings"].(agentresources.PlatformPolicyRules)
	settings.ClearEmergencyDisableIDs = []string{block.DisableID}
	restore["settings"] = settings
	draft := unpack[agentResourcePolicyDraft](t, f.releaseWant(200, "PUT", path+"/draft", policyTestAuthor, restore))
	p = agentResourcePolicyTestPreflight(f, path, draft.DraftVersion)
	assertAgentResourcePolicyBlocker(t, p, "resource_policy_requirements_conflict", "/settings/clear_emergency_disable_ids/0")
	restore["expected_draft_version"] = draft.DraftVersion
	settings.ProjectOverrides = []agentresources.PlatformPolicyProjectOverride{a}
	restore["settings"] = settings
	v := agentResourcePolicyTestPublish(f, path, f.releaseWant(200, "PUT", path+"/draft", policyTestAuthor, restore), "clear-incident")
	progress = unpack[struct {
		Disable agentResourcePolicyDisable           `json:"disable"`
		Targets []agentResourcePolicyEmergencyTarget `json:"targets"`
	}](t, f.releaseWant(200, "GET", status, policyTestAuditor, nil))
	if progress.Disable.State != "cleared" || progress.Disable.ClearedByPolicyRevision != v.Revision {
		t.Fatalf("reviewed publication did not clear the block: %+v", progress)
	}
}

func testAgentResourcePolicyCandidate(f fixture, path string, base, expected int64, override agentresources.PlatformPolicyProjectOverride) agentResourcePolicyPreflight {
	f.t.Helper()
	d := unpack[agentResourcePolicyDraft](f.t, f.releaseWant(200, "PUT", path+"/draft", policyTestAuthor,
		agentResourcePolicyTestDraft(base, expected, override)))
	return agentResourcePolicyTestPreflight(f, path, d.DraftVersion)
}

func assertAgentResourcePolicyBlocker(t *testing.T, p agentResourcePolicyPreflight, code, field string) {
	t.Helper()
	for _, blocker := range p.Blockers {
		if blocker.Code == code && blocker.Field == field {
			return
		}
	}
	t.Fatalf("expected %s at %s, got %+v", code, field, p.Blockers)
}

func TestAgentResourcePolicyMigrationPostgres(t *testing.T) {
	f := newPostgresFixture(t)
	db := f.releaseDB()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`CREATE TABLE gateway_schema_migrations (version integer PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		t.Fatal(err)
	}
	files, err := fs.ReadDir(migrations, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		version, err := strconv.Atoi(strings.TrimSuffix(file.Name(), ".sql"))
		if err != nil {
			t.Fatal(err)
		}
		if version >= 24 {
			break
		}
		sql, err := migrations.ReadFile("migrations/" + file.Name())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(string(sql)); err != nil {
			t.Fatalf("apply pre-policy migration %d: %v", version, err)
		}
		if _, err := tx.Exec(`INSERT INTO gateway_schema_migrations (version) VALUES ($1)`, version); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tx.Exec(`INSERT INTO gateway_agent_resources (id,kind,created_at) VALUES ('old-platform','skill',now())`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	g := &Gateway{db: db}
	if err := g.migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	migrated, now, err := g.transaction(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer migrated.Rollback()
	op := operation{ctx: ctx, tx: migrated, now: now, gateway: g}
	if _, err := op.exec(`INSERT INTO gateway_agent_resources (id,kind,created_at) VALUES ('new-platform','skill',now())`); err != nil {
		t.Fatal(err)
	}
	for id, legacy := range map[string]bool{"old-platform": true, "new-platform": false} {
		p, err := op.loadAgentResourcePolicy(id)
		if err != nil || p.LegacyResource != legacy || p.Revision != 0 ||
			p.Settings.Baseline.State != agentresources.PlatformPolicyBlocked {
			t.Fatalf("unexpected migrated resource %s: %+v, %v", id, p, err)
		}
	}
}

func TestAgentResourcePolicyManagementPrivacyPostgres(t *testing.T) {
	f := agentResourcePolicyPostgresFixture(t)
	const text = "Private platform harness."
	path, ref := agentResourcePolicyTestResource(f, platformAgentResourcesPath, "harness", "private-platform-harness", text)
	catalog := agentresources.Catalog{
		HarnessRefs: []agentresources.Ref{ref}, AllowedHarnessRefs: []agentresources.Ref{ref},
		RequiredSkillRefs: []agentresources.Ref{}, AllowedSkillRefs: []agentresources.Ref{},
		DefaultSkillRefs: []agentresources.Ref{}, ManualSkills: []agentresources.ManualSkill{},
	}
	company := "/admin/company-agents/" + policyTestAgent
	f.want(200, "PATCH", company, testAdmin, "", map[string]any{"agent_resources": catalog})
	a := unpack[CompanyAgent](t, f.want(200, "GET", company, testAdmin, "", nil))
	target := "/admin/projects/project-c/workspaces/qa/agents/" + policyTestAgent
	s := unpack[WorkspaceAgentAssignment](t, f.want(200, "PUT", target, testAdmin, "", map[string]any{"allow_project_customization": true}))
	input := map[string]any{
		"agent_revision": a.Revision, "assignment_revision": s.Revision,
		"assignment": map[string]any{"allow_project_customization": true},
	}
	before := f.releaseWant(200, "POST", target+"/agent-resources/preview", "project-admin", input)
	if !bytes.Contains(before.body, []byte(text)) {
		t.Fatal("legacy preview did not expose its authorized resource")
	}
	rule := agentResourcePolicyTestOverride("project-a", agentresources.PlatformPolicyRequired, 1)
	agentResourcePolicyTestPublish(f, path, f.releaseWant(200, "PUT", path+"/draft", policyTestAuthor,
		agentResourcePolicyTestDraft(0, 0, rule)), "restrict-to-project-a")
	after := f.releaseWant(200, "POST", target+"/agent-resources/preview", "project-admin", input)
	if bytes.Contains(after.body, []byte(text)) || bytes.Contains(after.body, []byte("project-a")) ||
		bytes.Contains(after.body, []byte(ref.ResourceID)) {
		t.Fatalf("preview exposed restricted contents or scope: %s", after.body)
	}
	p := unpack[agentResourcePreview](t, after)
	if p.Resolution != nil || len(p.Blockers) != 1 || p.Blockers[0].Code != "not_found" {
		t.Fatalf("unexpected privacy blocker: %+v", p)
	}
	consumer := f.key("project-c", RoleProject, "qa").Token
	inputTask := taskInput("legacy-p1-task")
	inputTask.AgentID = policyTestAgent
	id := f.submit(consumer, inputTask)
	var snapshot []byte
	if err := f.releaseDB().QueryRow(`SELECT agent_snapshot FROM gateway_tasks WHERE id=$1`, id).Scan(&snapshot); err != nil {
		t.Fatal(err)
	}
	var parsed CompanyAgentSnapshot
	if err := json.Unmarshal(snapshot, &parsed); err != nil || parsed.Resources == nil || parsed.Resources.ManifestVersion != agentresources.Version {
		t.Fatalf("P1 changed legacy task resolution: %v", err)
	}
}
