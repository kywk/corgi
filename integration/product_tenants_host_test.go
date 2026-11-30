package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/whippet/corgi"
)

type ptTaskInput struct {
	Operation string `json:"operation"`
	SampleID  string `json:"sample_id"`
	Revision  int    `json:"revision"`
}

type ptTaskRequest struct {
	Workspace string      `json:"workspace_id"`
	Agent     string      `json:"agent_id"`
	Input     ptTaskInput `json:"input"`
	Key       string      `json:"idempotency_key"`
}

func (p ptTenant) newRequest(f ptFixture, key string) ptTaskRequest {
	return ptTaskRequest{Workspace: f.Workspace, Agent: p.Agent, Key: key,
		Input: ptTaskInput{Operation: p.Capability, SampleID: f.SharedSample, Revision: 1}}
}

type ptOperation struct {
	Project string        `json:"project_id"`
	User    string        `json:"user_id"`
	Request ptTaskRequest `json:"request"`
	TaskID  string        `json:"task_id,omitempty"`
}

func (op ptOperation) save(t *testing.T, path string) {
	t.Helper()
	data, err := json.Marshal(op)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func loadPTOperation(t *testing.T, path string) ptOperation {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return readJSON[ptOperation](t, response{body: data})
}

// ptHost exercises a synthetic host's decisions at the Gateway boundary.
type ptHost struct {
	consumer     api
	entryEnabled bool
}

func (host ptHost) run(req ptTaskRequest, fromCI bool) (string, response, error) {
	output := fmt.Sprintf("%s/revision/%d", req.Input.Operation, req.Input.Revision)
	if !host.entryEnabled || fromCI || host.consumer.user == "" {
		return output, response{}, nil
	}
	reply, err := host.consumer.request(context.Background(), "POST", "/v1/tasks", req)
	return output, reply, err
}

func (host ptHost) result(t *testing.T, op ptOperation, currentRevision int) string {
	t.Helper()
	if currentRevision != op.Request.Input.Revision || host.consumer.user != op.User {
		return ""
	}
	reply, err := host.consumer.request(context.Background(), "GET", "/v1/tasks/"+op.TaskID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if reply.status == 401 || reply.status == 404 {
		return ""
	}
	expect(t, "host result lookup", reply.status, 200)
	value := readJSON[gateway.Task](t, reply)
	if value.Status != "succeeded" || value.ID != op.TaskID || value.ProjectID != op.Project ||
		value.WorkspaceID != op.Request.Workspace || value.UserID != op.User || value.AgentID != op.Request.Agent {
		return ""
	}
	return value.ResultRef
}

func (p ptTenant) replaySubmission(t *testing.T, h harness, f ptFixture) ptOperation {
	t.Helper()
	path := filepath.Join(t.TempDir(), "operation.json")
	request := p.newRequest(f, "gateway-replay")
	ptOperation{Project: p.Project, User: f.User, Request: request}.save(t, path)
	host := ptHost{consumer: p.consumer, entryEnabled: true}
	host.consumer.base = h.proxy.base
	host.consumer.client = h.proxy.client
	seen := h.proxy.count("/v1/tasks", 202)
	h.proxy.dropNext("/v1/tasks", 202)
	_, reply, err := host.run(request, false)
	if err == nil || reply.status != 0 {
		t.Fatal("host received the submit response that should have been dropped")
	}
	expect(t, "Gateway accepted before the disconnect", h.proxy.count("/v1/tasks", 202), seen+1)

	// A new host uses only its persisted operation and injected consumer identity.
	stored := loadPTOperation(t, path)
	resumedHost := ptHost{consumer: p.consumer, entryEnabled: true}
	expect(t, "persisted original user", stored.User, resumedHost.consumer.user)
	expect(t, "persisted operation revision and retry key", stored.Request, request)
	_, accepted, err := resumedHost.run(stored.Request, false)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, "host replay response", accepted.status, 202)
	stored.TaskID = readJSON[gateway.Task](t, accepted).ID
	if stored.TaskID == "" {
		t.Fatal("replay did not return a task ID")
	}
	stored.save(t, path)
	stored = loadPTOperation(t, path)
	expect(t, "repeat submission uses the same task", p.submit(t, stored.Request), stored.TaskID)

	changed := stored.Request
	changed.Input.Revision++
	ptError(t, p.consumer, 409, "idempotency_conflict", "POST", "/v1/tasks", changed)
	listed := readJSON[struct{ Tasks []gateway.Task }](t, h.admin.want(t, 200, "GET",
		"/v1/admin/tasks?limit=2&project_id="+p.Project+"&workspace_id="+f.Workspace, nil)).Tasks
	if len(listed) != 1 || listed[0].ID != stored.TaskID {
		t.Fatalf("%s should have exactly one task after response loss and replay", p.Product)
	}
	t.Logf("%s: operation revision %d persisted, replay found exactly one task, changed input returned 409", p.Product, stored.Request.Input.Revision)
	return stored
}

func (p ptTenant) exerciseRolloutGate(t *testing.T, h harness, f ptFixture, success ptOperation) {
	t.Helper()
	cancelID := p.submit(t, p.newRequest(f, "cancel-with-late-result"))
	work := p.claim(t, f, cancelID, "cancel-attempt", f.BaselineSkill)
	cancel := readJSON[gateway.Task](t, p.consumer.want(t, 200, "POST", "/v1/tasks/"+cancelID+"/cancel", nil))
	expect(t, "active cancellation state", cancel.Status, "cancelling")
	p.reclaimStopped(t, work, "cancelled")
	expect(t, "cancelled task result reference", p.task(t, cancelID).ResultRef, "")

	failedID := p.submit(t, p.newRequest(f, "deterministic-failure"))
	failed := p.finish(t, p.claim(t, f, failedID, "failed-attempt", f.BaselineSkill), "failed", "")
	expect(t, "failed task reason", failed.ReasonCode, "execution_failed")

	host := ptHost{consumer: p.consumer, entryEnabled: true}
	expect(t, "late result for a superseded operation revision", host.result(t, success, success.Request.Input.Revision+1), "")

	request := p.newRequest(f, "guarded-ingress")
	host.consumer.base, host.consumer.client = h.proxy.base, h.proxy.client
	seen := h.proxy.count("/v1/tasks", 0)
	checkDeterministic := func(host ptHost, fromCI bool) {
		t.Helper()
		value, reply, err := host.run(request, fromCI)
		if err != nil {
			t.Fatal(err)
		}
		expect(t, "deterministic operation result", value, p.Capability+"/revision/1")
		expect(t, "requests sent with the AI entry gated", reply.status, 0)
		expect(t, "Gateway requests after the gate", h.proxy.count("/v1/tasks", 0), seen)
	}
	checkDeterministic(host, true)
	missingUser := host
	missingUser.consumer.user = ""
	checkDeterministic(missingUser, false)
	ptError(t, missingUser.consumer, 401, "unauthenticated", "POST", "/v1/tasks", request)

	revokedID := p.submit(t, p.newRequest(f, "revoke-active-credential"))
	active := p.claim(t, f, revokedID, "revoked-attempt", f.BaselineSkill)
	h.admin.want(t, 204, "DELETE", p.projectPath()+"/keys/"+p.keyID, nil)
	p.reclaimStopped(t, active, "policy_revoked")
	ptError(t, p.consumer, 401, "unauthenticated", "GET", "/v1/agents?workspace_id="+f.Workspace, nil)
	ptError(t, p.consumer, 401, "unauthenticated", "POST", "/v1/tasks", request)
	ptError(t, p.consumer, 401, "unauthenticated", "GET", "/v1/tasks/"+success.TaskID, nil)
	expect(t, "revoked host cannot use a previous result", host.result(t, success, success.Request.Input.Revision), "")
	host.entryEnabled = false
	seen = h.proxy.count("/v1/tasks", 0)
	checkDeterministic(host, false)
	t.Logf("%s: reclaimed cancellation, stale worker result rejected, revoked key denied, gated host continued deterministically", p.Product)
}

func (p ptTenant) reclaimStopped(t *testing.T, work ptWork, reason string) {
	t.Helper()
	beat := readJSON[struct{ Assignments []ptWork }](t, p.worker.want(t, 200, "POST", p.nodePath()+"/heartbeat", nil))
	if len(beat.Assignments) != 1 || !beat.Assignments[0].CancelRequested || beat.Assignments[0].ReasonCode != reason ||
		beat.Assignments[0].AttemptID != work.AttemptID || beat.Assignments[0].LeaseVersion != work.LeaseVersion {
		t.Fatalf("Worker did not receive %s for the original lease", reason)
	}
	ptError(t, p.worker, 409, "stale_lease", "POST", p.attemptPath(work)+"/finish", ptCompletion(work, "succeeded", "pt-results/late"))
	reclaimed := p.finish(t, work, "cancelled", "")
	expect(t, "reclaimed task reason", reclaimed.ReasonCode, reason)
}
