package gateway

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/whippet/corgi/internal/agentresources"
)

func testResourceCatalog() *agentresources.Catalog {
	return &agentresources.Catalog{
		HarnessRefs: []agentresources.Ref{}, AllowedHarnessRefs: []agentresources.Ref{}, RequiredSkillRefs: []agentresources.Ref{},
		AllowedSkillRefs: []agentresources.Ref{}, DefaultSkillRefs: []agentresources.Ref{}, ManualSkills: []agentresources.ManualSkill{},
	}
}

func TestAgentResourceReleaseCandidatePresence(t *testing.T) {
	target := ReleaseTarget{Scope: Scope{WorkspaceID: "alpha", ProjectID: fixtureQA}, AgentID: "resource-agent"}
	const delegated = `{"allow_project_customization":true,
		"agent_resource_delegation":{"harness_supplement":true,"select_approved_skills":true,"use_project_skills":false,"write_domain_instructions":true,"write_manual_skills":false},
		"customization":{"domain_instructions":"project context","skills":[],"agent_resources":{
			"harness_refs":[],"manual_harness":"保留換行\n","platform_skill_refs":[],"project_skill_refs":[],"manual_skills":[]}}}`
	active, err := decodeReleaseSettings(target, json.RawMessage(delegated))
	if err != nil || active.assignment == nil || active.assignment.Customization.Resources == nil ||
		active.assignment.Customization.Resources.PlatformSkillRefs == nil {
		t.Fatalf("decoding explicit empty platform selection: %+v, %v", active.assignment, err)
	}
	partial, err := decodeReleaseCandidate(target, json.RawMessage(`{"allow_project_customization":true}`), active)
	if err != nil || partial.assignment == nil || partial.assignment.Customization.Resources == nil ||
		partial.assignment.Customization.Resources.PlatformSkillRefs == nil ||
		partial.assignment.ResourceDelegation == nil || !partial.assignment.ResourceDelegation.SelectApprovedSkills {
		t.Fatalf("partial draft lost resource settings: %+v, %v", partial.assignment, err)
	}
	revoked, err := decodeReleaseCandidate(target, json.RawMessage(`{"allow_project_customization":true,
		"agent_resource_delegation":{"harness_supplement":true,"select_approved_skills":false,"use_project_skills":false,"write_domain_instructions":false,"write_manual_skills":false},
		"customization":{"domain_instructions":"project context"}}`), active)
	if err != nil || revoked.assignment == nil || revoked.assignment.Customization.Resources == nil ||
		revoked.assignment.Customization.DomainInstructions != "" ||
		revoked.assignment.Customization.Resources.PlatformSkillRefs != nil ||
		revoked.assignment.Customization.Resources.ManualHarness != "保留換行\n" || active.assignment.Customization.Resources.PlatformSkillRefs == nil {
		t.Fatalf("partial revocation changed the wrong settings: %+v, %v", revoked.assignment, err)
	}
	changes := releaseChanges(active.json(), revoked.json())
	if !slices.ContainsFunc(changes, func(c ReleaseChange) bool {
		return c.Field == "customization.agent_resources.platform_skill_refs" && string(c.Before) == "[]" && string(c.After) == "null"
	}) {
		t.Fatalf("revocation did not expose the cleared selection: %+v", changes)
	}
	for _, raw := range []string{
		`{"allow_project_customization":true,"agent_resource_delegation":null}`,
		`{"allow_project_customization":true,"agent_resource_delegation":{"harness_supplement":false,"select_approved_skills":false,"use_project_skills":true,"write_manual_skills":false}}`,
		`{"allow_project_customization":true,"customization":{"agent_resources":null}}`,
		`{"allow_project_customization":true,"customization":{"agent_resources":{"harness_refs":[],"manual_harness":"\uD800","platform_skill_refs":null,"project_skill_refs":[],"manual_skills":[]}}}`,
		`{"allow_project_customization":true,"customization":{"agent_resources":{"harness_refs":[],"manual_harness":"","project_skill_refs":[],"manual_skills":[]}}}`,
	} {
		_, err := decodeReleaseCandidate(target, json.RawMessage(raw), active)
		var fault *apiError
		if !errors.As(err, &fault) || fault.Code != "invalid_request" {
			t.Fatalf("expected invalid_request for %s, got %v", raw, err)
		}
	}
}

