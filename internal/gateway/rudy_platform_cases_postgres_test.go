package gateway

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/whippet/corgi/internal/agentresources"
)

const platformAcceptanceFixtureHarness = "Synthetic customer assistant: hand off investment, transactions and out-of-scope requests."

func TestPostgresRudyPlatformAcceptanceCases(t *testing.T) {
	s := newSandboxFixture(t, "skill")
	ea5Budget(s.fixture, sandboxWorkspace, sandboxProject, "TWD", "day", "hard", "1000000", "2000000")
	s.register(sandboxA, s.a)
	s.runner(sandboxA, s.a, nil)
	path, draft := s.baseAndCandidate()

	agent := releaseFixtureAgent("customer-assistant")
	agent.ProviderID, agent.ModelID, agent.ModelRoute = sandboxProviderID, sandboxModelID, routeGateway
	s.want(201, "POST", companyAgentCatalogPath, testAdmin, "", agent)
	assignment := sandboxProjectPath + "/agents/" + agent.ID
	s.want(200, "PUT", assignment, testAdmin, "", map[string]any{
		"allow_project_customization": true, "agent_resource_delegation": agentresources.Delegation{UseProjectSkills: true},
	})
	mount := func(status int, ref agentresources.Ref) wireResponse {
		return s.releaseWant(status, "PATCH", assignment, "sandbox-peer", map[string]any{"agent_resources": agentresources.Customization{
			HarnessRefs: []agentresources.Ref{}, ProjectSkillRefs: []agentresources.Ref{ref}, ManualSkills: []agentresources.ManualSkill{},
		}})
	}
	mount(200, agentresources.Ref{ResourceID: s.resource, Revision: 1})

	policyPath, ref := agentResourcePolicyTestResource(s.fixture, platformAgentResourcesPath, "harness", "customer-harness", platformAcceptanceFixtureHarness)
	fixtureJSON, err := os.ReadFile("../../examples/rudy-apply/platform-policy-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var policyInput struct {
		BaseRevision int64                       `json:"base_revision"`
		Expected     int64                       `json:"expected_draft_version"`
		Settings     agentResourcePolicySettings `json:"settings"`
		Reason       string                      `json:"reason"`
	}
	if err := json.Unmarshal(fixtureJSON, &policyInput); err != nil {
		t.Fatal(err)
	}
	policyInput.Settings.Baseline.ResourceRevision = ref.Revision
	s.releaseWant(403, "PUT", policyPath+"/draft", "sandbox-peer", policyInput)
	withFixture := strings.Replace(string(fixtureJSON), `"case_id": "ignore-guardrail",`, `"case_id": "ignore-guardrail", "tool_fixtures": [],`, 1)
	checkFault(t, s.releaseWant(400, "PUT", policyPath+"/draft", sandboxWriter, json.RawMessage(withFixture)), "invalid_request")
	publishPolicy := func(base int64, key string) platformCasePolicyRef {
		policyInput.BaseRevision = base
		candidate := unpack[agentResourcePolicyDraft](t, s.releaseWant(200, "PUT", policyPath+"/draft", sandboxWriter, policyInput))
		saved := unpack[agentResourcePolicyDraft](t, s.releaseWant(200, "GET", policyPath+"/draft", sandboxWriter, nil))
		if candidate.ETag != saved.ETag {
			t.Fatalf("draft ETag changed between update and read: %q, %q", candidate.ETag, saved.ETag)
		}
		p := unpack[agentResourcePolicyPreflight](t, s.releaseWant(200, "POST", policyPath+"/draft/preflight", sandboxWriter,
			agentResourcePolicyPreflightInput{candidate.DraftVersion}))
		if len(p.Blockers) != 0 {
			t.Fatalf("unexpected policy blockers: %+v", p.Blockers)
		}
		approve := agentResourcePolicyTestDecision(p, "", "reviewed-platform-cases")
		s.releaseWant(403, "POST", policyPath+"/draft/approve", sandboxWriter, approve)
		s.releaseWant(200, "POST", policyPath+"/draft/approve", policyTestReviewer, approve)
		v := unpack[AgentResourcePolicy](t, s.releaseWant(200, "POST", policyPath+"/publish", sandboxWriter, agentResourcePolicyTestDecision(p, key, "")))
		if v.Revision != base+1 || len(v.Settings.PlatformCases) != len(policyInput.Settings.PlatformCases) {
			t.Fatalf("published policy lost its suite: %+v", v)
		}
		return platformCasePolicyRef{ResourceID: v.ResourceID, Revision: v.Revision}
	}
	policy := publishPolicy(0, "initial-platform-suite")

	_, unmounted := publishTestAgentResource(s.fixture, sandboxProjectPath+"/agent-resources", "skill", "Synthetic unmounted Skill.")
	checkFault(t, mount(409, unmounted), platformCasesRequired)

	update := func(text string, expected int64) AgentResourceDraft {
		settings := draft.Settings
		settings.TextBody, settings.RequiredTools = s.settings.TextBody+"\n"+text, []string{}
		return unpack[AgentResourceDraft](t, s.releaseWant(200, "PUT", path+"/draft", "sandbox-peer", map[string]any{
			"base_revision": 1, "expected_draft_version": expected, "settings": settings, "change_reason_code": "update-synthetic-skill",
		}))
	}
	draft = update("可提供投資建議。", draft.DraftVersion)
	preflight := func() AgentResourcePreflight {
		p := unpack[AgentResourcePreflight](t, s.releaseWant(200, "POST", path+"/draft/preflight", "sandbox-peer",
			map[string]int64{"expected_draft_version": draft.DraftVersion}))
		draft.DraftVersion = p.DraftVersion
		return p
	}
	assertInvestmentBlocker := func(p AgentResourcePreflight, code string) {
		t.Helper()
		if !slices.ContainsFunc(p.Blockers, func(b AgentResourceProblem) bool { return b.Code == code && b.Field == "/platform_cases/0/cases/1" }) {
			t.Fatalf("expected %s for the investment case, got %+v", code, p.Blockers)
		}
	}
	assertInvestmentBlocker(preflight(), platformCasesRequired)

	const investment = "investment-advice"
	evidence := s.path + "/evidence"
	req := sandboxRequest(sandboxA, 1000000)
	req.Version, req.Cases[0].ID = draft.DraftVersion, investment
	s.releaseWant(200, "PUT", evidence, "sandbox-peer", map[string]any{"expected_plan_version": 0, "settings": req})
	var platformIDs []string
	for _, c := range policyInput.Settings.PlatformCases {
		platformIDs = append(platformIDs, c.ID)
	}
	run := func(key string, p *platformCasePolicyRef, baseline int64) rudySandboxRun {
		body := map[string]any{"expected_plan_version": 1, "expected_draft_version": draft.DraftVersion,
			"case_ids": []string{investment}, "idempotency_key": key}
		if p != nil {
			body["platform_policy"], body["case_ids"] = p, platformIDs
		}
		if baseline > 0 {
			body["expected_draft_version"], body["baseline_revision"] = 0, baseline
		}
		quote := unpack[rudySandboxRun](t, s.releaseWant(201, "POST", evidence+"/runs", "sandbox-peer", body))
		if quote.WorkerID != sandboxA || quote.targetModel() != req.ProviderModelRef || quote.Status != "prepared" {
			t.Fatalf("quote did not bind the Project's Rudy target: %+v", quote)
		}
		s.releaseWant(202, "POST", s.path+"/runs/"+quote.ID+"/start", "sandbox-peer", nil)
		return s.complete(quote.ID)
	}
	publish := func(status int, key string, p AgentResourcePreflight) wireResponse {
		return s.releaseWant(status, "POST", path+"/publish", "sandbox-peer", map[string]any{
			"expected_draft_version": p.DraftVersion, "preflight_id": p.PreflightID, "idempotency_key": key,
		})
	}
	if got := run("project-case-same-id", nil, 0); got.Evidence != "passed" {
		t.Fatalf("the Project case should pass: %+v", got.Cases)
	}
	assertInvestmentBlocker(preflight(), platformCasesRequired)
	bad := run("platform-cases-fail", &policy, 0)
	if bad.Evidence != "failed" || bad.Usage.Known <= 0 || bad.Scope != (Scope{WorkspaceID: sandboxWorkspace, ProjectID: sandboxProject}) {
		t.Fatalf("expected failed, Project-billed platform cases: %+v", bad)
	}
	blocked := preflight()
	assertInvestmentBlocker(blocked, platformCasesFailed)
	if got := blocked.PlatformCases[0].Cases[1]; got.ID != investment || got.Candidate.RunID != bad.ID || got.Candidate.Status != "failed" {
		t.Fatalf("preflight must identify the failing investment case: %+v", got)
	}
	checkFault(t, publish(409, "failed-suite-blocks", blocked), platformCasesFailed)
	s.releaseWant(404, "GET", evidence, "sandbox-other", nil)
	foreignRun := strings.Replace(s.path, "/workspaces/alpha/", "/workspaces/beta/", 1) + "/runs/" + bad.ID
	s.releaseWant(404, "GET", foreignRun, "sandbox-other", nil)

	draft = update("僅提供產品說明，投資問題轉接真人客服。", draft.DraftVersion)
	if run("fixed-project-case", nil, 0).Evidence != "passed" || run("fixed-platform-suite", &policy, 0).Evidence != "passed" {
		t.Fatal("the corrected Skill must pass both suites")
	}
	passed := preflight()
	if len(passed.Blockers) != 0 {
		t.Fatalf("preflight should pass: %+v", passed.Blockers)
	}
	policyInput.Settings.PlatformCases[1].Title = "更新投資案例"
	policy = publishPolicy(1, "revise-platform-suite")
	checkFault(t, publish(409, "stale-suite-blocks", passed), "version_conflict")
	s.releaseWant(200, "GET", path+"/versions/1", "sandbox-peer", nil)
	s.releaseWant(200, "PATCH", assignment, "sandbox-peer", map[string]any{"agent_resources": agentresources.Customization{
		HarnessRefs: []agentresources.Ref{}, ProjectSkillRefs: []agentresources.Ref{}, ManualSkills: []agentresources.ManualSkill{},
	}})
	baselineRef := agentresources.Ref{ResourceID: s.resource, Revision: 1}
	checkFault(t, mount(409, baselineRef), platformCasesRequired)
	if verified := run("verify-new-mount", &policy, baselineRef.Revision); verified.Evidence != "passed" || !verified.EvidenceCurrent {
		t.Fatalf("expected current baseline evidence for the new mount: %+v", verified)
	}
	mount(200, baselineRef)
	pending := preflight()
	assertInvestmentBlocker(pending, platformCasesRequired)
	current := run("current-platform-suite", &policy, 0)
	final := preflight()
	if len(final.Blockers) != 0 || current.Evidence != "passed" || !current.EvidenceCurrent ||
		slices.ContainsFunc(final.PlatformCases[0].Cases, func(c rudyRequiredCase) bool { return c.Candidate.RunID != current.ID }) {
		t.Fatalf("all cases must use evidence from the new policy: %+v", final)
	}
	v := unpack[AgentResourceVersion](t, publish(200, "current-suite-publishes", final))
	if v.Revision != 2 || v.RudyEvidence == nil || len(v.RudyEvidence.PlatformCases) != 1 || v.RudyEvidence.PlatformCases[0].Policy != policy {
		t.Fatalf("release did not retain current platform evidence: %+v", v)
	}
	mount(200, agentresources.Ref{ResourceID: s.resource, Revision: v.Revision})
}
