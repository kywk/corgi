package integration

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/internal/gateway"
)

const customerAssistantExamples = "../examples/customer-assistant/"

func customerAssistantFile(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(customerAssistantExamples + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestCustomerAssistantBaselineSchema(t *testing.T) {
	spec, err := os.ReadFile("../docs/requirements/customer-assistant-consumer/spec.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, found := strings.Cut(string(spec), "### CA-3 輸出 schema")
	if !found {
		t.Fatal("missing CA-3 schema section")
	}
	readSchema := func(text string) object {
		t.Helper()
		_, fenced, found := strings.Cut(text, "```json\n")
		if !found {
			t.Fatal("missing JSON schema")
		}
		schema, _, found := strings.Cut(fenced, "\n```")
		if !found {
			t.Fatal("unterminated JSON schema")
		}
		return readJSON[object](t, response{body: []byte(schema)})
	}
	if !reflect.DeepEqual(readSchema(string(customerAssistantFile(t, "platform-harness.txt"))), readSchema(section)) {
		t.Fatal("the Harness schema differs from CA-3")
	}
}

func TestCustomerAssistantBaseline(t *testing.T) {
	policyBody := json.RawMessage(customerAssistantFile(t, "platform-policy-draft.json"))
	policy := readJSON[struct {
		Settings agentresources.PlatformPolicyRules `json:"settings"`
	}](t, response{body: policyBody}).Settings
	expect(t, "platform policy baseline", policy.Baseline.State, agentresources.PlatformPolicyBlocked)
	expect(t, "customer support Project count", len(policy.ProjectOverrides), 3)

	const sampleWorkspace, policyholderID = "sample-support", "policyholder-support"
	const pool, nodeID = "support-pool", "support-worker"
	policyholder := project{workspace: sampleWorkspace, id: policyholderID, pool: pool}
	host := fixtureResourceHost(policyholder, nodeID, "gateway")
	host.RuntimeCapabilities = append(host.RuntimeCapabilities, agentresources.GatewayToolsOnly)
	h := newHarness(t, nil, host)
	h.createWorkspace(t, sampleWorkspace)
	h.configureGatewayModel(t, sampleWorkspace)
	company := readJSON[gateway.CompanyAgent](t, h.admin.want(t, 201, "POST", companyAgentsPath,
		json.RawMessage(customerAssistantFile(t, "company-agent.json"))))
	projectPolicy := fixturePolicy(pool, []string{company.ModelID}, nil)
	projectPolicy["capabilities"] = []string{company.Capability}
	projectPolicy["tools"] = []string{}
	for _, override := range policy.ProjectOverrides {
		h.admin.want(t, 201, "POST", "/v1/admin/workspaces/"+override.WorkspaceID+"/projects", object{
			"id": override.ProjectID, "name": override.ProjectID, "limits": projectPolicy, "policy": projectPolicy,
		})
	}

	const platformLibrary = "/v1/admin/agent-resources"
	harnessText := string(customerAssistantFile(t, "platform-harness.txt"))
	guardrail := publishCustomerAssistantResource(t, h.admin, platformLibrary, "harness", "support-guardrail", "客服平台護欄", harnessText, []string{})
	policyPath := platformLibrary + "/" + guardrail.ResourceID + "/policy"
	draft := readJSON[struct {
		Version int64 `json:"draft_version"`
	}](t, h.admin.want(t, 200, "PUT", policyPath+"/draft", policyBody))
	check := readJSON[struct {
		ID       string                         `json:"preflight_id"`
		Digest   string                         `json:"preflight_digest"`
		Version  int64                          `json:"draft_version"`
		Blockers []gateway.AgentResourceProblem `json:"blockers"`
	}](t, h.admin.want(t, 200, "POST", policyPath+"/draft/preflight", object{"expected_draft_version": draft.Version}))
	if len(check.Blockers) != 0 {
		t.Fatalf("policy preflight blockers: %+v", check.Blockers)
	}
	binding := object{"expected_draft_version": check.Version, "preflight_id": check.ID, "preflight_digest": check.Digest}
	reviewer := h.admin
	reviewer.actor = "fixture-reviewer"
	binding["reason"] = "baseline-reviewed"
	reviewer.want(t, 200, "POST", policyPath+"/draft/approve", binding)
	delete(binding, "reason")
	binding["idempotency_key"] = "publish-support-policy"
	h.admin.want(t, 200, "POST", policyPath+"/publish", binding)

	skillText := string(customerAssistantFile(t, "policyholder-skill.txt"))
	projectLibrary := projectPath(sampleWorkspace, policyholderID) + "/agent-resources"
	skill := publishCustomerAssistantResource(t, h.admin, projectLibrary, "skill", "policyholder-vocabulary", "保戶客服詞彙", skillText, []string{})
	toolSkill := publishCustomerAssistantResource(t, h.admin, projectLibrary, "skill", "tool-skill", "範例工具 Skill", "範例查詢。", []string{"sample.lookup"})
	assignmentBody := json.RawMessage(customerAssistantFile(t, "assignment.json"))
	var taskID string
	for _, override := range policy.ProjectOverrides {
		p := project{workspace: override.WorkspaceID, id: override.ProjectID, pool: pool}
		path := projectPath(p.workspace, p.id) + "/agents/" + company.ID
		h.admin.want(t, 200, "PUT", path, assignmentBody)
		wantError(t, h.admin, 403, "policy_denied", "PATCH", path, object{"domain_instructions": "客服範例指示。"})
		if p.id == policyholderID {
			resources := agentresources.Customization{
				HarnessRefs: []agentresources.Ref{}, ProjectSkillRefs: []agentresources.Ref{skill}, ManualSkills: []agentresources.ManualSkill{},
			}
			h.admin.want(t, 200, "PATCH", path, object{"agent_resources": resources})
			resources.ProjectSkillRefs = []agentresources.Ref{toolSkill}
			wantError(t, h.admin, 403, "policy_denied", "PATCH", path, object{"agent_resources": resources})
			resources.ProjectSkillRefs = []agentresources.Ref{skill}
			resources.ManualHarness = "範例補充。"
			wantError(t, h.admin, 403, "policy_denied", "PATCH", path, object{"agent_resources": resources})
		}
		assigned := readJSON[gateway.WorkspaceAgentAssignment](t, h.admin.want(t, 200, "GET", path, nil))
		if assigned.ResourceDelegation == nil || *assigned.ResourceDelegation != (agentresources.Delegation{UseProjectSkills: true}) ||
			assigned.Customization.DomainInstructions != "" {
			t.Fatalf("%s has unexpected assignment delegation or domain instructions: %+v", p.id, assigned)
		}
		preview := readJSON[struct {
			Resolution agentresources.PolicySnapshot `json:"policy_resolution"`
		}](t, h.admin.want(t, 200, "POST", path+"/agent-resources/preview", object{
			"agent_revision": assigned.Agent.Revision, "assignment_revision": assigned.Revision,
		})).Resolution.Resolution
		expect(t, p.id+" effective tools", len(preview.ToolAllowlist), 0)
		expect(t, p.id+" instruction layers", len(preview.InstructionLayers), 2)
		required := preview.InstructionLayers[0]
		expect(t, p.id+" priority layer", required.Layer, agentresources.PlatformRequired)
		if len(required.Entries) != 1 || required.Entries[0].Ref == nil || *required.Entries[0].Ref != guardrail {
			t.Fatalf("%s does not pin the shared Harness: %+v", p.id, required)
		}
		if p.id == policyholderID {
			entries := preview.InstructionLayers[1].Entries
			if len(entries) != 1 || entries[0].Ref == nil || *entries[0].Ref != skill {
				t.Fatalf("expected the Project domain Skill: %+v", entries)
			}
		}
		revision := h.publish(t, p, company.ID)
		p.consumer = h.projectKey(t, p)
		p.requireAgentTarget(t, revision, company.ID)
		if p.id == policyholderID {
			policyholder = p
			taskID = readJSON[task](t, p.consumer.want(t, 202, "POST", "/v1/tasks", object{
				"target": object{"type": "agent", "id": company.ID}, "idempotency_key": "support-example",
				"input": object{"text": "我可以在哪裡查看文件？", "feature_candidates": []string{"policy-documents"}},
			})).ID
		}
	}
	if taskID == "" {
		t.Fatal("the synthetic host did not receive a task ID")
	}
	node := h.admin
	node.actor = ""
	node.token = h.issueNode(t, nodeID, pool, "managed", "gateway", policyholder)
	registration := gatewayFixtureRegistration()
	registration["capabilities"] = []string{company.Capability}
	caps := fixtureResourceCapabilities()
	caps.RuntimeCapabilities = host.RuntimeCapabilities
	registration["agent_resource_capabilities"] = caps
	node.want(t, 200, "POST", "/v1/nodes/"+nodeID+"/register", registration)
	work := claimFixtureTask(t, node, nodeID, taskID)
	expect(t, "worker tools", len(work.Tools), 0)
	if work.PolicyResources == nil {
		t.Fatal("the worker did not receive a policy manifest")
	}
	layers := work.PolicyResources.InstructionLayers
	expect(t, "Harness loaded by worker", layers[0].Entries[0].TextBody, harnessText)
	expect(t, "Skill loaded by worker", layers[1].Entries[0].TextBody, skillText)
	finishFixtureTask(t, node, nodeID, work, "succeeded")
	expect(t, "task result", policyholder.task(t, taskID).Status, "succeeded")
}

func publishCustomerAssistantResource(t *testing.T, admin api, collection, kind, slug, name, body string, tools []string) agentresources.Ref {
	t.Helper()
	created := readJSON[struct {
		Draft gateway.AgentResourceDraft `json:"draft"`
	}](t, admin.want(t, 201, "POST", collection, object{
		"kind": kind, "change_reason_code": "support-baseline", "idempotency_key": "create-" + slug,
		"settings": gateway.AgentResourceSettings{Slug: slug, Name: name, ContentFormat: "text/plain", TextBody: body, RequiredTools: tools},
	}))
	path := collection + "/" + created.Draft.ResourceID
	check := readJSON[gateway.AgentResourcePreflight](t, admin.want(t, 200, "POST", path+"/draft/preflight",
		object{"expected_draft_version": created.Draft.DraftVersion}))
	if len(check.Blockers) != 0 {
		t.Fatalf("%s resource preflight blockers: %+v", slug, check.Blockers)
	}
	return readJSON[agentresources.Ref](t, admin.want(t, 200, "POST", path+"/publish", object{
		"expected_draft_version": check.DraftVersion, "idempotency_key": "publish-" + slug,
	}))
}
