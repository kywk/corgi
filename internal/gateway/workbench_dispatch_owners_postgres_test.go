package gateway

import (
	"encoding/json"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
)

func TestPostgresPW10WorkbenchDispatchOwners(t *testing.T) {
	base := newPostgresFixture(t)
	base.config.LeaseTTL = 2 * time.Minute
	scope := Scope{ProjectID: fixturePw10Project, WorkspaceID: "pw10-team"}
	const node = "pw10-worker"
	admin := releaseTestAdmin(map[string][]RoleAssignment{
		policyTestAuthor:   {{Role: workbenchSuperadmin}},
		policyTestReviewer: {{Role: workbenchSuperadmin}},
	})
	capabilities := []string{agentresources.LayeredLoad}
	admin.AgentResourcePolicyHostApprovals = []AgentResourcePolicyHostApproval{{
		NodeID: node, WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID, ModelRoute: routeGateway,
		RuntimeCapabilities: capabilities,
	}}
	// Independent Gateways use the owners installed by Open and share the schema.
	f, other := base.withReleaseAdmin(admin), base.withReleaseAdmin(admin)
	projectPath := "/admin/workspaces/" + scope.WorkspaceID + "/projects/" + scope.ProjectID
	publicationPath := projectPath + "/publication"
	grantPath := "/admin/workspaces/" + scope.WorkspaceID + "/provider-grants/"
	const primary, backup, groupID = "pw10-primary", "pw10-backup", "pw10-group"
	policy := basicPolicy()
	policy.ModelIDs = []string{"summary-v1"}
	policy.ModelRequestBudget = 4
	f.project(scope.WorkspaceID, policy, policy, scope.ProjectID)
	grant := func(g fixture, provider string, enabled bool) {
		t.Helper()
		g.releaseWant(200, "PUT", grantPath+provider, policyTestAuthor, map[string]bool{"enabled": enabled})
	}
	backupSource := &providerTestSource{}
	primaryUpstream := httptest.NewServer(&providerTestSource{})
	backupUpstream := httptest.NewServer(backupSource)
	t.Cleanup(primaryUpstream.Close)
	t.Cleanup(backupUpstream.Close)
	for _, source := range []struct {
		id, url string
		fee     int64
	}{
		{primary, primaryUpstream.URL, 110}, {backup, backupUpstream.URL, 120},
	} {
		path := providerAdminPath + "/" + source.id
		f.want(200, "PUT", path, testAdmin, "", map[string]any{
			"kind": providerOpenAI, "name": source.id, "endpoint": source.url + "/v1", "enabled": true,
			"expected_version": 0, "credential": providerTestCredential,
		})
		if synced := unpack[workbenchProvider](t, f.want(200, "POST", path+"/sync", testAdmin, "", nil)); !synced.Available {
			t.Fatalf("Provider %s unavailable after sync: %s", source.id, synced.SyncErrorCode)
		}
		grant(f, source.id, true)
		model := unpack[workbenchProviderModel](t, f.want(200, "PUT", path+"/models/summary-v1", testAdmin, "", map[string]bool{"enabled": true}))
		ea6Price(f, model, routeGateway, "primary", "", 5)
		f.want(201, "POST", "/admin/company-agents", testAdmin, "", map[string]any{
			"id": source.id, "name": source.id, "enabled": true, "capability": "work", "model_route": routeGateway,
			"provider_id": source.id, "model_id": "summary-v1", "model_requests": 1, "pricing": AgentPricing{Kind: "fixed", AmountMinor: source.fee, Currency: "TWD"},
		})
		f.want(200, "PUT", projectPath+"/agents/"+source.id, testAdmin, "", map[string]bool{"allow_project_customization": false})
	}
	_, primaryRef := agentResourcePolicyTestResource(f, platformAgentResourcesPath, "skill", "pw10-first-skill", "First member skill")
	_, backupRef := agentResourcePolicyTestResource(f, platformAgentResourcesPath, "skill", "pw10-next-skill", "Backup member skill")
	db := f.releaseDB()
	for _, member := range []struct {
		agentID string
		ref     agentresources.Ref
	}{{primary, primaryRef}, {backup, backupRef}} {
		rule, err := json.Marshal(agentresources.PlatformPolicyRule{
			State: agentresources.PlatformPolicyOptional, ResourceRevision: member.ref.Revision,
			AgentIDs: []string{member.agentID}, RequiredHostCapabilities: capabilities,
		})
		if err != nil {
			t.Fatal(err)
		}
		releaseExec(t, db, `INSERT INTO gateway_agent_resource_policy_versions
			(resource_id,revision,draft_version,baseline,author,published_by,published_at,reason,clear_emergency_disable_ids,preflight,review)
			VALUES ($1,1,1,$2,'{}','{}',clock_timestamp(),'test','{}','{}','{}')`, member.ref.ResourceID, rule)
		releaseExec(t, db, `INSERT INTO gateway_agent_resource_policy_current (resource_id,revision,draft_version)
			VALUES ($1,1,1) ON CONFLICT (resource_id) DO UPDATE SET revision=1,draft_version=1`, member.ref.ResourceID)
	}
	groupSkill := pw07Private("pw10-group-skill")
	contract := aliasTestContract()
	settings := workbenchPublicationSettings{
		Aliases: []publicationBinding{
			{WorkbenchTarget{"agent", primary}, primary, primary, contract},
			{WorkbenchTarget{"group", groupID}, groupID, groupID, contract},
		},
		DirectAgentIDs: []string{primary},
		Groups: map[string]workbenchGroup{groupID: {
			WorkbenchGroupRoute: WorkbenchGroupRoute{Strategy: "ordered", AgentIDs: []string{primary, backup}},
			Resources:           workbenchResourceMounts{Skills: []workbenchResourceMount{groupSkill}},
		}},
		Agents: map[string]workbenchAgentPin{
			primary: {CompanyRevision: 1, AssignmentRevision: 1, Contract: &contract, Resources: workbenchResourceMounts{Skills: []workbenchResourceMount{{Ref: &primaryRef}}}},
			backup:  {CompanyRevision: 1, AssignmentRevision: 1, Contract: &contract, Resources: workbenchResourceMounts{Skills: []workbenchResourceMount{{Ref: &backupRef}}}},
		},
	}
	publish := func(base int64) int64 {
		t.Helper()
		path := publicationPath
		d := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", path+"/drafts", policyTestAuthor, releaseBody(base, "pw10-review", settings)))
		return pw07Publish(t, f, d, path, policyTestAuthor, policyTestReviewer).Revision
	}
	firstRevision := publish(0)
	key := f.key(scope.WorkspaceID, scope.ProjectID).Token
	f.resourceHosts = admin.AgentResourcePolicyHostApprovals
	queue := pw06Gateway(f, workbenchDispatchOwners{})
	nodePath := "/nodes/" + node
	worker := f.node(node, "managed", scope.WorkspaceID)
	f.want(200, "POST", nodePath+"/register", worker, "", map[string]any{
		"capabilities": []string{"work"}, "ready_model_ids": policy.ModelIDs,
		"agent_resource_capabilities": agentresources.Capabilities{
			ManifestVersions: []int{agentresources.PolicyVersion}, ContentFormats: []string{agentresources.TextFormat},
			RuntimeCapabilities: capabilities, MaxResolvedTextBytes: agentresources.MaxResolveBytes,
		},
	})
	claimBody := func(id, request string) map[string]string {
		return map[string]string{"task_id": id, "request_id": request}
	}
	acceptResources := func(g fixture, out wireResponse) assignment {
		t.Helper()
		wire := unpack[struct {
			Assignment struct {
				assignment
				Resources agentresources.PolicyManifest `json:"agent_resources"`
			} `json:"assignment"`
		}](t, out).Assignment
		a, manifest := wire.assignment, wire.Resources
		if !manifest.VerifyText() {
			t.Fatalf("claim returned an invalid policy manifest: %+v", manifest)
		}
		g.want(200, "POST", nodePath+"/attempts/"+a.AttemptID+"/agent-resources/loaded", worker, "", map[string]any{
			"lease_version": a.LeaseVersion, "event_id": "loaded", "status": "loaded",
			"manifest_sha256": manifest.ManifestSHA256, "policy_snapshot_digest": manifest.PolicySnapshotDigest,
		})
		a.PolicyAgentResources = &manifest
		return a
	}
	claim := func(g fixture, id, request string) assignment {
		t.Helper()
		return acceptResources(g, g.want(200, "POST", nodePath+"/claim", worker, "", claimBody(id, request)))
	}
	model := func(g fixture, a assignment, code int) wireResponse {
		t.Helper()
		return g.want(code, "POST", nodePath+"/attempts/"+a.AttemptID+"/model", worker, "", modelCall{
			Version: a.LeaseVersion, RequestID: "model-0", Request: json.RawMessage(`{"messages":[{"role":"user","content":"note"}],"max_completion_tokens":5}`),
		})
	}
	notSent := func(g fixture, a assignment) wireResponse {
		t.Helper()
		return g.want(200, "POST", nodePath+"/attempts/"+a.AttemptID+"/finish", worker, "", map[string]any{
			"lease_version": a.LeaseVersion, "status": "failed", "reclaimed": true, "dispatch_outcome": "not_sent",
		})
	}
	direct := WorkbenchTaskSubmission{Target: WorkbenchTaskTarget{Type: "agent", ID: primary}, Input: json.RawMessage(`{}`), IdempotencyKey: "direct"}
	group := WorkbenchTaskSubmission{Target: WorkbenchTaskTarget{Type: "group", ID: groupID}, Input: direct.Input, IdempotencyKey: "group"}
	directID := pw06Submit(t, queue, key, direct)
	if replay := pw06Submit(t, queue, key, direct); replay != directID {
		t.Fatalf("replay returned %s, want %s", replay, directID)
	}
	first := claim(other, directID, "direct")
	pw10CheckResources(t, first, primary, primaryRef, "")
	primaryUpstream.Close() // The real Provider transport now confirms non-delivery at connect time.
	checkFault(t, model(f, first, 502), "workbench_model_not_sent")
	notSent(other, first)
	if view := pw06Trace(t, queue, directID); view.Task.Status != "failed" || len(view.Dispatch.Attempts) != 1 {
		t.Fatalf("direct target must stop after confirmed non-delivery: %+v", view.Dispatch)
	}

	groupTask := pw06Submit(t, queue, key, group)
	first = acceptResources(f, pw10ParallelPost(t, f, other, 200, nodePath+"/claim", worker, "", claimBody(groupTask, "first")))
	pw10CheckResources(t, first, primary, primaryRef, groupSkill.Private.TextBody)
	if p := unpack[Project](t, f.want(200, "GET", projectPath, testAdmin, "", nil)); p.ModelRequestsReserved != 1 {
		t.Fatalf("parallel claim reserved %d model requests, want 1", p.ModelRequestsReserved)
	}
	checkFault(t, model(other, first, 502), "workbench_model_not_sent")
	oldGroupText := groupSkill.Private.TextBody
	groupSkill.Private.TextBody = "Reviewed Group skill revision 2"
	f.want(200, "PATCH", "/admin/company-agents/"+backup, testAdmin, "", map[string]string{"name": "Backup revision 2"})
	f.assignAgent(scope.WorkspaceID, scope.ProjectID, backup)
	backupPin := settings.Agents[backup]
	backupPin.AssignmentRevision = 2
	backupPin.CompanyRevision = 2
	settings.Agents[backup] = backupPin
	secondRevision := publish(firstRevision)
	firstReceipt := notSent(f, first)
	if task := unpack[Task](t, firstReceipt); task.Status != "queued" {
		t.Fatalf("confirmed Group non-delivery did not requeue: %+v", task)
	}
	second := claim(other, groupTask, "fallback")
	pw10CheckResources(t, second, backup, backupRef, oldGroupText)
	if second.TaskID != first.TaskID || second.LeaseVersion != first.LeaseVersion+1 {
		t.Fatalf("Group fallback skipped a lease version or used a different task: %+v", second)
	}
	if !pw06EqualReply(t, firstReceipt.body, notSent(other, first).body) {
		t.Fatal("replayed finish changed after issuing the backup lease")
	}
	answer := model(f, second, 200)
	if !pw06EqualReply(t, answer.body, model(other, second, 200).body) || backupSource.modelCalls.Load() != 1 {
		t.Fatalf("model replay changed the receipt or made another upstream call, calls=%d", backupSource.modelCalls.Load())
	}
	const result = "pw10-result"
	completed := f.finish(200, node, worker, second, "succeeded", result)
	if !pw06EqualReply(t, completed.body, other.finish(200, node, worker, second, "succeeded", result).body) {
		t.Fatal("success replay changed the original receipt")
	}
	view := pw06Trace(t, queue, groupTask)
	attempts := view.Dispatch.Attempts
	if view.Task.ProjectID != scope.ProjectID || view.Task.WorkspaceID != scope.WorkspaceID ||
		view.Task.Status != "succeeded" || view.Task.ResultRef != result || view.Dispatch.PublicationRevision != firstRevision || len(attempts) != 2 ||
		attempts[0].AttemptID != first.AttemptID || attempts[0].ProviderID != primary || attempts[0].Outcome != "not_sent" ||
		attempts[1].AttemptID != second.AttemptID || attempts[1].ProviderID != backup || attempts[1].ProviderModelID != "summary-v1" ||
		attempts[1].CompanyRevision != 1 || attempts[1].AssignmentRevision != 1 || attempts[1].Outcome != "succeeded" {
		t.Fatalf("Group did not retain both attempts from its admitted publication: %+v", view.Dispatch)
	}
	if p := unpack[Project](t, f.want(200, "GET", projectPath, testAdmin, "", nil)); p.ModelRequestsUsed != 1 || p.ModelRequestsReserved != 0 {
		t.Fatalf("model request accounting after replay: used=%d reserved=%d", p.ModelRequestsUsed, p.ModelRequestsReserved)
	}
	costPath := "/admin/costs?workspace_id=" + scope.WorkspaceID + "&project_id=" + scope.ProjectID + "&task_id=" + groupTask + "&source=task_fee"
	costs := unpack[costPage](t, f.want(200, "GET", costPath, testAdmin, "", nil))
	if len(costs.Entries) != 1 || costs.Entries[0].AgentID != primary || costs.Entries[0].EffectiveAgentID == nil || *costs.Entries[0].EffectiveAgentID != backup || costs.Entries[0].TaskFee == nil || *costs.Entries[0].TaskFee != "120" {
		t.Fatalf("Group success did not charge exactly one fee for the backup Agent: %+v", costs.Entries)
	}

	group.IdempotencyKey = "running-before-group-pause"
	beforePause := claim(f, pw06Submit(t, queue, key, group), "before-group-pause")
	checkFault(t, model(f, beforePause, 502), "workbench_model_not_sent")
	group.IdempotencyKey = "queued-before-group-pause"
	queuedBeforePause := pw06Submit(t, queue, key, group)
	pausedGroup := settings.Groups[groupID]
	pausedGroup.Disabled = true
	settings.Groups[groupID] = pausedGroup
	pausedRevision := publish(secondRevision)

	pw06Denied(t, queue, key, group, "unpublished") // Replay rechecks eligibility.
	group.IdempotencyKey = "new-during-group-pause"
	pw06Denied(t, queue, key, group, "unpublished")
	if replay := pw06Submit(t, queue, key, direct); replay != directID {
		t.Fatalf("Group pause affected the direct target: %s", replay)
	}
	checkFault(t, other.releaseWant(404, "POST", publicationPath+"/effective-resources", policyTestAuthor,
		map[string]any{"target": group.Target, "agent_id": primary}), "not_found")
	notSent(other, beforePause)
	other.want(204, "POST", nodePath+"/claim", worker, "", claimBody(beforePause.TaskID, "paused-fallback"))
	stopped := pw06Trace(t, queue, beforePause.TaskID)
	if stopped.Task.Status != "queued" || len(stopped.Dispatch.Attempts) != 1 ||
		stopped.Dispatch.Attempts[0].Outcome != "not_sent" ||
		len(stopped.Dispatch.Skipped) != 0 || stopped.Dispatch.PublicationRevision != secondRevision {
		t.Fatalf("paused Group did not preserve the pending fallback after confirmed non-delivery: %+v", stopped)
	}
	other.want(204, "POST", nodePath+"/claim", worker, "", claimBody(queuedBeforePause, "during-group-pause"))
	stopped = pw06Trace(t, queue, queuedBeforePause)
	if stopped.Task.Status != "queued" || len(stopped.Dispatch.Attempts) != 0 || stopped.Dispatch.PublicationRevision != secondRevision {
		t.Fatalf("paused Group assigned a queued task: %+v", stopped)
	}
	retained := pw06Trace(t, queue, groupTask)
	if retained.Task.ResultRef != result || retained.Dispatch.PublicationRevision != firstRevision || !slices.Equal(retained.Dispatch.Attempts, attempts) {
		t.Fatalf("pause changed the completed Group result or attempt history: %+v", retained)
	}
	pausedGroup.Disabled = false
	settings.Groups[groupID] = pausedGroup
	currentRevision := publish(pausedRevision)

	fallback := claim(other, beforePause.TaskID, "resumed-fallback")
	pw10CheckResources(t, fallback, backup, backupRef, groupSkill.Private.TextBody)
	if fallback.LeaseVersion != beforePause.LeaseVersion+1 || fallback.TaskID != beforePause.TaskID {
		t.Fatalf("resumed fallback did not advance the original lease: %+v", fallback)
	}
	f.finish(200, node, worker, fallback, "cancelled", "")
	waiting := claim(f, queuedBeforePause, "resumed-queue")
	pw10CheckResources(t, waiting, primary, primaryRef, groupSkill.Private.TextBody)
	f.finish(200, node, worker, waiting, "cancelled", "")

	resumed := pw06Trace(t, queue, pw06Submit(t, queue, key, group))
	if resumed.Dispatch.PublicationRevision != currentRevision || !slices.Equal(resumed.Dispatch.CandidateAgentIDs, pausedGroup.AgentIDs) {
		t.Fatalf("resumed Group did not use the new version and original member order: %+v", resumed.Dispatch)
	}

	direct.IdempotencyKey, group.IdempotencyKey = "running-before-revoke", "queued-before-revoke"
	running := claim(f, pw06Submit(t, queue, key, direct), "before-revoke")
	queued := pw06Submit(t, queue, key, group)
	grant(other, primary, false)

	pw06Denied(t, queue, key, direct, "policy_denied")
	direct.IdempotencyKey = "direct-after-grant-revoke"
	pw06Denied(t, queue, key, direct, "policy_denied")
	checkFault(t, model(f, running, 403), "policy_denied")
	f.finish(200, node, worker, running, "cancelled", "")
	selected := claim(f, queued, "queued-fallback")
	pw10CheckResources(t, selected, backup, backupRef, groupSkill.Private.TextBody)
	trace := pw06Trace(t, queue, queued).Dispatch
	if trace.PublicationRevision != currentRevision || len(trace.Attempts) != 1 || trace.Attempts[0].CompanyRevision != 2 ||
		!slices.Equal(trace.Skipped, []workbenchSkippedAgent{{primary, "policy_denied"}}) {
		t.Fatalf("claim ignored current grant or publication: %+v", trace)
	}
	grant(f, primary, true)

	// Only the prior attempt used primaryRef. Its fence must still cover the Group result.
	releaseExec(t, db, `WITH disabled AS (
		INSERT INTO gateway_agent_resource_policy_emergencies (id,resource_id,policy_revision,actor,reason,created_at)
		VALUES ('pw10-disable',$1,1,'{}','fixture-incident',clock_timestamp()) RETURNING id,resource_id
	)
	INSERT INTO gateway_agent_resource_policy_emergency_blocks (operation_id,resource_id,workspace_id,project_id)
	SELECT id,resource_id,$2,$3 FROM disabled`, primaryRef.ResourceID, scope.WorkspaceID, scope.ProjectID)
	if blocked := pw06Trace(t, queue, groupTask); blocked.Task.ResultRef != "" || blocked.Task.Status != "succeeded" {
		t.Fatalf("previous attempt's resource fence lost the historical result boundary: %+v", blocked.Task)
	}
	checkFault(t, other.finish(409, node, worker, second, "succeeded", result), "resource_policy_emergency_disabled")
	pw06Denied(t, queue, key, direct, "resource_policy_emergency_disabled")
	directOtherKey := direct
	directOtherKey.IdempotencyKey = "direct-after-emergency"
	pw06Denied(t, queue, key, directOtherKey, "resource_policy_emergency_disabled")

	beat := unpack[nodeHeartbeat](t, other.beatWant(200, nodePath, worker, nil))
	if len(beat.Assignments) != 1 || beat.Assignments[0].AttemptID != selected.AttemptID || !beat.Assignments[0].CancelRequested ||
		beat.Assignments[0].ReasonCode != "resource_policy_emergency_disabled" {
		t.Fatalf("backup must respect the task's earlier fence: %+v", beat.Assignments)
	}
	checkFault(t, model(f, selected, 409), "resource_policy_emergency_disabled")
	f.finish(200, node, worker, selected, "cancelled", "")

	group.IdempotencyKey = "fresh-after-emergency"
	fresh := pw06Submit(t, queue, key, group)
	selected = claim(f, fresh, "fresh-fallback")
	pw10CheckResources(t, selected, backup, backupRef, groupSkill.Private.TextBody)
	if skips := pw06Trace(t, queue, fresh).Dispatch.Skipped; !slices.Equal(skips, []workbenchSkippedAgent{{primary, "resource_policy_emergency_disabled"}}) {
		t.Fatalf("fresh Group did not record the blocked path: %+v", skips)
	}
	f.releaseWant(200, "POST", platformAgentResourcesPath+"/"+backupRef.ResourceID+"/versions/1/revoke", policyTestAuthor,
		map[string]string{"change_reason_code": "fixture_revoke", "idempotency_key": "pw10-revoke"})
	if stopped := pw06Trace(t, queue, fresh).Task; stopped.Status != "cancelling" || stopped.ReasonCode != "resource_revoked" {
		t.Fatalf("revoking the backup's fixed resource did not stop its lease: %+v", stopped)
	}
	f.finish(200, node, worker, selected, "cancelled", "")
	group.IdempotencyKey = "after-backup-resource-revoke"
	pw06Denied(t, queue, key, group, "resource_revoked")
}

