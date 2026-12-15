package gateway

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/whippet/corgi/internal/agentresources"
)

func TestProjectAgentResourcePolicySelectionPostgres(t *testing.T) {
	f := agentResourcePolicyPostgresFixture(t)
	path, ref := agentResourcePolicyTestResource(f, platformAgentResourcesPath, "skill", "selectable-skill", "Private instruction bytes.")
	alpha := Scope{WorkspaceID: "qa", ProjectID: fixtureProjectA}
	beta := Scope{WorkspaceID: "other", ProjectID: fixtureProjectA}
	resourcePath := releaseProjectPath(alpha) + "/effective-agent-resources"
	otherPath := releaseProjectPath(beta) + "/effective-agent-resources"
	optional := agentResourcePolicyTestOverride(alpha.ProjectID, agentresources.PlatformPolicyOptional, 1)
	optional.Rule.AgentIDs = []string{policyTestAgent, "other-project-agent"}
	// Define the other Agent in the catalog without exposing it in this Project.
	f.want(201, "POST", companyAgentCatalogPath, testAdmin, "", releaseFixtureAgent("other-project-agent"))
	otherOnly := optional
	otherOnly.WorkspaceID = beta.WorkspaceID
	otherOnly.Rule.AgentIDs = []string{}
	otherOnly.Rule.State = agentresources.PlatformPolicyDefaultOn
	publish := func(base int64, key string, overrides ...agentresources.PlatformPolicyProjectOverride) {
		t.Helper()
		agentResourcePolicyTestPublish(f, path, f.releaseWant(200, "PUT", path+"/draft", policyTestAuthor,
			agentResourcePolicyTestDraft(base, 0, overrides...)), key)
	}
	publish(0, "optional-two-scopes", optional, otherOnly)
	read := func(g fixture, path string) projectResourcePage {
		t.Helper()
		out := g.releaseWant(200, "GET", path, policyTestAuthor, nil)
		if bytes.Contains(out.body, []byte("Private instruction bytes.")) || bytes.Contains(out.body, []byte("other-project-agent")) ||
			strings.Contains(string(out.body), "migration_version") {
			t.Fatalf("effective projection exposed hidden data: %s", out.body)
		}
		return unpack[projectResourcePage](t, out)
	}
	page := read(f, resourcePath)
	if page.WorkspaceID != alpha.WorkspaceID || page.ProjectID != alpha.ProjectID || len(page.Resources) != 1 {
		t.Fatalf("unexpected list %+v", page)
	}
	row := page.Resources[0]
	if row.ResourceRevision != 1 || row.ReasonCode != "delegated_optional" || !slices.Equal(row.AgentIDs, []string{policyTestAgent}) {
		t.Fatalf("unexpected projection %+v", row)
	}
	checkFault(t, f.releaseWant(404, "GET", resourcePath, "project-admin", nil), "not_found")

	selectPath := resourcePath + "/" + ref.ResourceID + "/selection"
	input := projectResourceSelectionInput{"off", 1, 0, "manual-choice"}
	first := f.releaseWant(200, "PUT", selectPath, policyTestAuthor, input)
	second := f.withReleaseAdmin(releaseTestAdmin(map[string][]RoleAssignment{
		policyTestAuthor: {{Role: workbenchSuperadmin}},
	}))
	replay := second.releaseWant(200, "PUT", selectPath, policyTestAuthor, input)
	if !bytes.Equal(first.body, replay.body) || unpack[effectiveProjectResource](t, first).ETag != read(second, resourcePath).Resources[0].ETag {
		t.Fatal("selection retry did not replay the committed choice across instances")
	}
	if row = read(f, otherPath).Resources[0]; row.Selection != "inherit" || row.ReasonCode != "default_on" {
		t.Fatalf("selection leaked into another Workspace with the same Project ID: %+v", row)
	}
	input.Reason = "different"
	checkFault(t, f.releaseWant(409, "PUT", selectPath, policyTestAuthor, input), "version_conflict")

	required := optional
	required.Rule.State = agentresources.PlatformPolicyRequired
	publish(1, "required-in-qa", required, otherOnly)
	input.ExpectedPolicyVersion, input.ExpectedSelectionVersion = 2, 2
	checkFault(t, f.releaseWant(409, "PUT", selectPath, policyTestAuthor, input), "resource_policy_selection_locked")
	publish(2, "optional-again", optional, otherOnly)
	row = read(f, resourcePath).Resources[0]
	if row.Selection != "inherit" || row.SelectionVersion != 2 {
		t.Fatalf("required policy did not reset the selection: %+v", row)
	}
	input.ExpectedPolicyVersion = 3
	f.releaseWant(200, "PUT", selectPath, policyTestAuthor, input)
	publish(3, "block-in-qa", otherOnly)
	if rows := read(f, resourcePath).Resources; len(rows) != 0 {
		t.Fatalf("blocked resource is visible: %+v", rows)
	}
	publish(4, "reopen-in-qa", optional, otherOnly)
	row = read(f, resourcePath).Resources[0]
	if row.Selection != "inherit" || row.SelectionVersion != 4 {
		t.Fatalf("blocked policy did not reset the selection: %+v", row)
	}
}
