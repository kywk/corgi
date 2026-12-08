package gateway

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/rudysandbox"
)

const rudyWorkspacePath = "/admin/workbench/rudy/workspaces/preflights"

func TestPostgresRudyApplyWorkspace(t *testing.T) {
	f, _, upstream, endpoint := rudyFixture(t)
	create := func(id string, ceiling int64) map[string]any {
		return map[string]any{"workspace_id": id, "validation_limit_tokens": ceiling}
	}
	confirmed := map[string]bool{"confirmed": true}
	rudyWant(f, 403, "POST", rudyWorkspacePath, "rudy-reader", "", create("qa", 0))
	rudyWant(f, 403, "POST", rudyWorkspacePath, "bootstrap", "", create("qa", 0))
	p := unpack[rudyWorkspacePreflight](t, rudyWant(f, 201, "POST", rudyWorkspacePath, "rudy-owner", "", create("qa", 128)))
	if p.AppliedAt != nil || !p.Checks.ScopeAvailable || !p.Checks.BudgetReady || p.Checks.Quota.RemainingTokens != 1024 {
		t.Fatalf("unexpected preflight: %+v", p)
	}
	path := rudyWorkspacePath + "/" + p.ID
	rudyWant(f, 404, "GET", path, "rudy-peer", "", nil)
	rudyWant(f, 404, "POST", path+"/apply", "rudy-peer", "", confirmed)
	rudyWant(f, 400, "POST", path+"/apply", "rudy-owner", "", map[string]bool{"confirmed": false})
	duplicate := unpack[rudyWorkspacePreflight](t, rudyWant(f, 201, "POST", rudyWorkspacePath, "rudy-peer", "", create("qa", 0)))
	applied := unpack[rudyWorkspacePreflight](t, rudyWant(f, 201, "POST", path+"/apply", "rudy-owner", "", confirmed))
	replayed := unpack[rudyWorkspacePreflight](t, rudyWant(f, 200, "POST", path+"/apply", "rudy-owner", "", confirmed))
	if applied.AppliedAt == nil || !applied.AppliedAt.Equal(*replayed.AppliedAt) || upstream.calls.Load() != 0 {
		t.Fatalf("unexpected workspace receipt: %+v, %+v", applied, replayed)
	}
	rudyWant(f, 409, "POST", rudyWorkspacePath+"/"+duplicate.ID+"/apply", "rudy-peer", "", confirmed)
	session := rudyWant(f, 200, "GET", "/admin/session", "rudy-owner", "", nil)
	if !strings.Contains(string(session.body), `"id":"qa","project_ids":[],"legacy_scopes":[]`) {
		t.Fatalf("created workspace must appear without projects: %s", session.body)
	}
	db := f.releaseDB()
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM gateway_audit WHERE action='rudy.workspace.apply' AND outcome='ok'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("successful workspace changes should be audited once: %d, %v", count, err)
	}
	budget := unpack[rudyWorkspacePreflight](t, rudyWant(f, 201, "POST", rudyWorkspacePath, "rudy-owner", "", create("budget-check", 1024)))
	secret := rudyTestKey
	saved := rudySave(f, 0, "Fixture", endpoint, &secret)
	rudyDiscover(f, saved.Draft.Version)
	rudyWant(f, 201, "POST", rudyAdminPath+"/verifications", "rudy-owner", "spend-quota", rudyVerificationRequest{
		ModelID: rudyModelA, ConnectionVersion: saved.Draft.ConnectionVersion, HardLimitTokens: rudyVerificationLimit,
	})
	checkFault(t, rudyWant(f, 409, "POST", rudyWorkspacePath+"/"+budget.ID+"/apply", "rudy-owner", "", confirmed), errRudyQuota.Code)
	blocked := unpack[rudyWorkspacePreflight](t, rudyWant(f, 201, "POST", rudyWorkspacePath, "rudy-owner", "", create("budget-check", 1024)))
	if blocked.Checks.BudgetReady || !blocked.Checks.ScopeAvailable {
		t.Fatalf("fresh preview did not reflect remaining quota: %+v", blocked)
	}
}

