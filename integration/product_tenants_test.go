package integration

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/whippet/corgi"
)

func TestPTProductTenants(t *testing.T) {
	h := newHarness(t)
	f := loadPTFixture(t)
	tenants := make([]ptTenant, 0, len(f.Tenants))
	for _, config := range f.Tenants {
		p := f.provision(t, h, config, gateway.AgentPricing{Kind: "free"})
		p.discover(t, f)
		tenants = append(tenants, p)
	}

	operations := make(map[string]ptOperation, len(tenants))
	if !t.Run("PT-3_lost_response_and_host_restart", func(t *testing.T) {
		for _, p := range tenants {
			operations[p.Project] = p.replaySubmission(t, h, f)
		}
	}) {
		return
	}
	if !t.Run("PT-1_project_and_workspace_scope", func(t *testing.T) {
		for _, p := range tenants {
			p.register(t)
			for _, other := range tenants {
				if p.Project == other.Project {
					continue
				}
				id := operations[other.Project].TaskID
				ptError(t, p.consumer, 404, "not_found", "GET", "/v1/tasks/"+id, nil)
				ptError(t, p.consumer, 404, "not_found", "POST", "/v1/tasks", other.newRequest(f, "foreign-agent"))
				p.worker.want(t, 204, "POST", p.nodePath()+"/claim", object{"request_id": "foreign-" + other.Project, "task_id": id})
			}
			t.Logf("%s: one visible Agent, ungranted Workspace and other Projects denied", p.Product)
		}
	}) {
		return
	}
	if !t.Run("PT-2_and_PT-3_retrieval_resume_and_model_budget", func(t *testing.T) {
		for _, p := range tenants {
			p.runToSuccess(t, h, f, tenants, operations[p.Project])
		}
	}) {
		return
	}
	if !t.Run("PT-2_single_project_skill_release_and_restore", func(t *testing.T) {
		f.exerciseSkillRelease(t, h, tenants)
	}) {
		return
	}
	t.Run("PT-4_cancellation_revocation_and_host_fallback", func(t *testing.T) {
		for i := range tenants {
			p := &tenants[i]
			replacement := p.rotateKey(t, h.admin)
			p.exerciseRolloutGate(t, h, f, operations[p.Project])
			for _, other := range tenants {
				if other.Project != p.Project {
					other.discover(t, f)
					id := operations[other.Project].TaskID
					expect(t, other.Product+" retained task access", other.task(t, id).Status, "succeeded")
					probe := other.submit(t, other.newRequest(f, "while-"+p.Project+"-disabled"))
					other.consumer.want(t, 200, "POST", "/v1/tasks/"+probe+"/cancel", nil)
				}
			}
			// Restore ingress with a successor that can still read the earlier task.
			*p = replacement
		}
	})
}

func TestPTConsumerKeyLineage(t *testing.T) {
	h := newHarness(t)
	f := loadPTFixture(t)
	config := f.Tenants[0]
	config.Project, config.Agent, config.Pool = "pt-lineage", "pt-lineage-agent", "pt-lineage-pool"
	original := f.provision(t, h, config, gateway.AgentPricing{Kind: "free"})
	other := original
	other.issueKey(t, h.admin, f)

	request := original.newRequest(f, "application-request")
	taskID := original.submit(t, request)
	ptError(t, other.consumer, 404, "not_found", "GET", "/v1/tasks/"+taskID, nil)
	otherID := other.submit(t, request)
	if otherID == taskID {
		t.Fatal("separate consumer Key lineages shared a task receipt")
	}

	replacement := original.rotateKey(t, h.admin)
	expect(t, "rotated Key reads the original task", replacement.task(t, taskID).ID, taskID)
	expect(t, "rotated Key retries the original submission", replacement.submit(t, request), taskID)
	ptError(t, replacement.consumer, 404, "not_found", "GET", "/v1/tasks/"+otherID, nil)
}

func ptError(t *testing.T, caller api, status int, code, method, path string, input any) {
	t.Helper()
	out := readJSON[struct {
		Error struct{ Code string } `json:"error"`
	}](t, caller.want(t, status, method, path, input))
	expect(t, method+" "+path+" error code", out.Error.Code, code)
}

func (p ptTenant) discover(t *testing.T, f ptFixture) {
	t.Helper()
	agents := readJSON[struct{ Agents []map[string]string }](t,
		p.consumer.want(t, 200, "GET", "/v1/agents?workspace_id="+f.Workspace, nil)).Agents
	if len(agents) != 1 || len(agents[0]) != 2 || agents[0]["id"] != p.Agent || agents[0]["name"] != p.AgentName {
		t.Fatalf("%s should discover only its own Agent ID and name: %v", p.Product, agents)
	}
	ptError(t, p.consumer, 404, "not_found", "GET", "/v1/agents?workspace_id="+f.Ungranted, nil)
}

