package gateway

import (
	"database/sql"
	"encoding/json"
	"testing"

	"github.com/whippet/corgi/internal/agentresources"
)

func publishTestAgentResource(f fixture, collection, kind, body string) (string, agentresources.Ref) {
	settings := agentResourceTestSettings(body)
	settings.RequiredTools = []string{}
	request := agentResourceTestCreate(kind+"-creation", settings)
	request["kind"] = kind
	created := unpack[createdAgentResource](f.t, f.want(201, "POST", collection, testAdmin, "", request))
	id := created.Resource.ResourceID
	path := collection + "/" + id
	version := unpack[AgentResourceVersion](f.t, f.want(200, "POST", path+"/publish", testAdmin, "", agentResourceTestPublish(1, kind+"-publish")))
	return path, agentresources.Ref{ResourceID: id, Revision: version.Revision}
}

func TestAgentResourceResolutionPostgres(t *testing.T) {
	f := newPostgresFixture(t).withReleaseAdmin(releaseTestAdmin(map[string][]RoleAssignment{
		policyTestAuthor: {{Role: workbenchSuperadmin}}, policyTestReviewer: {{Role: workbenchSuperadmin}},
		"alpha": {{Role: workbenchWorkspaceAdmin, Scope: Scope{WorkspaceID: "alpha"}}},
	}))
	policy := basicPolicy()
	policy.ModelRequestBudget = 100
	f.project("alpha", policy, policy, fixtureQA)
	f.project("beta", policy, policy, fixtureQA)
	admin := "alpha"
	consumer := f.key("alpha", fixtureQA).Token
	const agentID = "resource-resolution"
	const company = "/admin/company-agents/" + agentID
	const assignment = "/admin/workspaces/alpha/projects/" + fixtureQA + "/agents/" + agentID
	policyPath, harness := agentResourcePolicyTestResource(f, platformAgentResourcesPath, "harness", "policy", "Use approved summary rules.")
	rule := agentResourcePolicyTestOverride(fixtureQA, agentresources.PlatformPolicyOptional, 1)
	rule.WorkspaceID = "alpha"
	agentResourcePolicyTestPublish(f, policyPath, f.releaseWant(200, "PUT", policyPath+"/draft", policyTestAuthor,
		agentResourcePolicyTestDraft(0, 0, rule)), "publish-harness-policy")
	projectPath, skill := publishTestAgentResource(f, alphaAgentResourcesPath, "skill", "Summarize in three fields.")
	_, foreign := publishTestAgentResource(f, betaAgentResourcesPath, "skill", "Other tenant content.")

	seedResourceGatewayModel(t, f, "alpha")
	f.want(201, "POST", companyAgentCatalogPath, testAdmin, "", resourceGatewayAgent(agentID))
	catalog := agentresources.Catalog{
		HarnessRefs: []agentresources.Ref{harness}, AllowedHarnessRefs: []agentresources.Ref{},
		RequiredSkillRefs: []agentresources.Ref{}, AllowedSkillRefs: []agentresources.Ref{},
		DefaultSkillRefs: []agentresources.Ref{}, ManualSkills: []agentresources.ManualSkill{},
	}
	f.want(200, "PATCH", company, testAdmin, "", map[string]any{
		"harness": "Manual catalog Harness.", "skills": []string{"notes.notice"}, "agent_resources": catalog,
	})
	a := unpack[CompanyAgent](t, f.want(200, "GET", company, testAdmin, "", nil))
	f.want(200, "PUT", assignment, testAdmin, "", map[string]any{
		"allow_project_customization": true,
		"agent_resource_delegation":   agentresources.Delegation{HarnessSupplement: true, UseProjectSkills: true},
	})
	selection := agentresources.Customization{
		HarnessRefs: []agentresources.Ref{}, ManualHarness: "Use Project vocabulary.",
		ProjectSkillRefs: []agentresources.Ref{foreign}, ManualSkills: []agentresources.ManualSkill{},
	}
	patch := map[string]any{"agent_resources": selection}
	checkFault(t, f.releaseWant(404, "PATCH", assignment, admin, patch), "not_found")
	selection.ProjectSkillRefs = []agentresources.Ref{skill}
	patch["agent_resources"] = selection
	s := unpack[WorkspaceAgentAssignment](t, f.releaseWant(200, "PATCH", assignment, admin, patch))
	preview := func(revision int64) *agentresources.PolicySnapshot {
		t.Helper()
		preflight := unpack[agentResourcePreview](t, f.releaseWant(200, "POST", assignment+"/agent-resources/preview", admin, map[string]int64{
			"agent_revision": a.Revision, "assignment_revision": revision,
		}))
		if preflight.PolicyResolution == nil || len(preflight.Blockers) != 0 {
			t.Fatalf("unexpected preview: %+v", preflight)
		}
		return preflight.PolicyResolution
	}
	m := preview(s.Revision)
	entries := m.Resolution.InstructionLayers[1].Entries
	if len(entries) != 4 || entries[0].Ref == nil || *entries[0].Ref != harness ||
		entries[1].Source != "catalog_harness" || entries[2].Source != "assignment_harness" ||
		entries[3].Ref == nil || *entries[3].Ref != skill || entries[3].Trust != "project" {
		t.Fatalf("unexpected composition: %+v", entries)
	}
	usage := unpack[agentResourceUsagePage](t, f.want(200, "GET", projectPath+"/usage?revision=1", testAdmin, "", nil))
	if usage.Total != 1 || len(usage.Usage) != 1 || usage.Usage[0].Target.AgentID != a.ID ||
		len(usage.Usage[0].Fields) != 1 || usage.Usage[0].Fields[0] != "/customization/agent_resources/project_skill_refs/0" {
		t.Fatalf("unexpected usage: %+v", usage)
	}
	usagePath := projectPath + "/usage?revision=1"
	readUsage := func() agentResourceUsagePage {
		return unpack[agentResourceUsagePage](t, f.releaseWant(200, "GET", usagePath, policyTestReviewer, nil))
	}
	if before := readUsage(); before.Total != 1 || len(before.Usage) != 1 {
		t.Fatalf("expected one usage before revocation: %+v", before)
	}
	f.revokeFixtureAction(f.releaseDB(), policyTestReviewer, workbenchSettingsRead, Scope{WorkspaceID: "alpha", ProjectID: fixtureQA})
	if after := readUsage(); after.Total != 0 || len(after.Usage) != 0 {
		t.Fatalf("resource usage includes the revoked Project: %+v", after)
	}

	publishResourceTestAgents(t, f, Scope{WorkspaceID: "alpha", ProjectID: fixtureQA}, 0, agentID)
	submitted := f.approveResourceMessage(consumer, resourceTaskInput("resource-snapshot-one", a.ID))
	id := f.invoke(consumer, submitted, nil)
	settings := agentResourceTestSettings("Summarize in four fields.")
	settings.RequiredTools = []string{}
	f.releaseWant(200, "PUT", projectPath+"/draft", admin, agentResourceTestPut(1, 0, settings))
	v2 := unpack[AgentResourceVersion](t, f.releaseWant(200, "POST", projectPath+"/publish", admin, agentResourceTestPublish(2, "publish-two")))
	if preview(s.Revision).PolicySnapshotDigest != m.PolicySnapshotDigest {
		t.Fatal("publishing a resource revision changed an existing pin")
	}
	selection.ProjectSkillRefs = []agentresources.Ref{{ResourceID: skill.ResourceID, Revision: v2.Revision}}
	patch["agent_resources"] = selection
	s = unpack[WorkspaceAgentAssignment](t, f.releaseWant(200, "PATCH", assignment, admin, patch))
	if updated := preview(s.Revision); updated.Resolution.InstructionLayers[1].Entries[3].Ref.Revision != 2 || updated.PolicySnapshotDigest == m.PolicySnapshotDigest {
		t.Fatalf("unexpected upgraded selection: %+v", updated)
	}
	if replay := f.invoke(consumer, submitted, nil); replay != id {
		t.Fatalf("submit replay returned %s, want %s", replay, id)
	}
	db, err := sql.Open("postgres", f.config.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var raw []byte
	if err := db.QueryRow("SELECT agent_snapshot FROM gateway_tasks WHERE id=$1", id).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var original CompanyAgentSnapshot
	if err := json.Unmarshal(raw, &original); err != nil {
		t.Fatal(err)
	}
	if original.ResourcePolicy == nil || original.ResourcePolicy.PolicySnapshotDigest != m.PolicySnapshotDigest ||
		original.Resources.Entries[3].TextBody != "Summarize in three fields." || len(original.Skills) != 1 {
		t.Fatalf("stored snapshot changed: %+v", original)
	}
}