func TestPostgresRudyApplyModelVersions(t *testing.T) {
	f, _, upstream, endpoint := rudyFixture(t)
	verify := func(draft *rudyGatewayDraft, model, key string) rudyVerification {
		return unpack[rudyVerification](t, rudyWant(f, 201, "POST", rudyAdminPath+"/verifications", "rudy-owner", key,
			rudyVerificationRequest{ModelID: model, ConnectionVersion: draft.ConnectionVersion, HardLimitTokens: rudyVerificationLimit}))
	}
	secret := rudyTestKey
	current := rudySave(f, 0, "Original name", endpoint, &secret)
	rudyDiscover(f, current.Draft.Version)
	a := verify(current.Draft, rudyModelA, "baseline-a")
	b := verify(current.Draft, rudyModelB, "baseline-b")
	renamed := rudySave(f, current.Draft.Version, "Updated name", endpoint, nil)
	if renamed.Draft.ConnectionVersion != a.ConnectionVersion || renamed.Verifications[0].ID != b.ID || upstream.calls.Load() != 2 {
		t.Fatalf("label-only edit discarded evidence: %+v", renamed)
	}
	rotated := rudyRotated
	candidate := rudySave(f, renamed.Draft.Version, "Updated name", endpoint+"/candidate", &rotated)
	activate := func(id string, status int) wireResponse {
		return rudyWant(f, status, "POST", rudyAdminPath+"/activate", "rudy-owner", "",
			map[string]any{"expected_version": candidate.Draft.Version, "work_id": id, "confirmed": true})
	}
	rudyDiscover(f, candidate.Draft.Version)
	checkFault(t, activate(a.ID, 409), errRudyEvidence.Code)
	first := verify(candidate.Draft, rudyModelA, "candidate-a")
	comparison := unpack[rudyGatewayState](t, rudyWant(f, 200, "GET", rudyAdminPath, "rudy-owner", "", nil))
	if len(comparison.Verifications) != 3 || comparison.Verifications[0].ID != first.ID || comparison.Verifications[1].ID != b.ID ||
		comparison.Verifications[2].ID != a.ID || upstream.calls.Load() != 3 {
		t.Fatalf("expected both generations and only one candidate invocation: %+v", comparison.Verifications)
	}
	checkFault(t, activate(b.ID, 409), errRudyEvidence.Code)
	if result := unpack[rudyGatewayState](t, activate(first.ID, 200)); result.Activation.WorkID != first.ID {
		t.Fatalf("activation did not use current selected evidence: %+v", result.Activation)
	}
}

func (s *sandboxFixture) baseAndCandidate() (string, AgentResourceDraft) {
	s.t.Helper()
	path := strings.TrimSuffix(s.path, "/sandbox")
	baseline := s.settings
	baseline.RequiredTools = []string{}
	saved := unpack[AgentResourceDraft](s.t, s.releaseWant(200, "PUT", path+"/draft", sandboxWriter, map[string]any{
		"base_revision": 0, "expected_draft_version": 1, "settings": baseline, "change_reason_code": "baseline",
	}))
	s.releaseWant(200, "POST", path+"/publish", sandboxWriter, map[string]any{
		"expected_draft_version": saved.DraftVersion, "idempotency_key": "initial-release",
	})
	candidate := s.settings
	candidate.TextBody += "\nCandidate instructions."
	draft := unpack[AgentResourceDraft](s.t, s.releaseWant(200, "PUT", path+"/draft", sandboxWriter, map[string]any{
		"base_revision": 1, "expected_draft_version": 0, "settings": candidate, "change_reason_code": "candidate",
	}))
	return path, draft
}

