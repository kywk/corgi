package gateway

import (
	"bytes"
	"testing"

	"github.com/whippet/corgi/internal/agentresources"
)

func TestAgentResourceUpgradesPostgres(t *testing.T) {
	scope := Scope{ProjectID: fixtureQA, WorkspaceID: "alpha"}
	manager := RoleAssignment{Role: workbenchWorkspaceAdmin, Scope: Scope{WorkspaceID: scope.WorkspaceID}}
	f := newPostgresFixture(t).withReleaseAdmin(releaseTestAdmin(map[string][]RoleAssignment{
		"author": {manager}, "another-author": {manager},
	}))
	policy := basicPolicy()
	f.project(scope.WorkspaceID, policy, policy, scope.ProjectID)
	f.project("beta", policy, policy, scope.ProjectID)
	seedReleaseFixtureModel(t, f.releaseDB(), scope.WorkspaceID, "beta")
	settings := agentResourceTestSettings("Summarize in three fields.")
	settings.RequiredTools = []string{}
	create := agentResourceTestCreate("create-upgrade-skill", settings)
	create["kind"] = "skill"
	resource := unpack[createdAgentResource](t, f.want(201, "POST", alphaAgentResourcesPath, testAdmin, "", create)).Resource
	path := alphaAgentResourcesPath + "/" + resource.ResourceID
	f.want(200, "POST", path+"/publish", testAdmin, "", agentResourceTestPublish(1, "publish-one"))
	settings.TextBody = "Summarize in four fields."
	f.want(200, "PUT", path+"/draft", testAdmin, "", agentResourceTestPut(1, 0, settings))
	f.want(200, "POST", path+"/publish", testAdmin, "", agentResourceTestPublish(2, "publish-two"))
	oldRef := agentresources.Ref{ResourceID: resource.ResourceID, Revision: 1}
	newRef := agentresources.Ref{ResourceID: resource.ResourceID, Revision: 2}
	selection := agentresources.Customization{
		HarnessRefs: []agentresources.Ref{}, ProjectSkillRefs: []agentresources.Ref{oldRef}, ManualSkills: []agentresources.ManualSkill{},
	}
	delegation := agentresources.Delegation{UseProjectSkills: true, WriteDomainInstructions: true}
	assignmentPath := func(agentID string) string { return releaseProjectPath(scope) + "/agents/" + agentID }
	var targets []agentResourceUpgradeTarget
	for _, agentID := range []string{"upgrade-first", "upgrade-stale", "upgrade-last"} {
		f.want(201, "POST", companyAgentCatalogPath, testAdmin, "", releaseFixtureAgent(agentID))
		f.want(200, "PUT", assignmentPath(agentID), testAdmin, "", map[string]any{
			"allow_project_customization": true, "agent_resource_delegation": delegation,
		})
		response := f.releaseWant(200, "PATCH", assignmentPath(agentID), "author", map[string]any{
			"domain_instructions": "Preserve this guidance.", "agent_resources": selection,
		})
		assignment := unpack[WorkspaceAgentAssignment](t, response)
		targets = append(targets, agentResourceUpgradeTarget{assignment.releaseTarget(), assignment.Revision})
	}
	targets = append(targets, agentResourceUpgradeTarget{ReleaseTarget{Scope{ProjectID: fixtureQA, WorkspaceID: "beta"}, "upgrade-first"}, 2})
	db := f.releaseDB()
	if _, err := db.Exec(`INSERT INTO gateway_agent_resource_revocations(resource_id,revision,revocation) VALUES ($1,1,$2)`,
		resource.ResourceID, `{"actor":{"kind":"human","id":"author"},"at":"2026-01-01T00:00:00Z","change_reason_code":"emergency"}`); err != nil {
		t.Fatal(err)
	}
	preview := func(to int64) agentResourceUpgradePreview {
		return unpack[agentResourceUpgradePreview](t, f.releaseWant(200, "POST", path+"/upgrades/preview", "author", map[string]any{
			"from_revision": 1, "to_revision": to, "targets": targets,
		}))
	}
	checkBlocked := func(result agentResourceUpgradeResult, target agentResourceUpgradeTarget, code string) {
		t.Helper()
		if result.agentResourceUpgradeTarget != target || result.Status != upgradeBlocked || result.DraftID != "" ||
			len(result.Blockers) != 1 || result.Blockers[0].Code != code {
			t.Fatalf("unexpected blocked upgrade: %+v", result)
		}
	}
	invalid := preview(99)
	if len(invalid.Results) != len(targets) {
		t.Fatalf("preview omitted a target: %+v", invalid.Results)
	}
	checkBlocked(invalid.Results[0], targets[0], "not_found")
	if invalid.Results[0].Blockers[0].Field != "/to_revision" || len(invalid.Results[3].Changes) != 0 || invalid.Results[3].Blockers[0].Field != "" {
		t.Fatalf("reference blocker or scope projection differs: %+v", invalid.Results)
	}
	plan := preview(2)
	wantChange := agentResourceUpgradeChange{"/customization/agent_resources/project_skill_refs/0", oldRef, newRef}
	for i, result := range plan.Results[:3] {
		if result.agentResourceUpgradeTarget != targets[i] || result.Status != upgradeReady || len(result.Blockers) != 0 ||
			len(result.Changes) != 1 || result.Changes[0] != wantChange {
			t.Fatalf("unexpected upgrade preview: %+v", result)
		}
	}
	checkBlocked(plan.Results[3], targets[3], "not_found")
	applyPath := path + "/upgrades/apply"
	request := agentResourceUpgradeApplyRequest{plan.PreviewID, "apply-upgrade"}
	checkFault(t, f.releaseWant(404, "POST", applyPath, "another-author", request), "not_found")
	checkFault(t, f.releaseWant(409, "POST", applyPath, "author", agentResourceUpgradeApplyRequest{invalid.PreviewID, "superseded"}), "invalid_state")

	// Fail the second draft insertion after the first target has committed.
	if _, err := db.Exec(`CREATE FUNCTION reject_upgrade_draft() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF NEW.agent_id = 'upgrade-stale' THEN RAISE EXCEPTION 'test draft write failure'; END IF;
			RETURN NEW;
		END;
		$$;
		CREATE TRIGGER reject_upgrade_draft BEFORE INSERT ON gateway_release_drafts
			FOR EACH ROW EXECUTE FUNCTION reject_upgrade_draft()`); err != nil {
		t.Fatal(err)
	}
	f.releaseWant(500, "POST", applyPath, "author", request)
	var originalDraftID string
	if err := db.QueryRow(`SELECT id FROM gateway_release_drafts WHERE agent_id=$1`, targets[0].Target.AgentID).Scan(&originalDraftID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DROP TRIGGER reject_upgrade_draft ON gateway_release_drafts`); err != nil {
		t.Fatal(err)
	}
	selection.ProjectSkillRefs = []agentresources.Ref{}
	f.releaseWant(200, "PATCH", assignmentPath("upgrade-stale"), "author", map[string]any{"agent_resources": selection})
	if _, err := db.Exec(`UPDATE gateway_agent_resource_upgrades SET expires_at=clock_timestamp() WHERE preview_id=$1`, plan.PreviewID); err != nil {
		t.Fatal(err)
	}
	checkFault(t, f.releaseWant(409, "POST", applyPath, "author", agentResourceUpgradeApplyRequest{plan.PreviewID, "other-key"}), "invalid_state")
	concurrent := make(chan wireResponse, 2)
	for i := 0; i < 2; i++ {
		go func() {
			response, err := f.exchange("POST", applyPath, "", "", request, releaseTestActor("author"))
			if err != nil {
				t.Error(err)
			}
			concurrent <- response
		}()
	}
	first, second := <-concurrent, <-concurrent
	if first.code != 200 || second.code != 200 || !bytes.Equal(first.body, second.body) {
		t.Fatalf("concurrent retries diverged: %d %s and %d %s", first.code, first.body, second.code, second.body)
	}
	receipt := unpack[agentResourceUpgradeReceipt](t, first)
	checkBlocked(receipt.Results[1], targets[1], "version_conflict")
	checkBlocked(receipt.Results[3], targets[3], "not_found")
	if receipt.Results[0].DraftID != originalDraftID || receipt.Results[2].DraftID == "" {
		t.Fatalf("retry lost a successful draft or left an eligible target unsettled: %+v", receipt.Results)
	}
	for _, i := range []int{0, 2} {
		result := receipt.Results[i]
		targetPath := assignmentPath(result.Target.AgentID)
		if result.Status != upgradeDraftCreated || result.DraftVersion != 1 || len(result.Changes) != 1 || result.Changes[0] != wantChange {
			t.Fatalf("unexpected draft receipt: %+v", result)
		}
		draft := unpack[ReleaseDraft](t, f.releaseWant(200, "GET", targetPath+"/drafts/"+result.DraftID, "author", nil))
		candidate, err := decodeReleaseSettings(result.Target, draft.Settings)
		if err != nil || draft.State != "draft" || draft.BaseRevision != result.ExpectedRevision || draft.ChangeReasonCode != "agent_resource_upgrade" ||
			candidate.assignment == nil || candidate.assignment.Customization.DomainInstructions != "Preserve this guidance." ||
			candidate.assignment.Customization.Resources == nil || len(candidate.assignment.Customization.Resources.ProjectSkillRefs) != 1 ||
			candidate.assignment.Customization.Resources.ProjectSkillRefs[0] != newRef {
			t.Fatalf("unexpected release draft: %+v (%v)", draft, err)
		}
		active := unpack[WorkspaceAgentAssignment](t, f.releaseWant(200, "GET", targetPath, "author", nil))
		if active.Revision != result.ExpectedRevision || active.Customization.Resources == nil ||
			len(active.Customization.Resources.ProjectSkillRefs) != 1 || active.Customization.Resources.ProjectSkillRefs[0] != oldRef {
			t.Fatalf("upgrade modified the active revision: %+v", active)
		}
	}
	var draftCount int
	if err := db.QueryRow(`SELECT count(*) FROM gateway_release_drafts WHERE change_reason_code='agent_resource_upgrade'`).Scan(&draftCount); err != nil || draftCount != 2 {
		t.Fatalf("expected exactly two upgrade drafts, got %d (%v)", draftCount, err)
	}
	fresh := preview(2)
	checkFault(t, f.releaseWant(409, "POST", applyPath, "author", agentResourceUpgradeApplyRequest{fresh.PreviewID, request.IdempotencyKey}), "idempotency_conflict")
	if _, err := db.Exec(`UPDATE gateway_agent_resource_upgrades SET expires_at=clock_timestamp() WHERE preview_id=$1`, fresh.PreviewID); err != nil {
		t.Fatal(err)
	}
	checkFault(t, f.releaseWant(409, "POST", applyPath, "author", agentResourceUpgradeApplyRequest{fresh.PreviewID, "expired-preview"}), "invalid_state")
	firstPath := assignmentPath("upgrade-first")
	f.want(200, "PUT", firstPath, testAdmin, "", map[string]any{
		"allow_project_customization": false, "agent_resource_delegation": agentresources.Delegation{},
	})
	masked := unpack[agentResourceUpgradeReceipt](t, f.releaseWant(200, "POST", applyPath, "author", request))
	checkBlocked(masked.Results[0], targets[0], "not_found")
	if len(masked.Results[0].Changes) != 0 || masked.Results[0].Blockers[0].Field != "" || masked.Results[2].DraftID != receipt.Results[2].DraftID {
		t.Fatalf("replay exposed inaccessible details or changed a visible receipt: %+v", masked.Results)
	}
}
