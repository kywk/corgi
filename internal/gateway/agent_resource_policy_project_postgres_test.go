package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
)

func projectResourceTestGateways(t *testing.T) (legacy, ready *Gateway) {
	t.Helper()
	f := newPostgresFixture(t)
	f.config.LeaseTTL = time.Minute
	admin := AdminConfig{Identity: func(r *http.Request) (AdminIdentity, error) {
		id := r.Header.Get("X-Project-Policy-Test-Actor")
		grant := RoleAssignment{Role: workbenchWorkspaceAdmin, Scope: Scope{WorkspaceID: "alpha"}}
		switch id {
		case "author":
		case "reviewer":
			grant.Role = workbenchSuperadmin
		case "workspace":
			grant.Scope.WorkspaceID = "qa"
		case "beta":
			grant.Scope.ProjectID = "beta"
		default:
			return AdminIdentity{}, nil
		}
		return AdminIdentity{Actor: Actor{Kind: "human", ID: id}, Assignments: []RoleAssignment{grant}}, nil
	}}
	legacy = openEnterprise(t, f.config, admin)
	admin.AgentResourcePolicyEnforcementEnabled = true
	return legacy, openEnterprise(t, f.config, admin)
}

func projectResourceTestRequest(t *testing.T, g *Gateway, status int, method, path, actor string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var data []byte
	if body != nil {
		var err error
		data, err = json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, "/v1"+path, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")
	if actor == "" {
		req.Header.Set("Authorization", "Bearer "+testAdmin)
	} else {
		req.Header.Set("X-Project-Policy-Test-Actor", actor)
	}
	res := httptest.NewRecorder()
	g.ServeHTTP(res, req)
	if res.Code != status {
		t.Fatalf("%s %s: got %d, want %d: %s", method, path, res.Code, status, res.Body)
	}
	return res
}

func projectResourceTestUnpack[T any](t *testing.T, res *httptest.ResponseRecorder) T {
	t.Helper()
	return unpack[T](t, wireResponse{res.Code, res.Body.Bytes()})
}

func projectResourceTestFault(t *testing.T, res *httptest.ResponseRecorder, code string) {
	t.Helper()
	checkFault(t, wireResponse{res.Code, res.Body.Bytes()}, code)
}

func projectResourceTestProject(t *testing.T, g *Gateway, id string) {
	t.Helper()
	p := basicPolicy("qa")
	path := "/admin/projects"
	projectResourceTestRequest(t, g, 201, "POST", path, "", map[string]any{"id": id, "name": id, "limits": p, "policy": p})
	projectResourceTestRequest(t, g, 200, "PUT", path+"/"+id+"/workspaces/qa", "", map[string]any{"name": "QA", "enabled": true})
}

func projectResourceTestAssignment(t *testing.T, g *Gateway, catalog *agentresources.Catalog) {
	t.Helper()
	input := map[string]any{
		"id": "reader", "name": "Reader", "enabled": true, "capability": "work", "model_route": "none",
		"tools": []string{}, "pricing": AgentPricing{Kind: "free"},
	}
	if catalog != nil {
		input["agent_resources"] = catalog
	}
	projectResourceTestRequest(t, g, 201, "POST", "/admin/company-agents", "", input)
	projectResourceTestRequest(t, g, 200, "PUT", "/admin/projects/alpha/workspaces/qa/agents/reader", "", map[string]any{
		"allow_project_customization": true, "agent_resource_delegation": agentresources.Delegation{SelectApprovedSkills: true},
	})
}

func projectResourceTestExec(t *testing.T, g *Gateway, query string, args ...any) {
	t.Helper()
	if _, err := g.db.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

func projectResourceTestVersions(t *testing.T, g *Gateway, id string) {
	t.Helper()
	projectResourceTestExec(t, g, `INSERT INTO gateway_agent_resources(id,kind,created_at) VALUES ($1,'skill',now())`, id)
	projectResourceTestExec(t, g, `INSERT INTO gateway_agent_resource_policy_current(resource_id,legacy_resource) VALUES ($1,true)`, id)
	for revision := 1; revision <= 2; revision++ {
		settings := AgentResourceSettings{
			Slug: id, Name: fmt.Sprintf("%s revision %d", id, revision), Description: fmt.Sprintf("purpose %d", revision),
			TextBody: "private instruction bytes", ContentFormat: "text/plain", RequiredTools: []string{},
		}
		data, err := json.Marshal(settings)
		if err != nil {
			t.Fatal(err)
		}
		projectResourceTestExec(t, g, `INSERT INTO gateway_agent_resource_versions
			(resource_id,revision,previous_revision,draft_version,settings,text_sha256,text_size_bytes,author,published_by,published_at,change_reason_code)
			VALUES ($1,$2,NULLIF($2::bigint-1,0),$2,$3,$4,$5,'{}','{}',now(),'fixture')`,
			id, revision, data, agentresources.Digest([]byte(settings.TextBody)), len(settings.TextBody))
	}
	projectResourceTestExec(t, g, `UPDATE gateway_agent_resources SET latest_revision=2 WHERE id=$1`, id)
}

func projectResourceTestPublish(t *testing.T, g *Gateway, id string, baseline agentresources.PlatformPolicyRule,
	overrides ...agentresources.PlatformPolicyProjectOverride) {
	t.Helper()
	ctx := context.Background()
	tx, now, err := g.transaction(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	actor := Actor{Kind: "human", ID: "reviewer", Role: workbenchSuperadmin}
	op := operation{ctx: ctx, tx: tx, now: now, gateway: g, actor: principal{AdminIdentity: AdminIdentity{Actor: actor}}}
	before, err := op.loadAgentResourcePolicy(id)
	if err != nil {
		t.Fatal(err)
	}
	revision := before.Revision + 1
	for _, override := range overrides {
		ruleJSON, _ := json.Marshal(override.Rule)
		if _, err := op.exec(`INSERT INTO gateway_agent_resource_policy_project_overrides(resource_id,policy_revision,project_id,rule)
			VALUES ($1,$2,$3,$4)`, id, revision, override.ProjectID, ruleJSON); err != nil {
			t.Fatal(err)
		}
	}
	ruleJSON, _ := json.Marshal(baseline)
	if _, err := op.exec(`INSERT INTO gateway_agent_resource_policy_versions
		(resource_id,revision,previous_revision,draft_version,baseline,author,published_by,published_at,reason,clear_emergency_disable_ids,preflight,review)
		VALUES ($1,$2,NULLIF($2::bigint-1,0),$2,$3,'{}','{}',$4,'fixture','{}','{}','{}')`, id, revision, ruleJSON, now); err != nil {
		t.Fatal(err)
	}
	if _, err := op.exec(`UPDATE gateway_agent_resource_policy_current SET revision=$2,draft_version=$2 WHERE resource_id=$1`, id, revision); err != nil {
		t.Fatal(err)
	}
	draft := storedAgentResourcePolicyDraft{agentResourcePolicyDraft: agentResourcePolicyDraft{ResourceID: id, Reason: "fixture",
		Settings: agentresources.PlatformPolicyRules{Baseline: baseline, ProjectOverrides: overrides}}}
	actorJSON, _ := json.Marshal(actor)
	if err := op.resetAgentResourcePolicySelections(before.Settings, draft, revision, actorJSON); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

const projectResourceTestEffective = "/admin/projects/alpha/effective-agent-resources"
const projectResourceTestMigration = "/admin/projects/alpha/agent-resource-policy-migration"

func TestProjectAgentResourcePolicySelectionPostgres(t *testing.T) {
	legacy, ready := projectResourceTestGateways(t)
	projectResourceTestProject(t, ready, "alpha")
	projectResourceTestProject(t, legacy, "beta")
	projectResourceTestAssignment(t, ready, nil)
	projectResourceTestVersions(t, ready, "allowed")
	projectResourceTestVersions(t, ready, "hidden")
	optional := agentresources.PlatformPolicyRule{State: agentresources.PlatformPolicyOptional, ResourceRevision: 1,
		AgentIDs: []string{"reader", "other-project-agent"}, Capabilities: []string{"work"}}
	blocked := agentresources.PlatformPolicyRule{State: agentresources.PlatformPolicyBlocked}
	required := agentresources.PlatformPolicyRule{State: agentresources.PlatformPolicyRequired, ResourceRevision: 1}
	projectResourceTestPublish(t, ready, "allowed", optional)
	projectResourceTestPublish(t, ready, "hidden", blocked,
		agentresources.PlatformPolicyProjectOverride{ProjectID: "beta", Rule: required})

	read := func(g *Gateway) projectResourcePage[effectiveProjectResource] {
		t.Helper()
		res := projectResourceTestRequest(t, g, 200, "GET", projectResourceTestEffective, "author", nil)
		if strings.Contains(res.Body.String(), "private instruction bytes") || strings.Contains(res.Body.String(), "other-project-agent") ||
			strings.Contains(res.Body.String(), "hidden") || strings.Contains(res.Body.String(), "beta") {
			t.Fatal("Project projection exposes hidden metadata or content")
		}
		return projectResourceTestUnpack[projectResourcePage[effectiveProjectResource]](t, res)
	}
	page := read(legacy)
	if page.Mode != "enforced" || page.Version != 1 || len(page.Resources) != 1 {
		t.Fatalf("unexpected list %+v", page)
	}
	row := page.Resources[0]
	if row.ResourceRevision != 1 || row.Name != "allowed revision 1" || row.Purpose != "purpose 1" ||
		row.ReasonCode != "delegated_optional" || !slices.Equal(row.AgentIDs, []string{"reader"}) {
		t.Fatalf("unexpected projection %+v", row)
	}
	projectResourceTestRequest(t, ready, 404, "GET", projectResourceTestEffective, "workspace", nil)
	projectResourceTestRequest(t, ready, 404, "GET", projectResourceTestEffective, "beta", nil)
	projectResourceTestRequest(t, ready, 404, "PUT", projectResourceTestEffective+"/hidden/selection", "author", nil)

	path := projectResourceTestEffective + "/allowed/selection"
	input := projectResourceSelectionInput{"off", 1, 0, "manual-choice"}
	first := projectResourceTestRequest(t, ready, 200, "PUT", path, "author", input)
	replay := projectResourceTestRequest(t, legacy, 200, "PUT", path, "author", input)
	if first.Body.String() != replay.Body.String() || first.Header().Get("ETag") != replay.Header().Get("ETag") ||
		first.Header().Get("ETag") != read(ready).Resources[0].ETag {
		t.Fatal("selection retry did not replay the committed choice across instances")
	}
	input.Reason = "different"
	projectResourceTestFault(t, projectResourceTestRequest(t, ready, 409, "PUT", path, "author", input), "version_conflict")
	projectResourceTestPublish(t, ready, "allowed", required)
	input.ExpectedPolicyVersion, input.ExpectedSelectionVersion = 2, 2
	projectResourceTestFault(t, projectResourceTestRequest(t, ready, 409, "PUT", path, "author", input), "resource_policy_selection_locked")
	projectResourceTestPublish(t, ready, "allowed", optional)
	row = read(ready).Resources[0]
	if row.Selection != "inherit" || row.SelectionVersion != 2 {
		t.Fatalf("required policy did not reset the selection: %+v", row)
	}
	input.ExpectedPolicyVersion = 3
	projectResourceTestRequest(t, ready, 200, "PUT", path, "author", input)
	projectResourceTestPublish(t, ready, "allowed", blocked)
	if rows := read(ready).Resources; len(rows) != 0 {
		t.Fatalf("blocked resource is visible: %+v", rows)
	}
	projectResourceTestPublish(t, ready, "allowed", optional)
	row = read(ready).Resources[0]
	if row.Selection != "inherit" || row.SelectionVersion != 4 {
		t.Fatalf("blocked policy did not reset the selection: %+v", row)
	}
}

func TestProjectAgentResourcePolicyMigrationPostgres(t *testing.T) {
	legacy, ready := projectResourceTestGateways(t)
	projectResourceTestProject(t, legacy, "alpha")
	projectResourceTestProject(t, legacy, "beta")
	projectResourceTestVersions(t, legacy, "live-skill")
	v1, v2 := agentresources.Ref{ResourceID: "live-skill", Revision: 1}, agentresources.Ref{ResourceID: "live-skill", Revision: 2}
	projectResourceTestAssignment(t, legacy, &agentresources.Catalog{
		HarnessRefs: []agentresources.Ref{}, AllowedHarnessRefs: []agentresources.Ref{}, RequiredSkillRefs: []agentresources.Ref{},
		AllowedSkillRefs: []agentresources.Ref{v1, v2}, DefaultSkillRefs: []agentresources.Ref{v1}, ManualSkills: []agentresources.ManualSkill{},
	})
	rule := agentresources.PlatformPolicyRule{State: agentresources.PlatformPolicyOptional, ResourceRevision: 1}
	projectResourceTestPublish(t, ready, "live-skill", rule)
	legacyPage := projectResourceTestUnpack[projectResourcePage[legacyProjectResource]](t,
		projectResourceTestRequest(t, ready, 200, "GET", projectResourceTestEffective, "author", nil))
	if legacyPage.Mode != "legacy" || len(legacyPage.Resources) != 1 || !slices.Equal(legacyPage.Resources[0].EligibleRevisions, []int64{1, 2}) {
		t.Fatalf("unexpected legacy projection %+v", legacyPage)
	}

	preview := func() projectResourceMigrationPreview {
		t.Helper()
		return projectResourceTestUnpack[projectResourceMigrationPreview](t, projectResourceTestRequest(t, ready,
			200, "POST", projectResourceTestMigration+"/preview", "reviewer", map[string]int{"expected_migration_version": 0}))
	}
	p := preview()
	if p.EligibleNodeCount != 0 || len(p.Blockers) != 1 || p.Blockers[0].Field != "/eligible_node_count" ||
		!slices.ContainsFunc(p.Changes, func(c projectResourceMigrationChange) bool { return c.Kind == "retained" && c.TargetRevision == 1 }) ||
		!slices.ContainsFunc(p.Changes, func(c projectResourceMigrationChange) bool {
			return c.Kind == "delegated_option" && slices.Equal(c.LegacyRevs, []int64{1, 2})
		}) {
		t.Fatalf("unexpected migration preview %+v", p)
	}
	previewPath := projectResourceTestMigration + "/preview/" + p.PreviewID
	projectResourceTestRequest(t, legacy, 200, "GET", previewPath+"?limit=1", "author", nil)
	projectResourceTestRequest(t, legacy, 404, "GET", strings.Replace(previewPath, "/alpha/", "/beta/", 1), "beta", nil)
	activatePath := projectResourceTestMigration + "/activate"
	input := projectResourceMigrationActivateInput{PreviewID: p.PreviewID, PreviewDigest: p.PreviewDigest,
		Version: 0, Reason: "reviewed", Key: "activate-once"}
	projectResourceTestRequest(t, ready, 403, "POST", activatePath, "reviewer", input)
	p = projectResourceTestUnpack[projectResourceMigrationPreview](t, projectResourceTestRequest(t, ready,
		200, "POST", projectResourceTestMigration+"/preview", "author", map[string]int{"expected_migration_version": 0}))
	input.PreviewID, input.PreviewDigest = p.PreviewID, p.PreviewDigest
	projectResourceTestFault(t, projectResourceTestRequest(t, ready, 409, "POST", activatePath, "reviewer", input),
		"resource_policy_runtime_unavailable")

	projectResourceTestExec(t, ready, `INSERT INTO gateway_nodes
		(id,name,kind,mode,model_route,pool_id,capacity,project_ids,token_hash,capabilities,heartbeat_at,agent_resource_capabilities)
		VALUES ('runner','Runner','worker','self_managed','none','shared',1,ARRAY['alpha'],sha256('fixture-runner'::bytea),ARRAY['work'],
			now(),'{"manifest_versions":[1],"content_formats":["text/plain"],"max_resolved_text_bytes":32768}')`)
	projectResourceTestPublish(t, ready, "live-skill", rule)
	projectResourceTestFault(t, projectResourceTestRequest(t, ready, 409, "POST", activatePath, "reviewer", input), "version_conflict")
	p = projectResourceTestUnpack[projectResourceMigrationPreview](t, projectResourceTestRequest(t, ready,
		200, "POST", projectResourceTestMigration+"/preview", "author", map[string]int{"expected_migration_version": 0}))
	if len(p.Blockers) != 0 || p.EligibleNodeCount != 1 {
		t.Fatalf("expected a compatible node: %+v", p)
	}
	input.PreviewID, input.PreviewDigest = p.PreviewID, p.PreviewDigest
	first := projectResourceTestRequest(t, ready, 200, "POST", activatePath, "reviewer", input)
	receipt := projectResourceTestUnpack[projectResourceMigrationActivation](t, first)
	if receipt.Mode != "enforced" || receipt.Version != 1 || receipt.Author.ID != "author" || receipt.ActivatedBy.ID != "reviewer" ||
		receipt.AuthorScope.ProjectID != "alpha" || receipt.ActivatedScope.ProjectID != "alpha" {
		t.Fatalf("unexpected activation %+v", receipt)
	}
	replay := projectResourceTestRequest(t, legacy, 200, "POST", activatePath, "reviewer", input)
	if replay.Body.String() != first.Body.String() {
		t.Fatal("activation receipt changed across Gateway instances")
	}
	input.Reason = "different"
	projectResourceTestFault(t, projectResourceTestRequest(t, ready, 409, "POST", activatePath, "reviewer", input), "idempotency_conflict")
}