func TestPostgresRudyApplyResourceEvidence(t *testing.T) {
	s := newSandboxFixture(t, "skill")
	s.register(sandboxA, s.a)
	s.runner(sandboxA, s.a, nil)
	required := unpack[createdAgentResource](t, s.releaseWant(201, "POST", "/admin/projects/alpha/agent-resources", sandboxWriter,
		map[string]any{"kind": "harness", "settings": s.settings, "change_reason_code": "evidence_required",
			"idempotency_key": "new-gated-resource", "rudy_evidence_required": true}))
	if !required.Draft.RudyEvidenceRequired || !required.Draft.ReviewRequired {
		t.Fatalf("new resource must publish with evidence and review: %+v", required.Draft)
	}
	newPath := "/admin/projects/alpha/agent-resources/" + required.Resource.ResourceID
	missingPlan := unpack[AgentResourcePreflight](t, s.releaseWant(200, "POST", newPath+"/draft/preflight", sandboxWriter,
		map[string]int64{"expected_draft_version": 1}))
	if len(missingPlan.Blockers) != 1 || missingPlan.Blockers[0].Code != "rudy_plan_required" {
		t.Fatalf("preflight without a required plan must block: %+v", missingPlan)
	}
	checkFault(t, s.releaseWant(409, "POST", newPath+"/publish", sandboxWriter, map[string]any{
		"expected_draft_version": 1, "preflight_id": missingPlan.PreflightID, "idempotency_key": "new-gated-publish",
	}), errReleaseBlocked.Code)
	path, draft := s.baseAndCandidate()
	evidencePath := s.path + "/evidence"
	get := func() rudyResourceComparison {
		return unpack[rudyResourceComparison](t, s.releaseWant(200, "GET", evidencePath, sandboxWriter, nil))
	}
	raw, err := os.ReadFile("../../examples/rudy-apply/required-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var example struct {
		Expected int                `json:"expected_plan_version"`
		Settings rudySandboxRequest `json:"settings"`
	}
	if err := json.Unmarshal(raw, &example); err != nil || example.Settings.Version != draft.DraftVersion || len(example.Settings.Cases) != 2 {
		t.Fatalf("invalid sample plan: %v", err)
	}
	req := example.Settings
	req.Version = draft.DraftVersion
	second := req.Cases[1]
	req.Cases[1].Assertions = []rudysandbox.Assertion{{Kind: "external_result", Expected: "fixture-work-id"}}
	save := func(version int64) rudyResourceComparison {
		return unpack[rudyResourceComparison](t, s.releaseWant(200, "PUT", evidencePath, sandboxWriter,
			map[string]any{"expected_plan_version": version, "settings": req}))
	}
	plan := save(0)
	if plan.Plan.Version != 1 || plan.BaselineRevision != 1 || plan.BaselineSHA256 == plan.DraftSHA256 {
		t.Fatalf("expected distinct, pinned versions: %+v", plan)
	}
	s.releaseWant(404, "GET", evidencePath, "sandbox-other", nil)
	s.releaseWant(403, "GET", evidencePath, "sandbox-view", nil)
	publish := func(code int, key string, p AgentResourcePreflight) wireResponse {
		return s.releaseWant(code, "POST", path+"/publish", sandboxWriter, map[string]any{
			"expected_draft_version": p.DraftVersion, "preflight_id": p.PreflightID, "idempotency_key": key,
		})
	}
	publish(409, "no-preflight", AgentResourcePreflight{DraftVersion: draft.DraftVersion})
	check := func(version int64) AgentResourcePreflight {
		return unpack[AgentResourcePreflight](t, s.releaseWant(200, "POST", path+"/draft/preflight", sandboxWriter,
			map[string]int64{"expected_draft_version": version}))
	}
	firstCheck := check(draft.DraftVersion)
	if len(firstCheck.Blockers) != 2 || !firstCheck.ReviewRequired || firstCheck.RudyEvidence == nil {
		t.Fatalf("preflight without evidence must block twice and require a peer: %+v", firstCheck)
	}
	run := func(planVersion, version, baseline int64, id, key string) rudySandboxRun {
		body := map[string]any{"expected_plan_version": planVersion, "expected_draft_version": version, "baseline_revision": baseline,
			"case_ids": []string{id}, "idempotency_key": key}
		quote := unpack[rudySandboxRun](t, s.releaseWant(201, "POST", evidencePath+"/runs", sandboxWriter, body))
		replayed := unpack[rudySandboxRun](t, s.releaseWant(201, "POST", evidencePath+"/runs", sandboxWriter, body))
		if quote.ID != replayed.ID || quote.Status != "prepared" || quote.BaselineRevision != baseline ||
			len(quote.Cases) != 1 || quote.Cases[0].ID != id {
			t.Fatalf("case selection, quote replay or version was lost: %+v", quote)
		}
		s.releaseWant(202, "POST", s.path+"/runs/"+quote.ID+"/start", sandboxWriter, nil)
		return s.complete(quote.ID)
	}
	firstID := req.Cases[0].ID
	baseline := run(1, draft.DraftVersion, 1, firstID, "run-baseline")
	first := run(1, draft.DraftVersion, 0, firstID, "run-candidate-first")
	external := run(1, draft.DraftVersion, 0, second.ID, "run-external-result")
	if baseline.Evidence != "passed" || first.Evidence != "passed" || external.Evidence != "not_verified" {
		t.Fatalf("unexpected trial outcomes: %s, %s, %s", baseline.Evidence, first.Evidence, external.Evidence)
	}
	publish(409, "external-blocks", check(draft.DraftVersion))

	updated := draft.Settings
	updated.Name = "Renamed candidate"
	draft = unpack[AgentResourceDraft](t, s.releaseWant(200, "PUT", path+"/draft", sandboxWriter, map[string]any{
		"base_revision": 1, "expected_draft_version": get().DraftVersion, "settings": updated, "change_reason_code": "rename",
	}))
	req.Version = draft.DraftVersion
	req.Cases[1].Assertions = []rudysandbox.Assertion{{Kind: "output_equals", Expected: "verified synthetic result"}}
	comparison := save(1)
	if comparison.Cases[0].Candidate.RunID != first.ID || comparison.Cases[0].Candidate.Status != "passed" ||
		comparison.Cases[0].Baseline.RunID != baseline.ID || comparison.Cases[1].Candidate.Reason != "case_changed" {
		t.Fatalf("the unaffected case should retain both receipts: %+v", comparison.Cases)
	}
	next := run(2, draft.DraftVersion, 0, second.ID, "retest-second-only")
	p := check(draft.DraftVersion)
	if len(p.Blockers) != 0 || next.Evidence != "passed" || s.providerCalls.Load() != 8 {
		t.Fatalf("selective trial did not satisfy preflight: %+v; %s", p, next.Evidence)
	}
	checkFault(t, publish(409, "await-review", p), errReleaseApproval.Code)
	review := map[string]any{"expected_draft_version": p.DraftVersion, "preflight_id": p.PreflightID}
	s.releaseWant(403, "POST", path+"/draft/approve", sandboxWriter, review)
	approved := unpack[AgentResourceReview](t, s.releaseWant(200, "POST", path+"/draft/approve", "sandbox-peer", review))

	var endpoint string
	db := s.releaseDB()
	if err := db.QueryRow(`SELECT endpoint FROM gateway_models WHERE project_id='alpha' AND id='assist'`).Scan(&endpoint); err != nil {
		t.Fatal(err)
	}
	s.want(200, "PUT", sandboxModel, testAdmin, "", map[string]any{
		"name": "Sandbox Model", "endpoint": endpoint, "model": "fixture-model", "enabled": true, "credential": "rotated-fixture",
	})
	checkFault(t, publish(409, "stale-binding", p), errReleaseDependencies.Code)
	if after := get(); slices.ContainsFunc(after.Cases, func(c rudyRequiredCase) bool { return c.Candidate.Status == "passed" }) {
		t.Fatalf("old model receipts remained eligible after rotation: %+v", after)
	}

	s.want(200, "POST", sandboxModel+"/prices", testAdmin, "", map[string]any{
		"model_version": 2, "model_route": routeGateway, "version": 2, "effective_at": time.Now().Add(-time.Hour).UTC(),
		"currency": "TWD", "input_micros_per_token": "20", "output_micros_per_token": "30",
		"input_token_limit": 4096, "output_token_limit": 80, "output_limit_field": "max_completion_tokens",
	})
	newFirst := run(2, p.DraftVersion, 0, firstID, "rotated-first")
	newSecond := run(2, p.DraftVersion, 0, second.ID, "rotated-second")
	p = check(p.DraftVersion)
	if p.PreflightID == approved.PreflightID || p.DraftVersion == approved.DraftVersion {
		t.Fatalf("a new evidence set must invalidate approval: %+v", p)
	}
	s.releaseWant(409, "POST", path+"/draft/approve", "sandbox-peer", review)
	review = map[string]any{"expected_draft_version": p.DraftVersion, "preflight_id": p.PreflightID}
	s.releaseWant(200, "POST", path+"/draft/approve", "sandbox-peer", review)
	v := unpack[AgentResourceVersion](t, publish(200, "published", p))
	if v.Revision != 2 || v.Review.Actor.ID != "sandbox-peer" || v.PublishedBy.ID != sandboxWriter ||
		v.RudyEvidence.PreflightID != p.PreflightID || v.RudyEvidence.Cases[0].Candidate.RunID != newFirst.ID ||
		v.RudyEvidence.Cases[1].Candidate.RunID != newSecond.ID {
		t.Fatalf("published result did not retain the named actors and receipts: %+v", v)
	}
	stored := unpack[AgentResourceVersion](t, s.releaseWant(200, "GET", path+"/versions/2", sandboxWriter, nil))
	if stored.RudyEvidence.PreflightID != p.PreflightID {
		t.Fatal("publication receipt was lost on re-read")
	}
}

func TestPostgresRudyApplyBrowser(t *testing.T) {
	python := os.Getenv("GATEWAY_RUDY_SANDBOX_PLAYWRIGHT")
	if python == "" {
		t.Skip("set GATEWAY_RUDY_SANDBOX_PLAYWRIGHT to a Python executable with Playwright")
	}
	if _, err := os.Stat("../../ui/admin/dist/index.html"); err != nil {
		t.Fatal("build the Admin UI before running the browser acceptance")
	}
	s := newSandboxFixture(t, "harness")
	s.register(sandboxA, s.a)
	s.runner(sandboxA, s.a, nil)
	_, d := s.baseAndCandidate()
	upstream := httptest.NewServer(&rudyTestUpstream{})
	t.Cleanup(upstream.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, python, "-I", filepath.Join("testdata", "rudy_apply_browser.py"), s.base,
		s.resource, strconv.FormatInt(d.DraftVersion, 10), upstream.URL, rudyTestKey, rudyRotated)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("Playwright failed (%v):\n%s", err, output)
	} else {
		t.Log(string(output))
	}
}
