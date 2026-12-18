package gateway

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
)

func pw07PublicationPath(scope Scope) string {
	return releaseProjectPath(scope) + "/publication"
}

func pw07Publish(t *testing.T, f fixture, d ReleaseDraft, path, author, reviewer string) ReleaseRevision {
	t.Helper()
	path += "/drafts/" + d.DraftID
	p := unpack[ReleasePreflight](t, f.releaseWant(200, "POST", path+"/preflight", author, releaseExpected(d.DraftVersion)))
	if p.Blocked || !p.ApprovalRequired {
		t.Fatalf("expected reviewable draft: blocked=%t approval_required=%t target_checks=%+v workspace_checks=%+v",
			p.Blocked, p.ApprovalRequired, p.TargetChecks, p.WorkspaceChecks)
	}
	f.releaseWant(200, "POST", path+"/approve", reviewer, releaseExpected(p.DraftVersion))
	return unpack[ReleaseRevision](t, f.releaseWant(200, "POST", path+"/publish", author, releaseExpected(p.DraftVersion)))
}

func TestPostgresPW07ResourceFences(t *testing.T) {
	f := newPostgresFixture(t).withReleaseAdmin(releaseTestAdmin(map[string][]RoleAssignment{
		policyTestAuthor:     {{Role: workbenchSuperadmin}},
		policyTestReviewer:   {{Role: workbenchSuperadmin}},
		"publication-reader": {{Role: workbenchBusinessManager, Scope: Scope{WorkspaceID: "team-notes"}}},
	}))
	ctx := context.Background()
	f.project("team-notes", basicPolicy(), basicPolicy())
	scope := Scope{WorkspaceID: "team-notes", ProjectID: pa13Project(t, f, "team-notes", "notes")}
	sibling := Scope{WorkspaceID: scope.WorkspaceID, ProjectID: pa13Project(t, f, scope.WorkspaceID, "intake")}
	db := f.releaseDB()
	seedReleaseFixtureModel(t, db, scope.WorkspaceID)
	path, agentID := pw07PublicationPath(scope), policyTestAgent
	f.want(201, "POST", companyAgentCatalogPath, testAdmin, "", releaseFixtureAgent(agentID))
	f.want(200, "PUT", releaseProjectPath(scope)+"/agents/"+agentID, testAdmin, "", map[string]bool{"allow_project_customization": true})
	pack := pw07PublishPackage(t, f)
	policyPath := platformAgentResourcesPath + "/" + pack.ResourceID + "/policy"
	rule := agentresources.PlatformPolicyProjectOverride{
		WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID,
		Rule: agentresources.PlatformPolicyRule{State: agentresources.PlatformPolicyOptional, ResourceRevision: pack.Revision},
	}
	agentResourcePolicyTestPublish(f, policyPath, f.releaseWant(200, "PUT", policyPath+"/draft", policyTestAuthor,
		agentResourcePolicyTestDraft(0, 0, rule)), "pw07-package-policy")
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
	checkFault(t, f.releaseWant(403, "POST", path+"/drafts/"+d.DraftID+"/approve", policyTestAuthor, releaseExpected(1)), "forbidden")
	pw07Publish(t, f, d, path, policyTestAuthor, policyTestReviewer)

	app := &Gateway{db: db}
	direct, group := WorkbenchTarget{"agent", agentID}, WorkbenchTarget{"group", "team"}
	groupRequest := map[string]any{"target": group, "agent_id": agentID}
	visible := f.releaseWant(200, "POST", path+"/effective-resources", policyTestAuthor, groupRequest)
	if bytes.Contains(visible.body, []byte("Synthetic group-harness")) || !bytes.Contains(visible.body, []byte("workbench_group_private")) {
		t.Fatalf("effective preview includes content or omits source: %s", visible.body)
	}
	var pinnedAt time.Time
	var pinned CompanyAgentSnapshot
	const pinnedTask = "pw07-group-task"
	err := app.evaluationTx(ctx, func(op *operation) error {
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
		pinned = withGroup.Snapshot
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	seedReleaseTask(t, db, scope, pinnedTask, &pinned)
	if err := app.evaluationTx(ctx, func(op *operation) error {
		return op.pinWorkbenchAttemptResources(pinnedTask, WorkbenchAttemptConfiguration{scope: scope, Snapshot: pinned})
	}); err != nil {
		t.Fatal(err)
	}
	foreignPath := pw07PublicationPath(sibling)
	for _, target := range []string{"", "/revisions/1", "/drafts/" + d.DraftID} {
		checkFault(t, f.releaseWant(404, "GET", foreignPath+target, policyTestAuthor, nil), "not_found")
	}
	checkFault(t, f.releaseWant(404, "POST", foreignPath+"/effective-resources", policyTestAuthor, groupRequest), "not_found")
	for _, target := range []string{"", "/revisions/1"} {
		read := unpack[ReleaseRevision](t, f.releaseWant(200, "GET", path+target, "publication-reader", nil))
		if read.Target.Scope != scope || read.Target.AgentID != "" || read.Settings == nil || read.DraftID != "" || read.Review != nil {
			t.Fatalf("unexpected settings.read projection: %+v", read)
		}
	}

	pending := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", path+"/drafts", policyTestAuthor, releaseBody(1, "check-dependencies", settings)))
	draftPath := path + "/drafts/" + pending.DraftID
	f.releaseWant(200, "POST", draftPath+"/preflight", policyTestAuthor, releaseExpected(1))
	f.releaseWant(200, "POST", draftPath+"/approve", policyTestReviewer, releaseExpected(1))

	// Inject the scoped policy decision supplied by the resource-policy owner.
	const incident = "publication-incident"
	releaseExec(t, db, `INSERT INTO gateway_agent_resource_policy_emergencies (id,resource_id,actor,reason,created_at)
		VALUES ($1,$2,'{"kind":"human","id":"fixture"}','fixture incident',clock_timestamp())`, incident, pack.ResourceID)
	releaseExec(t, db, `INSERT INTO gateway_agent_resource_policy_emergency_blocks (operation_id,resource_id,workspace_id,project_id)
		VALUES ($1,$2,$3,$4)`, incident, pack.ResourceID, scope.WorkspaceID, scope.ProjectID)
	releaseExec(t, db, `INSERT INTO gateway_agent_resource_policy_emergency_targets
		(disable_id,workspace_id,project_id,task_id,state,updated_at)
		VALUES ($1,$2,$3,$4,'claim_blocked',clock_timestamp())`, incident, scope.WorkspaceID, scope.ProjectID, pinnedTask)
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
	releaseExec(t, db, `INSERT INTO gateway_agent_resource_policy_versions
		(resource_id,revision,previous_revision,draft_version,baseline,author,published_by,published_at,reason,clear_emergency_disable_ids,preflight,review)
		VALUES ($1,2,1,2,'{"state":"optional","resource_revision":1}','{}','{}',clock_timestamp(),'fixture restore',ARRAY[$2],'{}','{}')`,
		pack.ResourceID, incident)
	releaseExec(t, db, `UPDATE gateway_agent_resource_policy_emergency_blocks SET restored_by_revision=2 WHERE operation_id=$1`, incident)
	f.releaseWant(200, "POST", path+"/effective-resources", policyTestAuthor, groupRequest)
	f.releaseWant(200, "POST", path+"/effective-resources", policyTestAuthor, map[string]any{"target": direct})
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
	f.releaseWant(200, "POST", draftPath+"/approve", policyTestReviewer, releaseExpected(recovered.DraftVersion))
	current := unpack[ReleaseRevision](t, f.releaseWant(200, "POST", draftPath+"/publish", policyTestAuthor,
		releaseExpected(recovered.DraftVersion)))
	restored := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", path+"/revisions/1/restore", policyTestAuthor,
		map[string]any{"base_revision": current.Revision, "change_reason_code": "restore_publication"}))
	published := pw07Publish(t, f, restored, path, policyTestAuthor, policyTestReviewer)
	if published.Target.Scope != scope || published.Revision != current.Revision+1 || published.RestoredFromRevision != 1 {
		t.Fatalf("restore did not publish a new revision in the same Project: %+v", published)
	}
	releaseExec(t, db, `INSERT INTO gateway_agent_resource_revocations (resource_id,revision,revocation)
		VALUES ($1,$2,'{}')`, pack.ResourceID, pack.Revision)
	checkFault(t, f.releaseWant(409, "POST", path+"/effective-resources", policyTestAuthor, groupRequest), "resource_revoked")

	_, foreign := agentResourcePolicyTestResource(f, platformAgentResourcesPath, "skill", "foreign-skill", "Other Project fixture")
	releaseExec(t, db, `UPDATE gateway_agent_resources SET workspace_id=$2,project_id=$3 WHERE id=$1`,
		foreign.ResourceID, sibling.WorkspaceID, sibling.ProjectID)
	releaseExec(t, db, `INSERT INTO gateway_agent_resource_revocations (resource_id,revision,revocation)
		VALUES ($1,$2,'{}')`, foreign.ResourceID, foreign.Revision)
	pin := settings.Agents[agentID]
	pin.Resources.Skills = []workbenchResourceMount{{Ref: &foreign}}
	settings.Agents[agentID] = pin
	foreignDraft := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", path+"/drafts", policyTestAuthor,
		releaseBody(published.Revision, "outside_scope", settings)))
	foreignCheck := unpack[ReleasePreflight](t, f.releaseWant(200, "POST", path+"/drafts/"+foreignDraft.DraftID+"/preflight", policyTestAuthor, releaseExpected(1)))
	if !foreignCheck.Blocked || len(foreignCheck.TargetChecks) != 2 || foreignCheck.TargetChecks[0].ReasonCode != "not_found" ||
		foreignCheck.TargetChecks[1].ReasonCode != "not_found" {
		t.Fatalf("preflight revealed the state of another Project's resource: %+v", foreignCheck)
	}
}

