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
	f := postgresFixture(t)
	policy := basicPolicy("qa")
	f.project("alpha", policy, policy)
	f.project("beta", policy, policy)
	admin := f.key("alpha", RoleProjectAdmin).Token
	consumer := f.key("alpha", RoleProject, "qa").Token
	const agentID = "resource-resolution"
	const company = "/admin/company-agents/" + agentID
	const assignment = "/admin/projects/alpha/workspaces/qa/agents/" + agentID
	_, harness := publishTestAgentResource(f, platformAgentResourcesPath, "harness", "Use approved summary rules.")
	projectPath, skill := publishTestAgentResource(f, alphaAgentResourcesPath, "skill", "Summarize in three fields.")
	_, foreign := publishTestAgentResource(f, betaAgentResourcesPath, "skill", "Other tenant content.")

	f.addAgent(agentID, "work", routeNone, 0)
	catalog := agentresources.Catalog{
		HarnessRefs: []agentresources.Ref{harness}, AllowedHarnessRefs: []agentresources.Ref{},
		RequiredSkillRefs: []agentresources.Ref{}, AllowedSkillRefs: []agentresources.Ref{},
		DefaultSkillRefs: []agentresources.Ref{}, ManualSkills: []agentresources.ManualSkill{},
	}
	f.want(200, "PATCH", company, testAdmin, "", map[string]any{
		"harness": "Manual catalog Harness.", "skills": []string{"legacy.notice"}, "agent_resources": catalog,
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
	checkFault(t, f.want(404, "PATCH", assignment, admin, "", patch), "not_found")
	selection.ProjectSkillRefs = []agentresources.Ref{skill}
	patch["agent_resources"] = selection
	s := unpack[WorkspaceAgentAssignment](t, f.want(200, "PATCH", assignment, admin, "", patch))
	preview := func(revision int64) agentresources.Manifest {
		t.Helper()
		preflight := unpack[agentResourcePreview](t, f.want(200, "POST", assignment+"/agent-resources/preview", admin, "", map[string]int64{
			"agent_revision": a.Revision, "assignment_revision": revision,
		}))
		if preflight.Resolution == nil || len(preflight.Blockers) != 0 || !preflight.Resolution.VerifyText() {
			t.Fatalf("unexpected preview: %+v", preflight)
		}
		return *preflight.Resolution
	}
	m := preview(s.Revision)
	if len(m.Entries) != 4 || m.Entries[0].Ref == nil || *m.Entries[0].Ref != harness ||
		m.Entries[1].Source != "catalog_harness" || m.Entries[2].Source != "assignment_harness" ||
		m.Entries[3].Ref == nil || *m.Entries[3].Ref != skill || m.Entries[3].Trust != "project" {
		t.Fatalf("unexpected composition: %+v", m.Entries)
	}
	usage := unpack[agentResourceUsagePage](t, f.want(200, "GET", projectPath+"/usage?revision=1", admin, "", nil))
	if usage.Total != 1 || len(usage.Usage) != 1 || usage.Usage[0].Target.AgentID != a.ID ||
		len(usage.Usage[0].Fields) != 1 || usage.Usage[0].Fields[0] != "/customization/agent_resources/project_skill_refs/0" {
		t.Fatalf("unexpected usage: %+v", usage)
	}

	submitted := taskInput("resource-snapshot-one")
	submitted.AgentID = a.ID
	id := f.submit(consumer, submitted)
	settings := agentResourceTestSettings("Summarize in four fields.")
	settings.RequiredTools = []string{}
	f.want(200, "PUT", projectPath+"/draft", admin, "", agentResourceTestPut(1, 0, settings))
	v2 := unpack[AgentResourceVersion](t, f.want(200, "POST", projectPath+"/publish", admin, "", agentResourceTestPublish(2, "publish-two")))
	if preview(s.Revision).ManifestSHA256 != m.ManifestSHA256 {
		t.Fatal("publishing v2 silently changed the pinned v1")
	}
	selection.ProjectSkillRefs = []agentresources.Ref{{ResourceID: skill.ResourceID, Revision: v2.Revision}}
	patch["agent_resources"] = selection
	s = unpack[WorkspaceAgentAssignment](t, f.want(200, "PATCH", assignment, admin, "", patch))
	if updated := preview(s.Revision); updated.Entries[3].Ref.Revision != 2 || updated.ManifestSHA256 == m.ManifestSHA256 {
		t.Fatalf("unexpected upgraded selection: %+v", updated)
	}
	if replay := f.submit(consumer, submitted); replay != id {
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
	if original.Resources == nil || original.Resources.ManifestSHA256 != m.ManifestSHA256 ||
		original.Resources.Entries[3].TextBody != m.Entries[3].TextBody || len(original.Skills) != 1 {
		t.Fatalf("stored snapshot changed: %+v", original)
	}
}