func (p ptTenant) task(t *testing.T, id string) gateway.Task {
	t.Helper()
	return readJSON[gateway.Task](t, p.consumer.want(t, 200, "GET", "/v1/tasks/"+id, nil))
}

func (p ptTenant) register(t *testing.T) {
	t.Helper()
	p.worker.want(t, 200, "POST", p.nodePath()+"/register", object{
		"kind": "worker", "model_route": "node_direct", "capabilities": []string{p.Capability},
		"ready_models": map[string][]string{p.Project: {p.Model}},
	})
}

type ptWork struct {
	TaskID          string `json:"task_id"`
	AttemptID       string `json:"attempt_id"`
	LeaseVersion    int64  `json:"lease_version"`
	CancelRequested bool   `json:"cancel_requested"`
	ReasonCode      string `json:"reason_code"`
	gateway.AssignmentWork
}

func (p ptTenant) claim(t *testing.T, f ptFixture, id, requestID, skill string) ptWork {
	t.Helper()
	p.register(t)
	work := readJSON[struct{ Assignment ptWork }](t, p.worker.want(t, 200, "POST", p.nodePath()+"/claim", object{
		"request_id": requestID, "task_id": id,
	})).Assignment
	if work.TaskID != id || work.AttemptID == "" || work.LeaseVersion <= 0 || work.CancelRequested ||
		work.ProjectID != p.Project || work.WorkspaceID != f.Workspace || work.UserID != f.User ||
		work.AgentID != p.Agent || work.Capability != p.Capability || work.ModelID != p.Model ||
		work.ModelRoute != "node_direct" || work.ModelRequests != 1 || !slices.Equal(work.Tools, []string{f.Tool}) ||
		!slices.Equal(work.Skills, []string{skill}) || f.Skills[skill] == "" {
		t.Fatalf("%s received an assignment outside its configured scope, model, or Skill version", p.Product)
	}
	return work
}

func (p ptTenant) attemptPath(work ptWork) string {
	return p.nodePath() + "/attempts/" + work.AttemptID
}

func ptCompletion(work ptWork, status, ref string) object {
	payload := object{"lease_version": work.LeaseVersion, "status": status, "reclaimed": true}
	if ref != "" {
		payload["result_ref"] = ref
	}
	return payload
}

func (p ptTenant) finish(t *testing.T, work ptWork, status, ref string) gateway.Task {
	t.Helper()
	finished := readJSON[gateway.Task](t, p.worker.want(t, 200, "POST", p.attemptPath(work)+"/finish", ptCompletion(work, status, ref)))
	expect(t, p.Product+" finish status", finished.Status, status)
	expect(t, p.Product+" finish result reference", finished.ResultRef, ref)
	return finished
}

func (p ptTenant) runToSuccess(t *testing.T, h harness, f ptFixture, tenants []ptTenant, operation ptOperation) {
	t.Helper()
	id := operation.TaskID
	expect(t, p.Product+" replayed task state", p.task(t, id).Status, "queued")
	work := p.claim(t, f, id, "first-attempt", f.BaselineSkill)
	p.checkSampleAccess(t, f, tenants, work)
	waiting := p.finish(t, work, "waiting_input", "")
	expect(t, p.Product+" waiting reason", waiting.ReasonCode, "input_required")
	resume := object{"input": object{"confirmed": true}, "idempotency_key": "confirm-synthetic-input"}
	for range 2 {
		restarted := readJSON[gateway.Task](t, p.consumer.want(t, 202, "POST", "/v1/tasks/"+id+"/resume", resume))
		expect(t, p.Product+" resume task ID", restarted.ID, id)
	}
	resumed := p.claim(t, f, id, "resumed-attempt", f.BaselineSkill)
	var resumedInput struct{ Confirmed bool }
	if resumed.AttemptID == work.AttemptID || json.Unmarshal(resumed.ResumeInput, &resumedInput) != nil || !resumedInput.Confirmed {
		t.Fatalf("%s resumed without a new attempt or the saved input", p.Product)
	}
	p.useModelBudget(t, h.admin, resumed)
	ref := "pt-results/" + resumed.AttemptID
	p.finish(t, resumed, "succeeded", ref)
	p.finish(t, resumed, "succeeded", ref)
	project := readJSON[gateway.Project](t, h.admin.want(t, 200, "GET", p.projectPath(), nil))
	expect(t, p.Product+" model requests charged after finish replay", project.ModelRequestsUsed, int64(1))
	expect(t, p.Product+" model requests reserved after finish", project.ModelRequestsReserved, int64(0))
	expect(t, p.Product+" configured model budget", project.Policy.ModelRequestBudget, p.ModelBudget)
	host := ptHost{entryEnabled: true, consumer: p.consumer}
	expect(t, p.Product+" current revision result", host.result(t, operation, operation.Request.Input.Revision), ref)
	otherUser := p.consumer
	otherUser.user = "pt-unrelated-user"
	ptError(t, otherUser, 404, "not_found", "GET", "/v1/tasks/"+id, nil)
	t.Logf("%s: own/shared samples readable, foreign private samples denied, one model request settled", p.Product)
}