func TestAgentResourceDomainInstructionsResolution(t *testing.T) {
	const instructions = "Project vocabulary."
	assignment := WorkspaceAgentAssignment{
		AllowProjectCustomization: true,
		Customization:             AgentCustomization{DomainInstructions: instructions},
	}
	op := &operation{}
	resolved, err := op.resourceManifest(Project{}, assignment, nil, nil)
	if err != nil || len(resolved.manifest.Entries) != 0 || assignment.snapshot(1).DomainInstructions != "" {
		t.Fatalf("undelegated instructions resolved: %+v, %v", resolved.manifest, err)
	}
	assignment.ResourceDelegation = &agentresources.Delegation{WriteDomainInstructions: true}
	resolved, err = op.resourceManifest(Project{}, assignment, nil, nil)
	if err != nil || len(resolved.manifest.Entries) != 1 || resolved.manifest.Entries[0].TextBody != instructions ||
		assignment.snapshot(1).DomainInstructions != instructions {
		t.Fatalf("delegated instructions did not resolve: %+v, %v", resolved.manifest, err)
	}
}

func TestPostgresAgentResourcePersistence(t *testing.T) {
	f := postgresFixture(t)
	policy := basicPolicy()
	f.project("alpha", policy, policy, fixtureQA)
	projectAdmin := f.workspaceAdmin("alpha")
	seedReleaseFixtureModel(t, f.releaseDB(), "alpha")
	a := releaseFixtureAgent("resource-agent")
	catalogPath := companyAgentCatalogPath + "/" + a.ID
	assignmentPath := "/admin/workspaces/alpha/projects/" + fixtureQA + "/agents/" + a.ID
	a.Resources = testResourceCatalog()
	a.Resources.ManualSkills = []agentresources.ManualSkill{{ID: "manual", Name: "Manual", TextBody: "保留換行\n", RequiredTools: []string{}}}
	f.want(201, "POST", companyAgentCatalogPath, testAdmin, "", a)
	f.want(200, "PATCH", catalogPath, testAdmin, "", map[string]any{"name": "Renamed"})
	checkFault(t, f.want(400, "PATCH", catalogPath, testAdmin, "", map[string]any{"agent_resources": nil}), "invalid_request")
	version := unpack[ReleaseRevision](t, f.want(200, "GET", catalogPath+"/revisions/2", testAdmin, "", nil))
	settings := unpack[companyAgentConfig](t, wireResponse{body: version.Settings})
	if settings.Resources == nil || len(settings.Resources.ManualSkills) != 1 || settings.Resources.ManualSkills[0].TextBody != "保留換行\n" {
		t.Fatalf("catalog release lost its manually configured skill: %s", version.Settings)
	}

	delegation := agentresources.Delegation{HarnessSupplement: true, SelectApprovedSkills: true, WriteDomainInstructions: true}
	f.want(200, "PUT", assignmentPath, testAdmin, "", map[string]any{
		"allow_project_customization": true, "agent_resource_delegation": delegation,
	})
	custom := agentresources.Customization{
		HarnessRefs: []agentresources.Ref{}, ManualHarness: "Workspace supplement.", PlatformSkillRefs: []agentresources.Ref{},
		ProjectSkillRefs: []agentresources.Ref{}, ManualSkills: []agentresources.ManualSkill{},
	}
	f.want(200, "PATCH", assignmentPath, projectAdmin, "", map[string]any{"agent_resources": custom})
	f.want(200, "PATCH", assignmentPath, projectAdmin, "", map[string]any{"domain_instructions": "Project context", "skills": []string{}})
	got := unpack[WorkspaceAgentAssignment](t, f.want(200, "PUT", assignmentPath, testAdmin, "", map[string]any{"allow_project_customization": true}))
	if got.ResourceDelegation == nil || *got.ResourceDelegation != delegation || got.Customization.Resources == nil ||
		got.Customization.Resources.PlatformSkillRefs == nil || got.Customization.Resources.ManualHarness != custom.ManualHarness {
		t.Fatalf("assignment write lost configured values: %+v", got)
	}
	checkFault(t, f.want(409, "PUT", assignmentPath, testAdmin, "", map[string]any{"allow_project_customization": false}), "version_conflict")
	delegation.SelectApprovedSkills = false
	delegation.WriteDomainInstructions = false
	got = unpack[WorkspaceAgentAssignment](t, f.want(200, "PUT", assignmentPath, testAdmin, "", map[string]any{
		"allow_project_customization": true, "agent_resource_delegation": delegation,
	}))
	if got.Customization.DomainInstructions != "" || got.Customization.Skills == nil || got.Customization.Resources == nil ||
		got.Customization.Resources.PlatformSkillRefs != nil || got.Customization.Resources.ManualHarness != custom.ManualHarness {
		t.Fatalf("partial revocation did not restore inheritance: %+v", got.Customization.Resources)
	}
	checkFault(t, f.want(403, "PATCH", assignmentPath, projectAdmin, "", map[string]string{"domain_instructions": "New context"}), "policy_denied")
	version = unpack[ReleaseRevision](t, f.want(200, "GET", assignmentPath+"/revisions/4", testAdmin, "", nil))
	projection := unpack[releaseAssignmentSettings](t, wireResponse{body: version.Settings})
	if projection.ResourceDelegation == nil || *projection.ResourceDelegation != delegation || projection.Customization.DomainInstructions != "" ||
		projection.Customization.Resources == nil ||
		projection.Customization.Resources.PlatformSkillRefs != nil {
		t.Fatalf("assignment release lost revocation: %s", version.Settings)
	}
	got = unpack[WorkspaceAgentAssignment](t, f.want(200, "PUT", assignmentPath, testAdmin, "", map[string]any{
		"allow_project_customization": false, "agent_resource_delegation": agentresources.Delegation{},
	}))
	if got.AllowProjectCustomization || got.Customization.Resources != nil || got.Customization.DomainInstructions != "" || got.Customization.Skills != nil ||
		got.ResourceDelegation == nil || *got.ResourceDelegation != (agentresources.Delegation{}) {
		t.Fatalf("total revocation left customization: %+v", got)
	}
}

