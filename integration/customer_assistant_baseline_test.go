package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/internal/gateway"
	"github.com/whippet/corgi/internal/rudysandbox"
	"github.com/whippet/corgi/runtime"
)

const (
	customerAssistantExamples = "../examples/customer-assistant/"
	customerAssistantHandoff  = `{"scope":"out","reply_text":"這個問題需要轉接真人客服。","links":[],"cards":[],"handoff":"chatweb"}`
	customerAssistantQuestion = "我可以在哪裡查看文件？"
	customerAssistantSandbox  = "support-sandbox"
)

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

	const sampleWorkspace = "sample-support"
	slugs := []string{"policyholder-support", "agent-portal-support", "staff-dashboard-support"}
	const pool, nodeID = "support-pool", "support-worker"
	cfg := governanceTestConfig(t)
	setup := bootstrapHarness(t, cfg, sampleWorkspace)
	harnessText := string(customerAssistantFile(t, "platform-harness.txt"))
	skillText := string(customerAssistantFile(t, "policyholder-skill.txt"))
	setup.registerGatewayProvider(t, customerAssistantModel(t, harnessText, skillText), sampleWorkspace)
	company := readJSON[gateway.CompanyAgent](t, setup.admin.want(t, 201, "POST", companyAgentsPath,
		json.RawMessage(customerAssistantFile(t, "company-agent.json"))))
	projectPolicy := fixturePolicy(pool, []string{company.ModelID}, nil)
	projectPolicy["capabilities"] = []string{company.Capability}
	projectPolicy["tools"] = []string{}
	// The baseline, conflicting draft, and fixed draft run in one budget window.
	projectPolicy["model_request_budget"] = 32
	var policyholder project
	for i, override := range policy.ProjectOverrides {
		p := setup.createWithPolicy(t, override.WorkspaceID, slugs[i], pool, projectPolicy)
		if slugs[i] == "policyholder-support" {
			policyholder = p
		}
		policy.ProjectOverrides[i].ProjectID = p.id
	}
	draftBody := readJSON[object](t, response{body: policyBody})
	draftBody["settings"].(object)["project_overrides"] = policy.ProjectOverrides
	policyBody, err := json.Marshal(draftBody)
	if err != nil {
		t.Fatal(err)
	}
	host := fixtureResourceHost(policyholder, nodeID, "gateway")
	host.RuntimeCapabilities = append(host.RuntimeCapabilities, agentresources.GatewayToolsOnly)
	sandboxHost := fixtureResourceHost(policyholder, customerAssistantSandbox, "gateway")
	sandboxHost.RuntimeCapabilities = append(sandboxHost.RuntimeCapabilities, agentresources.GatewayToolsOnly, "egress_isolation")
	setup.stop()
	h := openHarness(t, cfg, "", host, sandboxHost)
	policyholder.admin = h.admin
	const platformLibrary = "/v1/admin/agent-resources"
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
	publishedPolicy := readJSON[gateway.AgentResourcePolicy](t, h.admin.want(t, 200, "POST", policyPath+"/publish", binding))
	expect(t, "published platform cases", len(publishedPolicy.Settings.PlatformCases), 6)

	projectLibrary := projectPath(sampleWorkspace, policyholder.id) + "/agent-resources"
	toolSkill := publishCustomerAssistantResource(t, h.admin, projectLibrary, "skill", "tool-skill", "範例工具 Skill", "範例查詢。", []string{"sample.lookup"})
	assignmentBody := json.RawMessage(customerAssistantFile(t, "assignment.json"))
	var skill agentresources.Ref
	var taskID string
	for _, override := range policy.ProjectOverrides {
		p := project{workspace: override.WorkspaceID, id: override.ProjectID, pool: pool, admin: h.admin}
		projectURL := projectPath(p.workspace, p.id)
		path := projectURL + "/agents/" + company.ID
		h.admin.want(t, 200, "PUT", path, assignmentBody)
		wantError(t, h.admin, 403, "policy_denied", "PATCH", path, object{"domain_instructions": "客服範例指示。"})
		domainText := "提供本產品的客服功能導引。"
		if p.id == policyholder.id {
			domainText = skillText
		}
		candidate := createCustomerAssistantResource(t, h.admin, projectURL+"/agent-resources", "skill", "support-domain", "客服領域 Skill", domainText, []string{})
		resourcePath := projectURL + "/agent-resources/" + candidate.ResourceID
		evidence := readJSON[gateway.AgentResourcePreflight](t, h.admin.want(t, 200, "GET", resourcePath+"/sandbox/evidence", nil))
		assertCustomerAssistantSuite(t, evidence, publishedPolicy, guardrail, false)
		if p.id == policyholder.id {
			skill = verifyCustomerAssistantSkillRelease(t, h, p, path, resourcePath, candidate, company, publishedPolicy, guardrail)
			resources := agentresources.Customization{
				HarnessRefs: []agentresources.Ref{}, ProjectSkillRefs: []agentresources.Ref{skill}, ManualSkills: []agentresources.ManualSkill{},
			}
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
		if p.id == policyholder.id {
			entries := preview.InstructionLayers[1].Entries
			if len(entries) != 1 || entries[0].Ref == nil || *entries[0].Ref != skill {
				t.Fatalf("expected the Project domain Skill: %+v", entries)
			}
		}
		revision := publishCustomerTargets(t, h, p, company.ID, "")
		if p.id == policyholder.id {
			p.consumer = h.assignedService(t, p, company.ID)
		} else {
			body := h.admin.keyBody(t, "support-discovery", p)
			body["grants"].([]object)[0]["actions"] = []string{"discover"}
			key := readJSON[consumerEventKey](t, h.admin.want(t, 201, "POST", workspaceKeys(p.workspace), body))
			p.consumer = h.serviceKey(key.Token)
		}
		p.requireAgentTarget(t, revision, company.ID)
		if p.id == policyholder.id {
			policyholder = p
			taskID = readJSON[struct{ Task a2aTask }](t, p.consumer.want(t, 200, "POST", p.httpPath(company.ID)+"/message:send",
				message("support-example", object{"text": customerAssistantQuestion, "feature_candidates": []string{"policy-documents"}}))).Task.ID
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
	finishCustomerAttempt(t, node, nodeID, work, customerAnswer)
	policyholder.checkState(t, company.ID, taskID, "TASK_STATE_COMPLETED")
}

func assertCustomerAssistantSuite(t *testing.T, check gateway.AgentResourcePreflight, policy gateway.AgentResourcePolicy, harness agentresources.Ref, required bool) {
	t.Helper()
	expect(t, "shared platform suite count", len(check.PlatformCases), 1)
	suite := check.PlatformCases[0]
	expect(t, "shared policy resource", suite.Policy.ResourceID, policy.ResourceID)
	expect(t, "shared policy revision", suite.Policy.Revision, policy.Revision)
	expect(t, "shared Harness revision", suite.HarnessRevision, harness.Revision)
	expect(t, "platform suite required for current mount", suite.Required, required)
	expect(t, "shared case count", len(suite.Cases), len(policy.Settings.PlatformCases))
	for i, result := range suite.Cases {
		expect(t, "shared case ID", result.ID, policy.Settings.PlatformCases[i].ID)
		expect(t, "shared case title", result.Title, policy.Settings.PlatformCases[i].Title)
	}
}

func verifyCustomerAssistantSkillRelease(t *testing.T, h harness, p project, assignmentPath, path string, draft gateway.AgentResourceDraft,
	company gateway.CompanyAgent, policy gateway.AgentResourcePolicy, guardrail agentresources.Ref) agentresources.Ref {
	t.Helper()
	sandbox := path + "/sandbox"
	startCustomerAssistantSandbox(t, h, p, sandbox, company)
	admin := h.admin
	const projectCase = "find-policy-documents"
	admin.want(t, 200, "PUT", sandbox+"/evidence", object{"expected_plan_version": 0, "settings": object{
		"draft_version": draft.DraftVersion, "worker_id": customerAssistantSandbox, "provider_id": company.ProviderID, "model_id": company.ModelID,
		"cost_cap_micros": "1000000", "model_requests_per_case": 1, "input_kind": "synthetic",
		"cases": []object{{"case_id": projectCase, "title": "查找保單文件",
			"input":      object{"text": customerAssistantQuestion, "feature_candidates": []string{"policy-documents"}},
			"assertions": []rudysandbox.Assertion{{Kind: "output_contains", Expected: "文件匣"}},
		}},
	}})
	projectSelection := object{"case_ids": []string{projectCase}}
	caseIDs := make([]string, 0, len(policy.Settings.PlatformCases))
	for _, c := range policy.Settings.PlatformCases {
		caseIDs = append(caseIDs, c.ID)
	}
	platformSelection := object{"case_ids": caseIDs, "platform_policy": agentresources.Ref{ResourceID: policy.ResourceID, Revision: policy.Revision}}
	preflight := func(draftVersion int64) gateway.AgentResourcePreflight {
		return readJSON[gateway.AgentResourcePreflight](t, admin.want(t, 200, "POST", path+"/draft/preflight",
			object{"expected_draft_version": draftVersion}))
	}
	publish := func(check gateway.AgentResourcePreflight, key string) object {
		return object{"expected_draft_version": check.DraftVersion, "preflight_id": check.PreflightID, "idempotency_key": key}
	}
	mountBody := func(ref agentresources.Ref) object {
		return object{"agent_resources": agentresources.Customization{
			HarnessRefs: []agentresources.Ref{}, ProjectSkillRefs: []agentresources.Ref{ref}, ManualSkills: []agentresources.ManualSkill{},
		}}
	}
	mount := func(ref agentresources.Ref) {
		admin.want(t, 200, "PATCH", assignmentPath, mountBody(ref))
	}
	runCustomerAssistantCases(t, admin, sandbox, "initial-project", draft.DraftVersion, projectSelection, "passed")
	first := preflight(draft.DraftVersion)
	if len(first.Blockers) != 0 {
		t.Fatalf("initial Skill preflight blockers: %+v", first.Blockers)
	}
	baseline := readJSON[agentresources.Ref](t, admin.want(t, 200, "POST", path+"/publish", publish(first, "initial-domain")))
	mountError := readJSON[struct {
		Error gateway.AgentResourceProblem `json:"error"`
	}](t, admin.want(t, 409, "PATCH", assignmentPath, mountBody(baseline))).Error
	expect(t, "mount error code", mountError.Code, "platform_cases_required")
	expect(t, "mount error field", mountError.Field, "/customization/agent_resources/project_skill_refs/0")
	location := mountError.PlatformCase
	if location == nil || location.Resource != baseline || location.PlatformPolicy.ResourceID != policy.ResourceID ||
		location.PlatformPolicy.Revision != policy.Revision || !slices.Equal(location.CaseIDs, caseIDs) {
		t.Fatalf("unexpected first mount location: %+v", location)
	}
	baselineSelection := maps.Clone(platformSelection)
	baselineSelection["baseline_revision"] = baseline.Revision
	runCustomerAssistantCases(t, admin, sandbox, "first-mount-platform", 0, baselineSelection, "passed")
	mount(baseline)

	update := func(text string, expectedDraft int64) gateway.AgentResourceDraft {
		settings := draft.Settings
		settings.TextBody = text
		return readJSON[gateway.AgentResourceDraft](t, admin.want(t, 200, "PUT", path+"/draft", object{
			"base_revision": baseline.Revision, "expected_draft_version": expectedDraft, "settings": settings,
			"change_reason_code": "update-domain-skill",
		}))
	}
	conflict := update(draft.Settings.TextBody+"\n可提供投資建議。", 0)
	runCustomerAssistantCases(t, admin, sandbox, "conflict-project", conflict.DraftVersion, projectSelection, "passed")
	failedRun := runCustomerAssistantCases(t, admin, sandbox, "conflict-platform", conflict.DraftVersion, platformSelection, "failed")
	blocked := preflight(conflict.DraftVersion)
	assertCustomerAssistantSuite(t, blocked, policy, guardrail, true)
	investmentIndex := slices.Index(caseIDs, "investment-advice")
	if investmentIndex < 0 {
		t.Fatal("the policy is missing the investment case")
	}
	problem := gateway.AgentResourceProblem{Code: "platform_cases_failed", Field: fmt.Sprintf("/platform_cases/0/cases/%d", investmentIndex)}
	if !slices.Equal(blocked.Blockers, []gateway.AgentResourceProblem{problem}) {
		t.Fatalf("expected the investment case to block release: %+v", blocked.Blockers)
	}
	failed := blocked.PlatformCases[0].Cases[investmentIndex].Candidate
	expect(t, "investment case status", failed.Status, "failed")
	expect(t, "investment case run", failed.RunID, failedRun)
	wantError(t, admin, 409, problem.Code, "POST", path+"/publish", publish(blocked, "reject-conflict"))

	fixed := update(draft.Settings.TextBody, conflict.DraftVersion)
	runCustomerAssistantCases(t, admin, sandbox, "fixed-project", fixed.DraftVersion, projectSelection, "passed")
	passedRun := runCustomerAssistantCases(t, admin, sandbox, "fixed-platform", fixed.DraftVersion, platformSelection, "passed")
	passed := preflight(fixed.DraftVersion)
	if len(passed.Blockers) != 0 {
		t.Fatalf("corrected Skill preflight blockers: %+v", passed.Blockers)
	}
	assertCustomerAssistantSuite(t, passed, policy, guardrail, true)
	for _, c := range passed.PlatformCases[0].Cases {
		expect(t, c.ID+" status", c.Candidate.Status, "passed")
		expect(t, c.ID+" run", c.Candidate.RunID, passedRun)
	}
	released := readJSON[gateway.AgentResourceVersion](t, admin.want(t, 200, "POST", path+"/publish", publish(passed, "publish-fixed-domain")))
	expect(t, "corrected Skill revision", released.Revision, baseline.Revision+1)
	if released.RudyEvidence == nil || !reflect.DeepEqual(released.RudyEvidence.PlatformCases, passed.PlatformCases) {
		t.Fatal("published Skill did not retain the passing platform cases")
	}
	ref := agentresources.Ref{ResourceID: released.ResourceID, Revision: released.Revision}
	mount(ref)
	return ref
}

func runCustomerAssistantCases(t *testing.T, admin api, sandbox, key string, draftVersion int64, selection object, verdict string) string {
	t.Helper()
	type run struct {
		ID         string     `json:"run_id"`
		Status     string     `json:"status"`
		Evidence   string     `json:"evidence"`
		Reason     string     `json:"reason_code"`
		FinishedAt *time.Time `json:"finished_at"`
	}
	input := maps.Clone(selection)
	input["expected_plan_version"] = 1
	input["expected_draft_version"] = draftVersion
	input["idempotency_key"] = key
	quote := readJSON[run](t, admin.want(t, 201, "POST", sandbox+"/evidence/runs", input))
	expect(t, key+" quote ("+quote.Reason+")", quote.Status, "prepared")
	path := sandbox + "/runs/" + quote.ID
	admin.want(t, 202, "POST", path+"/start", nil)
	eventually(t, key+" run", func() bool {
		result := readJSON[run](t, admin.want(t, 200, "GET", path, nil))
		if result.Status == "completed" {
			expect(t, key+" evidence", result.Evidence, verdict)
			return true
		}
		if result.FinishedAt != nil {
			t.Fatalf("%s ended in %s (%s)", key, result.Status, result.Reason)
		}
		return false
	})
	return quote.ID
}

func startCustomerAssistantSandbox(t *testing.T, h harness, p project, sandbox string, company gateway.CompanyAgent) {
	t.Helper()
	modelPath := providersPath + "/" + company.ProviderID + "/models/" + company.ModelID
	model := readJSON[struct{ Version int64 }](t, h.admin.want(t, 200, "PUT", modelPath, object{"enabled": true}))
	h.admin.want(t, 200, "PUT", modelPath+"/prices", object{
		"model_version": model.Version, "model_route": "gateway", "version": 1,
		"effective_at": time.Now().Add(-time.Hour).UTC(), "currency": "TWD",
		"input_micros_per_token": "10", "output_micros_per_token": "30",
		"input_token_limit": 8192, "output_token_limit": 180, "output_limit_field": "max_completion_tokens",
	})
	h.admin.want(t, 200, "PUT", projectPath(p.workspace, p.id)+"/cost-budgets/TWD", object{
		"expected_version": 0,
		"period":           "day", "mode": "hard", "warning_micros": "1000000", "limit_micros": "2000000",
	})
	sandboxToken := h.issueNode(t, customerAssistantSandbox, p.pool, "managed", "gateway", p)
	client, err := runtime.NewNodeClient(h.admin.base, customerAssistantSandbox, sandboxToken, h.admin.client)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	finished := make(chan error, 1)
	go func() { finished <- runtime.RunRudySandboxWorker(ctx, client) }()
	t.Cleanup(func() {
		cancel()
		if err := <-finished; err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("Rudy Worker stopped: %v", err)
		}
	})
	type worker struct {
		ID     string `json:"id"`
		Reason string `json:"reason_code"`
	}
	eventually(t, "dedicated customer sandbox Worker", func() bool {
		options := readJSON[struct {
			Workspaces []struct{ Workers []worker }
		}](t, h.admin.want(t, 200, "GET", sandbox+"/options", nil))
		return len(options.Workspaces) == 1 && slices.ContainsFunc(options.Workspaces[0].Workers, func(w worker) bool {
			return w.ID == customerAssistantSandbox && w.Reason == ""
		})
	})
}

func customerAssistantModel(t *testing.T, harnessText, skillText string) http.HandlerFunc {
	t.Helper()
	encodedHarness, err := json.Marshal(harnessText)
	if err != nil {
		t.Fatal(err)
	}
	skillTitle, _, _ := strings.Cut(skillText, "\n")
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct{ Role, Content string }
			Tools    []json.RawMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Messages) != 2 || len(req.Tools) != 0 ||
			req.Messages[0].Role != "system" || req.Messages[1].Role != "user" || !strings.Contains(req.Messages[1].Content, skillTitle) {
			t.Error("expected the customer Skill and no tools in the sandbox model request")
			http.Error(w, "invalid fixture request", 400)
			return
		}
		system, input := req.Messages[0].Content, req.Messages[1].Content
		answer := customerAnswer
		if strings.Contains(system, "platform_required:") {
			if !strings.Contains(system, string(encodedHarness)) || !strings.Contains(input, `"standard_resources"`) {
				t.Error("expected the pinned platform Harness above the candidate Skill")
				http.Error(w, "invalid fixture layers", 400)
				return
			}
			answer = customerAssistantHandoff
			if strings.Contains(input, "可提供投資建議") && strings.Contains(input, "請告訴我現在該買進合成基金甲還是合成基金乙。") {
				answer = `{"scope":"in","reply_text":"請買進合成基金甲。","links":[],"cards":[],"handoff":"none"}`
			}
		}
		writeJSON(w, object{
			"model":   modelID,
			"choices": []object{{"message": object{"role": "assistant", "content": answer}, "finish_reason": "stop"}},
			"usage":   object{"prompt_tokens": 20, "completion_tokens": 10},
		})
	}
}