func (p ptTenant) checkSampleAccess(t *testing.T, f ptFixture, tenants []ptTenant, work ptWork) {
	t.Helper()
	ptError(t, p.worker, 403, "policy_denied", "POST", p.attemptPath(work)+"/tool-grants", object{
		"lease_version": work.LeaseVersion, "call_id": "write-denied", "tool_id": "pt.samples.write",
		"arguments": object{"sample_id": f.SharedSample},
	})
	read := func(sampleID string, allowed bool) {
		t.Helper()
		args := object{"sample_id": sampleID}
		issued := readJSON[gateway.ToolGrant](t, p.worker.want(t, 200, "POST", p.attemptPath(work)+"/tool-grants", object{
			"lease_version": work.LeaseVersion, "call_id": "read-" + sampleID, "tool_id": f.Tool, "arguments": args,
		}))
		path := "/v1/tool-grants/" + issued.ID + "/consume"
		request := object{"arguments": args}
		if sampleID == f.SharedSample {
			for _, other := range tenants {
				if other.Project != p.Project {
					ptError(t, other.consumer, 404, "not_found", "POST", path, request)
				}
			}
		}
		grant := readJSON[gateway.ToolGrant](t, p.consumer.want(t, 200, "POST", path, request))
		if grant.ID == "" || grant != issued || grant.TaskID != work.TaskID || grant.AttemptID != work.AttemptID {
			t.Fatal("consumed tool grant does not match the current attempt")
		}
		value, permitted := f.retrieve(grant, work.Skills[0], sampleID)
		expect(t, p.Product+" scope decision for "+sampleID, permitted, allowed)
		if !allowed {
			expect(t, "denied sample content", value, "")
		}
	}
	read(f.SharedSample, true)
	for _, other := range tenants {
		read(other.Private, other.Project == p.Project)
	}
}

func (p ptTenant) useModelBudget(t *testing.T, admin api, work ptWork) {
	t.Helper()
	project := readJSON[gateway.Project](t, admin.want(t, 200, "GET", p.projectPath(), nil))
	expect(t, p.Product+" model requests before dispatch", project.ModelRequestsUsed, int64(0))
	expect(t, p.Product+" reserved model requests", project.ModelRequestsReserved, int64(1))
	const requestID = "one-synthetic-completion"
	// A deterministic Worker stands in for the provider. Only its receipt and
	// the digest of a synthetic request cross the Gateway boundary.
	digest := sha256.Sum256([]byte(`{"messages":[{"role":"user","content":"Synthetic evidence"}],"stream":false}`))
	payload := object{"lease_version": work.LeaseVersion, "request_id": requestID, "request_sha256": fmt.Sprintf("%x", digest)}
	path := p.attemptPath(work) + "/model"
	for _, dispatch := range []bool{true, false} {
		reserved := readJSON[struct{ Dispatch bool }](t, p.worker.want(t, 200, "POST", path+"/reserve", payload))
		expect(t, "model dispatch on new request or replay", reserved.Dispatch, dispatch)
	}
	payload["request_id"] = "over-attempt-budget"
	ptError(t, p.worker, 409, "model_budget_exhausted", "POST", path+"/reserve", payload)
	p.worker.want(t, 200, "POST", path+"/settle", object{
		"lease_version": work.LeaseVersion, "request_id": requestID, "status": "succeeded",
	})
}

func (p ptTenant) submit(t *testing.T, request ptTaskRequest) string {
	t.Helper()
	id := readJSON[gateway.Task](t, p.consumer.want(t, 202, "POST", "/v1/tasks", request)).ID
	if id == "" {
		t.Fatal("accepted task has no ID")
	}
	return id
}