func pw10ParallelPost(t *testing.T, a, b fixture, code int, path, token, user string, body any) wireResponse {
	t.Helper()
	type response struct {
		wireResponse
		err error
	}
	start, replies := make(chan struct{}), make(chan response, 2)
	for _, f := range []fixture{a, b} {
		go func() {
			<-start
			wire, err := f.exchange("POST", path, token, user, body)
			replies <- response{wire, err}
		}()
	}
	close(start)
	first, second := <-replies, <-replies
	for _, r := range []response{first, second} {
		if r.err != nil || r.code != code {
			t.Fatalf("parallel POST %s returned %d %s (%v), want %d", path, r.code, r.body, r.err, code)
		}
	}
	if !pw06EqualReply(t, first.body, second.body) {
		t.Fatalf("parallel POST %s issued different responses: %s / %s", path, first.body, second.body)
	}
	return first.wireResponse
}

func pw10CheckResources(t *testing.T, a assignment, agentID string, ref agentresources.Ref, groupText string) {
	t.Helper()
	if a.AssignmentWork == nil || a.AgentID != agentID || a.PolicyAgentResources == nil {
		t.Fatalf("Agent %s did not receive its pinned resource %v: %+v", agentID, ref, a.AssignmentWork)
	}
	var actual string
	found := false
	for _, layer := range a.PolicyAgentResources.InstructionLayers {
		for _, e := range layer.Entries {
			if e.Ref != nil && *e.Ref == ref {
				found = true
			}
			if e.Source == "workbench_group_private" {
				actual = e.TextBody
			}
		}
	}
	if !found {
		t.Fatalf("Agent %s did not receive its pinned resource %v", agentID, ref)
	}
	if actual != groupText {
		t.Fatalf("Agent %s got Group text %q, want %q", agentID, actual, groupText)
	}
}