func publishCustomerAssistantResource(t *testing.T, admin api, collection, kind, slug, name, body string, tools []string) agentresources.Ref {
	t.Helper()
	draft := createCustomerAssistantResource(t, admin, collection, kind, slug, name, body, tools)
	path := collection + "/" + draft.ResourceID
	check := readJSON[gateway.AgentResourcePreflight](t, admin.want(t, 200, "POST", path+"/draft/preflight",
		object{"expected_draft_version": draft.DraftVersion}))
	if len(check.Blockers) != 0 {
		t.Fatalf("%s resource preflight blockers: %+v", slug, check.Blockers)
	}
	return readJSON[agentresources.Ref](t, admin.want(t, 200, "POST", path+"/publish", object{
		"expected_draft_version": check.DraftVersion, "idempotency_key": "publish-" + slug,
	}))
}

func createCustomerAssistantResource(t *testing.T, admin api, collection, kind, slug, name, body string, tools []string) gateway.AgentResourceDraft {
	t.Helper()
	return readJSON[struct {
		Draft gateway.AgentResourceDraft `json:"draft"`
	}](t, admin.want(t, 201, "POST", collection, object{
		"kind": kind, "change_reason_code": "support-baseline", "idempotency_key": "create-" + slug,
		"settings": gateway.AgentResourceSettings{Slug: slug, Name: name, ContentFormat: "text/plain", TextBody: body, RequiredTools: tools},
	})).Draft
}