func TestPostgresAgentResourceGovernedRelease(t *testing.T) {
	const author, reviewer, projectAdmin = "config-author", "config-reviewer", "config-project-admin"
	f := newPostgresFixture(t).withReleaseAdmin(releaseTestAdmin(map[string][]RoleAssignment{
		author: {{Role: workbenchSuperadmin}}, reviewer: {{Role: workbenchSuperadmin}},
		policyTestAuthor: {{Role: workbenchSuperadmin}}, policyTestReviewer: {{Role: workbenchSuperadmin}},
		projectAdmin: {{Role: workbenchWorkspaceAdmin, Scope: Scope{WorkspaceID: "alpha"}}},
	}))
	policy := basicPolicy()
	f.project("alpha", policy, policy, fixtureQA)
	seedReleaseFixtureModel(t, f.releaseDB(), "alpha")
	a := releaseFixtureAgent("resource-agent")
	catalogPath := companyAgentCatalogPath + "/" + a.ID
	assignmentPath := "/admin/workspaces/alpha/projects/" + fixtureQA + "/agents/" + a.ID
	f.want(201, "POST", companyAgentCatalogPath, testAdmin, "", a)
	f.want(200, "PUT", assignmentPath, testAdmin, "", map[string]any{"allow_project_customization": true})

	const library = "/admin/agent-resources"
	resource := unpack[struct {
		Resource struct {
			ID string `json:"resource_id"`
		} `json:"resource"`
	}](t, f.releaseWant(201, "POST", library, author, map[string]any{
		"kind": "skill", "change_reason_code": "create", "idempotency_key": "create-skill",
		"settings": map[string]any{"slug": "approved", "name": "Approved", "description": "", "content_format": "text/plain",
			"text_body": "Published skill.", "required_tools": []string{}},
	}))
	resourcePath := library + "/" + resource.Resource.ID
	ref := unpack[agentresources.Ref](t, f.releaseWant(200, "POST", resourcePath+"/publish", author, map[string]any{
		"expected_draft_version": 1, "idempotency_key": "publish-skill",
	}))
	policyPath := resourcePath + "/policy"
	rule := agentResourcePolicyTestOverride(fixtureQA, agentresources.PlatformPolicyOptional, 1)
	rule.WorkspaceID = "alpha"
	agentResourcePolicyTestPublish(f, policyPath, f.releaseWant(200, "PUT", policyPath+"/draft", policyTestAuthor,
		agentResourcePolicyTestDraft(0, 0, rule)), "grant-config-skill")
	f.releaseWant(200, "PUT", "/admin/release-governance", author, map[string]any{"enabled": true})
	base := a.companyAgentConfig
	a.Resources = testResourceCatalog()
	a.Resources.RequiredSkillRefs = []agentresources.Ref{ref}
	d := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", catalogPath+"/drafts", author, releaseBody(1, "add-skill", a.companyAgentConfig)))
	draft := catalogPath + "/drafts/" + d.DraftID
	preflight := unpack[ReleasePreflight](t, f.releaseWant(200, "POST", draft+"/preflight", author, releaseExpected(1)))
	if !preflight.ApprovalRequired || preflight.Blocked || !slices.ContainsFunc(preflight.Changes, func(c ReleaseChange) bool {
		return c.Field == "agent_resources.required_skill_refs"
	}) {
		t.Fatalf("fixed reference was not included in the approval: %+v", preflight)
	}
	checkFault(t, f.releaseWant(409, "POST", draft+"/publish", author, releaseExpected(1)), "invalid_state")
	f.releaseWant(200, "POST", draft+"/approve", reviewer, releaseExpected(1))
	f.releaseWant(200, "POST", draft+"/publish", author, releaseExpected(1))

	assignSettings := releaseAssignmentSettings{AllowProjectCustomization: true,
		ResourceDelegation: &agentresources.Delegation{WriteDomainInstructions: true}}
	checkFault(t, f.releaseWant(403, "POST", assignmentPath+"/drafts", projectAdmin, releaseBody(1, "add-harness", json.RawMessage(`
		{"allow_project_customization":true,"customization":{"agent_resources":{
			"harness_refs":[],"manual_harness":"Not delegated.","platform_skill_refs":null,"project_skill_refs":[],"manual_skills":[]}}}`))), "policy_denied")
	checkFault(t, f.releaseWant(403, "POST", assignmentPath+"/drafts", projectAdmin,
		releaseBody(1, "add-domain", releaseAssignmentSettings{AllowProjectCustomization: true,
			Customization: AgentCustomization{DomainInstructions: "Project vocabulary."}})), "policy_denied")
	checkFault(t, f.releaseWant(403, "POST", assignmentPath+"/drafts", projectAdmin,
		releaseBody(1, "delegate-domain", assignSettings)), "forbidden")
	d = unpack[ReleaseDraft](t, f.releaseWant(201, "POST", assignmentPath+"/drafts", author, releaseBody(1, "delegate-domain", assignSettings)))
	draft = assignmentPath + "/drafts/" + d.DraftID
	preflight = unpack[ReleasePreflight](t, f.releaseWant(200, "POST", draft+"/preflight", author, releaseExpected(1)))
	if !preflight.ApprovalRequired || preflight.Blocked {
		t.Fatalf("new resource delegation was not included in the approval: %+v", preflight)
	}
	f.releaseWant(200, "POST", draft+"/approve", reviewer, releaseExpected(1))
	f.releaseWant(200, "POST", draft+"/publish", author, releaseExpected(1))
	got := unpack[WorkspaceAgentAssignment](t, f.releaseWant(200, "GET", assignmentPath, author, nil))
	if got.ResourceDelegation == nil || !got.ResourceDelegation.WriteDomainInstructions || got.Agent.Resources == nil ||
		!slices.Equal(got.Agent.Resources.RequiredSkillRefs, []agentresources.Ref{ref}) {
		t.Fatalf("published company and assignment settings were not applied: %+v", got)
	}

	base.Name = "Rename while keeping the published reference"
	d = unpack[ReleaseDraft](t, f.releaseWant(201, "POST", catalogPath+"/drafts", author, releaseBody(2, "rename", base)))
	draft = catalogPath + "/drafts/" + d.DraftID
	preflight = unpack[ReleasePreflight](t, f.releaseWant(200, "POST", draft+"/preflight", author, releaseExpected(1)))
	f.releaseWant(200, "POST", draft+"/approve", reviewer, releaseExpected(1))
	f.releaseWant(200, "POST", resourcePath+"/archive", author, map[string]any{"change_reason_code": "archive", "idempotency_key": "archive-skill"})
	checkFault(t, f.releaseWant(409, "POST", draft+"/publish", author, releaseExpected(1)), "version_conflict")
	refreshed := unpack[ReleasePreflight](t, f.releaseWant(200, "POST", draft+"/preflight", author, releaseExpected(1)))
	if refreshed.DraftVersion != 2 || refreshed.PreflightID == preflight.PreflightID || refreshed.ApprovalRequired || refreshed.Blocked {
		t.Fatalf("relative to %s, archive changed the preflight incorrectly: %+v", preflight.PreflightID, refreshed)
	}
	v := unpack[ReleaseRevision](t, f.releaseWant(200, "POST", draft+"/publish", author, releaseExpected(2)))
	settings := unpack[companyAgentConfig](t, wireResponse{body: v.Settings})
	if v.Review != nil || settings.Resources == nil || !slices.Equal(settings.Resources.RequiredSkillRefs, []agentresources.Ref{ref}) {
		t.Fatalf("archive stale review was kept or fixed reference lost: %+v", v)
	}
}