func pw07PublishPackage(t *testing.T, f fixture) agentresources.Ref {
	t.Helper()
	return publishTestSkillPackage(t, f, "summary", "Published Skill instructions.\n")
}

func publishTestSkillPackage(t *testing.T, f fixture, slug, body string) agentresources.Ref {
	t.Helper()
	entry, aux := []byte("# Skill"), []byte("Fixture notes")
	settings := testAgentResourcePackageSettings(entry)
	settings.Slug, settings.TextBody = slug, body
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
	f, _, calls, draft := evaluationFixture(t)
	const author = "evaluation-writer"
	cases := map[string]any{"expected_suite_revision": 0, "cases": []evaluationCase{evaluationTestCase("workbench-case", "synthetic input")}}
	checkFault(t, f.releaseWant(403, "PUT", evaluationPath+"/suite", "evaluation-revoked", cases), "forbidden")
	f.releaseWant(200, "PUT", evaluationPath+"/suite", author, cases)
	request := evaluationRequest{
		SuiteRevision: 1, Baseline: evaluationVersion{Revision: 1},
		Candidate:       evaluationVersion{DraftID: draft.DraftID, DraftVersion: 1},
		WorkbenchTarget: WorkbenchTarget{Type: "group", ID: "eval-group"},
	}
	type quote struct {
		evaluationDefinition
		Token string `json:"quote_token"`
	}
	before := unpack[quote](t, f.releaseWant(200, "POST", evaluationPath+"/quotes", author, request))
	if len(before.CostCeiling) != 2 || before.Baseline.ProviderID != "evaluation-baseline" || before.Candidate.ProviderID != "evaluation-candidate" || calls.Load() != 0 {
		t.Fatalf("quote did not retain both model prices without dispatching: %+v", before)
	}
	f.releaseWant(200, "PATCH", evaluationPublicationPath+"/drafts/"+draft.DraftID, author,
		map[string]any{"expected_draft_version": 1, "change_reason_code": "new-version"})
	checkFault(t, f.releaseWant(409, "POST", evaluationPath+"/runs", author, map[string]string{"quote_token": before.Token}), "evaluation_quote_stale")
	request.Candidate.DraftVersion = 2
	ready := unpack[quote](t, f.releaseWant(200, "POST", evaluationPath+"/quotes", author, request))
	body := map[string]string{"quote_token": ready.Token}
	checkFault(t, f.releaseWant(404, "POST", evaluationSiblingPath+"/runs", author, body), "not_found")
	run := unpack[evaluationRun](t, f.releaseWant(202, "POST", evaluationPath+"/runs", author, body))
	if replay := unpack[evaluationRun](t, f.releaseWant(202, "POST", evaluationPath+"/runs", author, body)); replay.ID != run.ID {
		t.Fatal("evaluation quote replay queued a second run")
	}
	var detail evaluationDetail
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		detail = unpack[evaluationDetail](t, f.releaseWant(200, "GET", evaluationPath+"/runs/"+run.ID, "evaluation-reader", nil))
		if detail.FinishedAt != nil {
			break
		}
	}
	if detail.Kind != "evaluation" || detail.Status != "completed" || len(detail.Cases) != 1 || calls.Load() != 4 ||
		detail.Cases[0].Baseline.Outcome != "failed" || detail.Cases[0].Candidate.Outcome != "passed" ||
		detail.WorkbenchTarget != request.WorkbenchTarget {
		t.Fatalf("unexpected isolated run: %+v; model calls: %d", detail, calls.Load())
	}
	checkFault(t, f.releaseWant(404, "GET", evaluationSiblingPath+"/runs/"+run.ID, "evaluation-reader", nil), "not_found")
	var tasks int
	if err := f.releaseDB().QueryRow(`SELECT count(*) FROM gateway_tasks`).Scan(&tasks); err != nil || tasks != 0 {
		t.Fatalf("evaluation left %d production tasks: %v", tasks, err)
	}
}
