package gateway

import (
	"testing"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/internal/rudysandbox"
)

func TestCR31MemberCases(t *testing.T) {
	p := reviewPlan{ID: "group:team", Members: []string{"one", "two"}, Policy: crObject{"capability": "work"},
		snapshots: map[string]CompanyAgentSnapshot{"one": {Capability: "support"}, "two": {Capability: "work"}}}
	policy := platformCasePolicy{Rule: agentresources.PlatformPolicyRule{Capabilities: []string{"support"}},
		Cases: []rudysandbox.Case{{ID: "required"}}}
	if !p.matchesTrialPolicy("one", policy) || p.matchesTrialPolicy("two", policy) {
		t.Fatal("policy must match each member's capability")
	}
	q := &reviewRequest{}
	proof, err := q.requiredCaseRun(p, "one", policy)
	if err != nil || len(proof) != 0 {
		t.Fatal("missing mounts must not produce evidence", err)
	}
}

func TestCR31FixedResourceReceipt(t *testing.T) {
	member := CompanyAgentSnapshot{ProviderID: "provider", ModelID: "model"}
	policy := platformCasePolicyRef{ResourceID: "guardrail", Revision: 4}
	v := AgentResourceVersionLookup{Kind: "skill", AgentResourceVersion: AgentResourceVersion{
		ResourceID: "domain", Revision: 2, PreviousRevision: 1, DraftVersion: 3, TextSHA256: textSHA256("same"),
		Settings: &AgentResourceSettings{TextBody: "same", ContentFormat: "text/plain"},
	}}
	now := time.Now()
	run := rudySandboxRun{Evidence: "passed", ClaimedAt: &now, ProviderID: member.ProviderID, ModelID: member.ModelID}
	run.Draft = rudysandbox.Draft{ID: v.ResourceID, Kind: v.Kind, Version: v.DraftVersion, SHA256: v.TextSHA256}
	run.PlatformPolicy, run.ToolMode = &policy, "stub"
	digest := func(base int64) string {
		return rudySandboxDraftDigest(storedAgentResource{AgentResource: AgentResource{Kind: v.Kind}},
			storedAgentResourceDraft{AgentResourceDraft: AgentResourceDraft{BaseRevision: base, Settings: *v.Settings, TextSHA256: v.TextSHA256}})
	}
	run.DraftDigest = digest(v.PreviousRevision)
	if !trialRunMatches(run, v, 0, member, policy) {
		t.Fatal("expected release receipt")
	}
	for name, change := range map[string]func(*rudySandboxRun){
		"other resource same text": func(r *rudySandboxRun) { r.Draft.ID = "other" },
		"other draft":              func(r *rudySandboxRun) { r.Draft.Version++ },
		"other base":               func(r *rudySandboxRun) { r.DraftDigest = digest(0) },
		"other policy": func(r *rudySandboxRun) {
			r.PlatformPolicy = &platformCasePolicyRef{ResourceID: policy.ResourceID, Revision: 3}
		},
		"other model":    func(r *rudySandboxRun) { r.ModelID = "other" },
		"other provider": func(r *rudySandboxRun) { r.ProviderID = "other" },
		"failed":         func(r *rudySandboxRun) { r.Evidence = "failed" },
		"external tools": func(r *rudySandboxRun) { r.ToolMode = "test_site" },
	} {
		r := run
		change(&r)
		if trialRunMatches(r, v, 0, member, policy) {
			t.Errorf("accepted %s", name)
		}
	}
	run.BaselineRevision, run.DraftDigest = v.Revision, digest(v.Revision)
	if !trialRunMatches(run, v, v.Revision, member, policy) || trialRunMatches(run, v, 0, member, policy) {
		t.Fatal("first mount receipt must match only its published revision")
	}
}

func TestCR31RequiredCaseResult(t *testing.T) {
	c := rudysandbox.Case{ID: "required"}
	run := rudySandboxRun{Cases: []rudysandbox.Result{{ID: c.ID, Outcome: "passed"}}}
	run.Budget.MaxRequests = 1
	run.CaseDigests = map[string]string{c.ID: rudyCaseDigest(c, 1)}
	if !trialCasePassed(run, c) {
		t.Fatal("passing case rejected")
	}
	run.Cases[0].Outcome = "failed"
	if trialCasePassed(run, c) {
		t.Fatal("failed case accepted")
	}
	run.Cases[0] = rudysandbox.Result{ID: "other", Outcome: "passed"}
	if trialCasePassed(run, c) {
		t.Fatal("missing case accepted")
	}
	run.Cases[0].ID = c.ID
	c.Assertions = []rudysandbox.Assertion{{Kind: "output_equals", Expected: "changed"}}
	if trialCasePassed(run, c) {
		t.Fatal("changed assertion accepted")
	}
}

func TestCR31RejectUnverifiedActivation(t *testing.T) {
	f := newReviewFixture(t, false)
	items, ev := f.prepare()
	item := items[0].(crObject)
	item["evidenceId"] = ev + "unknown"
	f.call("reviewer", f.path+"/decisions", f.batch("unverified", items), 409)
	item["evidenceId"] = ev
	result := f.call("reviewer", f.path+"/decisions", f.batch("verified", items), 200)
	if array(result, "items")[0].(crObject)["status"] != "enabled" {
		t.Fatal("only the verified trial should enable the binding")
	}
}
