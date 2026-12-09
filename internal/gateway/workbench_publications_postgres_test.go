package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
)

func pw07PublicationPath(scope Scope) string {
	return "/admin/workbench/workspaces/" + scope.WorkspaceID + "/projects/" + scope.ProjectID + "/publication"
}

func pw07Map(t *testing.T, f fixture, legacy, scope Scope) {
	t.Helper()
	if _, err := BackfillWorkbenchScopes(context.Background(), f.releaseDB(), []WorkbenchScopeMapping{{
		LegacyScope: legacy, Scope: scope, Source: "fixture/pw07", ConfirmedBy: "fixture-owner",
	}}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
}

func pw07Publish(t *testing.T, f fixture, d ReleaseDraft, path, author, reviewer string) ReleaseRevision {
	t.Helper()
	path += "/drafts/" + d.DraftID
	p := unpack[ReleasePreflight](t, f.releaseWant(200, "POST", path+"/preflight", author, releaseExpected(d.DraftVersion)))
	if p.Blocked || !p.ApprovalRequired {
		t.Fatalf("expected reviewable draft: %+v", p)
	}
	f.releaseWant(200, "POST", path+"/approve", reviewer, releaseExpected(p.DraftVersion))
	return unpack[ReleaseRevision](t, f.releaseWant(200, "POST", path+"/publish", author, releaseExpected(p.DraftVersion)))
}

func TestPostgresPW07ResourceFences(t *testing.T) {
	f := agentResourcePolicyPostgresFixture(t)
	ctx := context.Background()
	legacy := Scope{WorkspaceID: "qa", ProjectID: "project-a"}
	scope := Scope{WorkspaceID: "team-notes", ProjectID: "notes"}
	pw07Map(t, f, legacy, scope)
	path, agentID := pw07PublicationPath(scope), policyTestAgent
	pack := pw07PublishPackage(t, f)
	private, duplicate, groupHarness := pw07Private("owned-skill"), pw07Private("owned-skill"), pw07Private("group-harness")
	duplicate.Private.TextBody = "Shadowed Group Skill"
	settings := workbenchPublicationSettings{
		DirectAgentIDs: []string{agentID},
		Groups: map[string]workbenchGroup{"team": {WorkbenchGroupRoute: WorkbenchGroupRoute{"ordered", []string{agentID}},
			Resources: workbenchResourceMounts{Harness: &groupHarness, Skills: []workbenchResourceMount{duplicate}}}},
		Agents: map[string]workbenchAgentPin{agentID: {CompanyRevision: 1, AssignmentRevision: 1,
			Resources: workbenchResourceMounts{Skills: []workbenchResourceMount{{Ref: &pack}, private}}}},
	}
	d := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", path+"/drafts", policyTestAuthor, releaseBody(0, "initial", settings)))
	pw07Publish(t, f, d, path, policyTestAuthor, policyTestReviewer)

	app := &Gateway{db: f.releaseDB()}
	direct, group := WorkbenchTarget{"agent", agentID}, WorkbenchTarget{"group", "team"}
	groupRequest := map[string]any{"target": group, "agent_id": agentID}
	visible := f.releaseWant(200, "POST", path+"/effective-resources", policyTestAuthor, groupRequest)
	if bytes.Contains(visible.body, []byte("Synthetic group-harness")) || !bytes.Contains(visible.body, []byte("workbench_group_private")) {
		t.Fatalf("effective preview includes content or omits source: %s", visible.body)
	}
	key := f.key(legacy.ProjectID, RoleProject, legacy.WorkspaceID)
	var pinnedAt time.Time
	const pinnedTask = "pw07-group-task"
	err := app.evaluationTx(ctx, func(op *operation) error {
		_, p, err := op.workbenchConsumerScope(WorkbenchConsumerIdentity{Scope: scope, SourceKeyID: key.Key.ID, UserID: "alice"})
		if err != nil {
			return err
		}
		plain, err := op.resolveWorkbenchAttempt(scope, direct, agentID, 0, time.Time{})
		if err != nil {
			return err
		}
		withGroup, err := op.resolveWorkbenchAttempt(scope, group, agentID, 0, time.Time{})
		if err != nil {
			return err
		}
		a, b := plain.Snapshot.Resources, withGroup.Snapshot.Resources
		if len(a.Entries) != 2 || len(b.Entries) != 3 || !a.VerifyText() || !b.VerifyText() || a.ManifestSHA256 == b.ManifestSHA256 ||
			len(a.Entries[0].Package.Attachments) != 2 || a.Entries[0].Ref == nil || *a.Entries[0].Ref != pack ||
			b.Entries[1].TextBody != private.Private.TextBody {
			t.Fatalf("unexpected fixed resource sources: direct=%+v group=%+v", a, b)
		}
		pinnedAt = op.now
		request := submitTask{WorkspaceID: legacy.WorkspaceID, AgentID: agentID, Input: json.RawMessage(`{}`), IdempotencyKey: pinnedTask}
		if err := op.insertTask(pinnedTask, p, request, withGroup.Snapshot, key.Key.ID, jsonHash(request), nil); err != nil {
			return err
		}
		return op.pinWorkbenchAttemptResources(pinnedTask, withGroup)
	})
	if err != nil {
		t.Fatal(err)
	}
	pending := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", path+"/drafts", policyTestAuthor, releaseBody(1, "check-dependencies", settings)))
	draftPath := path + "/drafts/" + pending.DraftID
	f.releaseWant(200, "POST", draftPath+"/preflight", policyTestAuthor, releaseExpected(1))
	f.releaseWant(200, "POST", draftPath+"/approve", policyTestReviewer, releaseExpected(1))

	policy := platformAgentResourcesPath + "/" + pack.ResourceID + "/policy"
	incident := unpack[agentResourcePolicyDisable](t, f.releaseWant(202, "POST", policy+"/emergency-disable", policyTestAuthor, map[string]any{
		"scope":   agentResourcePolicyDisableScope{Kind: "projects", ProjectIDs: []string{legacy.ProjectID}},
		"confirm": true, "idempotency_key": "pw07-disable", "reason": "fixture-incident",
	}))
	checkFault(t, f.releaseWant(409, "POST", draftPath+"/publish", policyTestAuthor, releaseExpected(1)), "version_conflict")
	blocked := unpack[ReleasePreflight](t, f.releaseWant(200, "POST", draftPath+"/preflight", policyTestAuthor, releaseExpected(1)))
	if !blocked.Blocked || blocked.DraftVersion != 2 || len(blocked.TargetChecks) != 2 ||
		blocked.TargetChecks[0].ReasonCode != errResourcePolicyResolutionEmergency.Code || blocked.TargetChecks[1].ReasonCode != errResourcePolicyResolutionEmergency.Code {
		t.Fatalf("emergency did not invalidate both target paths and review: %+v", blocked)
	}
	checkFault(t, f.releaseWant(409, "POST", draftPath+"/approve", policyTestReviewer, releaseExpected(2)), "invalid_state")
	for _, target := range []WorkbenchTarget{direct, group} {
		checkFault(t, f.releaseWant(409, "POST", path+"/effective-resources", policyTestAuthor, map[string]any{"target": target, "agent_id": agentID}),
			errResourcePolicyResolutionEmergency.Code)
	}
	old := submitTask{WorkspaceID: legacy.WorkspaceID, AgentID: agentID, Input: json.RawMessage(`{}`), IdempotencyKey: "v1-blocked"}
	checkFault(t, f.want(409, "POST", "/tasks", key.Token, "alice", old), errResourcePolicyResolutionEmergency.Code)

	restore := agentResourcePolicyTestDraft(0, 0, agentResourcePolicyTestOverride(legacy.ProjectID, agentresources.PlatformPolicyOptional, pack.Revision))
	rules := restore["settings"].(agentresources.PlatformPolicyRules)
	rules.ClearEmergencyDisableIDs = []string{incident.DisableID}
	restore["settings"] = rules
	clearWire := f.releaseWant(200, "PUT", policy+"/draft", policyTestAuthor, restore)
	clear := unpack[agentResourcePolicyDraft](t, clearWire)
	preview := agentResourcePolicyTestPreflight(f, policy, clear.DraftVersion)
	checkFault(t, f.releaseWant(403, "POST", policy+"/draft/approve", policyTestAuthor, agentResourcePolicyTestDecision(preview, "", "self-review")), "forbidden")
	agentResourcePolicyTestPublish(f, policy, clearWire, "pw07-clear")
	f.releaseWant(200, "POST", path+"/effective-resources", policyTestAuthor, groupRequest)
	f.releaseWant(200, "POST", path+"/effective-resources", policyTestAuthor, map[string]any{"target": direct})
	f.want(202, "POST", "/tasks", key.Token, "alice", old)
	recovered := unpack[ReleasePreflight](t, f.releaseWant(200, "POST", draftPath+"/preflight", policyTestAuthor, releaseExpected(2)))
	if recovered.Blocked || recovered.DraftVersion != 3 {
		t.Fatalf("cleared resource did not refresh publication preflight: %+v", recovered)
	}
	checkFault(t, f.releaseWant(409, "POST", draftPath+"/publish", policyTestAuthor, releaseExpected(3)), "invalid_state")
	if err := app.evaluationTx(ctx, func(op *operation) error {
		if err := op.checkTaskResourcePolicyByID(pinnedTask); !errors.Is(err, errResourcePolicyEmergencyDisabled) {
			t.Fatalf("reviewed clear revived a previously fenced task: %v", err)
		}
		if _, err := op.resolveWorkbenchAttempt(scope, group, agentID, 1, pinnedAt); !errors.Is(err, errResourcePolicyResolutionEmergency) {
			t.Fatalf("retry ignored the initial admission time: %v", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.releaseWant(200, "POST", platformAgentResourcesPath+"/"+pack.ResourceID+"/versions/1/revoke", policyTestAuthor,
		map[string]string{"change_reason_code": "fixture_revoke", "idempotency_key": "pw07-revoke"})
	checkFault(t, f.releaseWant(409, "POST", path+"/effective-resources", policyTestAuthor, groupRequest), "resource_revoked")
	old.IdempotencyKey = "v1-revoked"
	checkFault(t, f.want(409, "POST", "/tasks", key.Token, "alice", old), "resource_revoked")

	foreignCollection := "/admin/projects/project-b/agent-resources"
	_, foreign := agentResourcePolicyTestResource(f, foreignCollection, "skill", "foreign-skill", "Other Project fixture")
	f.releaseWant(200, "POST", foreignCollection+"/"+foreign.ResourceID+"/versions/1/revoke", policyTestAuthor,
		map[string]string{"change_reason_code": "revoke_foreign", "idempotency_key": "pw07-revoke-foreign"})
	pin := settings.Agents[agentID]
	pin.Resources.Skills = []workbenchResourceMount{{Ref: &foreign}}
	settings.Agents[agentID] = pin
	foreignDraft := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", path+"/drafts", policyTestAuthor,
		releaseBody(1, "outside_scope", settings)))
	foreignCheck := unpack[ReleasePreflight](t, f.releaseWant(200, "POST", path+"/drafts/"+foreignDraft.DraftID+"/preflight", policyTestAuthor, releaseExpected(1)))
	if !foreignCheck.Blocked || len(foreignCheck.TargetChecks) != 2 || foreignCheck.TargetChecks[0].ReasonCode != "not_found" ||
		foreignCheck.TargetChecks[1].ReasonCode != "not_found" {
		t.Fatalf("preflight revealed the state of another Project's resource: %+v", foreignCheck)
	}
}

func pw07PublishPackage(t *testing.T, f fixture) agentresources.Ref {
	t.Helper()
	entry, aux := []byte("# Skill"), []byte("Fixture notes")
	settings := testAgentResourcePackageSettings(entry)
	settings.Package.Attachments = append(settings.Package.Attachments, agentresources.Attachment{
		Path: "notes.txt", SizeBytes: len(aux), SHA256: agentresources.Digest(aux),
	})
	setTestAgentResourcePackageDigest(&settings)
	created := unpack[createdAgentResource](t, f.releaseWant(201, "POST", platformAgentResourcesPath, policyTestAuthor,
		testAgentResourcePackageCreate("pw07-package", settings)))
	path := platformAgentResourcesPath + "/" + created.Resource.ResourceID
	for i, data := range [][]byte{entry, aux} {
		upload := path + "/draft/attachments/" + settings.Package.Attachments[i].SHA256 + "?expected_draft_version=1"
		testAgentResourceBinaryRequest(f, 204, "PUT", upload, policyTestAuthor, "", data, nil)
	}
	p := unpack[AgentResourcePreflight](t, f.releaseWant(200, "POST", path+"/draft/preflight", policyTestAuthor, releaseExpected(1)))
	f.releaseWant(200, "POST", path+"/draft/approve", policyTestReviewer, map[string]any{"preflight_id": p.PreflightID, "expected_draft_version": p.DraftVersion})
	f.releaseWant(200, "POST", path+"/publish", policyTestAuthor, agentResourceTestPublish(p.DraftVersion, "pw07-package-release"))
	return agentresources.Ref{ResourceID: created.Resource.ResourceID, Revision: 1}
}

func TestPostgresPW07Evaluation(t *testing.T) {
	f, _, calls, companyDraft := evaluationFixture(t)
	const author, peer = "evaluation-writer", "evaluation-peer"
	legacy := Scope{WorkspaceID: "evaluation", ProjectID: "alpha"}
	scope := Scope{WorkspaceID: "workbench-team", ProjectID: "workbench-lab"}
	pw07Map(t, f, legacy, scope)
	path := pw07PublicationPath(scope)
	assignmentPath := "/admin/projects/alpha/workspaces/evaluation/agents/" + evaluationAgentID
	assignment := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", assignmentPath+"/drafts", author,
		releaseBody(0, "isolate-evaluation", map[string]bool{"allow_project_customization": false})))
	pw07Publish(t, f, assignment, assignmentPath, author, peer)
	pw07Publish(t, f, companyDraft, evaluationCatalogPath, author, peer)
	settings := workbenchPublicationSettings{
		DirectAgentIDs: []string{evaluationAgentID},
		Groups: map[string]workbenchGroup{"eval-group": {WorkbenchGroupRoute: WorkbenchGroupRoute{"ordered", []string{evaluationAgentID}},
			Resources: workbenchResourceMounts{Skills: []workbenchResourceMount{pw07Private("test-skill")}}}},
		Agents: map[string]workbenchAgentPin{evaluationAgentID: {CompanyRevision: 1, AssignmentRevision: 1}},
	}
	d := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", path+"/drafts", author, releaseBody(0, "baseline", settings)))
	pw07Publish(t, f, d, path, author, peer)
	settings.Agents[evaluationAgentID] = workbenchAgentPin{CompanyRevision: 2, AssignmentRevision: 1}
	draft := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", path+"/drafts", author, releaseBody(1, "candidate", settings)))
	eval := path + "/agents/" + evaluationAgentID + "/evaluation"
	cases := map[string]any{"expected_suite_revision": 0, "cases": []evaluationCase{evaluationTestCase("workbench-case", "synthetic input")}}
	checkFault(t, f.releaseWant(403, "PUT", eval+"/suite", "evaluation-reader", cases), "forbidden")
	f.releaseWant(200, "PUT", eval+"/suite", author, cases)
	request := struct {
		evaluationRequest
		WorkbenchTarget *WorkbenchTarget `json:"workbench_target"`
	}{
		evaluationRequest: evaluationRequest{SuiteRevision: 1, Baseline: evaluationVersion{Revision: 1},
			Candidate: evaluationVersion{DraftID: draft.DraftID, DraftVersion: 1}},
		WorkbenchTarget: &WorkbenchTarget{"group", "eval-group"},
	}
	type quote struct {
		evaluationDefinition
		Token string `json:"quote_token"`
	}
	before := unpack[quote](t, f.releaseWant(200, "POST", eval+"/quotes", author, request))
	if len(before.CostCeiling) != 2 || before.Baseline.ModelID != "assist" || before.Candidate.ModelID != "compare" || calls.Load() != 0 {
		t.Fatalf("quote did not retain both model prices without dispatching: %+v", before)
	}
	f.releaseWant(200, "PATCH", path+"/drafts/"+draft.DraftID, author,
		map[string]any{"expected_draft_version": 1, "change_reason_code": "new-version"})
	checkFault(t, f.releaseWant(409, "POST", eval+"/runs", author, map[string]string{"quote_token": before.Token}), "evaluation_quote_stale")
	request.Candidate.DraftVersion = 2
	ready := unpack[quote](t, f.releaseWant(200, "POST", eval+"/quotes", author, request))
	body := map[string]string{"quote_token": ready.Token}
	checkFault(t, f.releaseWant(409, "POST", evaluationPath+"/runs", author, body), "evaluation_quote_stale")
	run := unpack[evaluationRun](t, f.releaseWant(202, "POST", eval+"/runs", author, body))
	if replay := unpack[evaluationRun](t, f.releaseWant(202, "POST", eval+"/runs", author, body)); replay.ID != run.ID {
		t.Fatal("evaluation quote replay queued a second run")
	}
	var detail evaluationDetail
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		detail = unpack[evaluationDetail](t, f.releaseWant(200, "GET", eval+"/runs/"+run.ID, "evaluation-reader", nil))
		if detail.FinishedAt != nil {
			break
		}
	}
	if detail.Kind != "evaluation" || detail.Status != "completed" || len(detail.Cases) != 1 || calls.Load() != 4 ||
		detail.Cases[0].Baseline.Outcome != "failed" || detail.Cases[0].Candidate.Outcome != "passed" ||
		detail.WorkbenchTarget == nil || *detail.WorkbenchTarget != *request.WorkbenchTarget {
		t.Fatalf("unexpected isolated run: %+v; model calls: %d", detail, calls.Load())
	}
	checkFault(t, f.releaseWant(404, "GET", evaluationPath+"/runs/"+run.ID, "evaluation-reader", nil), "not_found")
	var tasks int
	if err := f.releaseDB().QueryRow(`SELECT count(*) FROM gateway_tasks`).Scan(&tasks); err != nil || tasks != 0 {
		t.Fatalf("evaluation left %d production tasks: %v", tasks, err)
	}
}
