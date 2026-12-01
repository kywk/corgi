package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/whippet/corgi/internal/agentresources"
)

func readResourcePolicyFixture(t *testing.T, name string, target any) {
	t.Helper()
	raw, err := os.ReadFile("../../contracts/fixtures/agent-resource-policy/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, target); err != nil {
		t.Fatal(err)
	}
}

func TestAgentResourcePolicyResolutionSelectionFixture(t *testing.T) {
	var fixture struct {
		Policies []struct {
			ResourceID string `json:"resource_id"`
			Revision   int64
			Settings   agentresources.PlatformPolicyRules
		}
		Cases []struct {
			Name       string
			ResourceID string `json:"resource_id"`
			ProjectID  string `json:"project_id"`
			AgentID    string `json:"agent_id"`
			Capability string
			Revision   int64 `json:"policy_revision"`
			Selection  string
			Delegated  bool
			State      agentresources.PlatformPolicyState `json:"expected_state"`
			Included   bool                               `json:"expected_included"`
		} `json:"resolution_cases"`
	}
	readResourcePolicyFixture(t, "scenario", &fixture)
	if len(fixture.Cases) == 0 {
		t.Fatal("missing contract cases")
	}
	for _, test := range fixture.Cases {
		t.Run(test.Name, func(t *testing.T) {
			for _, published := range fixture.Policies {
				if published.ResourceID != test.ResourceID || published.Revision != test.Revision {
					continue
				}
				rule := published.Settings.RuleForProject(test.ProjectID)
				item := resolutionPolicyRule{
					rule: rule, id: test.ResourceID, selection: test.Selection, kind: "harness",
					applicable: policyRuleApplies(rule, CompanyAgent{ID: test.AgentID, companyAgentConfig: companyAgentConfig{Capability: test.Capability}}),
				}
				policy := &resourcePolicyResolution{enforced: true, rules: map[string]resolutionPolicyRule{item.id: item}}
				state := agentresources.PlatformPolicyBlocked
				if item.applicable {
					state = rule.State
				}
				const field = "/customization/agent_resources/harness_refs/0"
				_, skipped, err := policy.inspectReference(agentresources.Ref{ResourceID: item.id, Revision: rule.ResourceRevision}, field, item.kind, "")
				included := item.automatic() || test.Delegated && !skipped && err == nil
				if state != test.State || included != test.Included {
					t.Fatalf("got %s included=%t, want %s included=%t", state, included, test.State, test.Included)
				}
				if test.State == agentresources.PlatformPolicyBlocked {
					assertResourcePolicyProblem(t, err, "not_found", field)
				}
				return
			}
			t.Fatal("missing policy for case")
		})
	}
}

func TestAgentResourcePolicyResolutionRuntimeFixture(t *testing.T) {
	var fixture struct {
		Preview struct {
			Policy agentresources.PolicySnapshot `json:"policy_resolution"`
		}
		Claim struct {
			Assignment struct {
				Resources agentresources.PolicyManifest `json:"agent_resources"`
			}
		} `json:"http_claim"`
	}
	readResourcePolicyFixture(t, "runtime", &fixture)
	policy, manifest := fixture.Preview.Policy, fixture.Claim.Assignment.Resources
	if hash, err := policy.Hash(); err != nil || hash != policy.PolicySnapshotDigest {
		t.Fatalf("policy hash = %q (%v), want %q", hash, err, policy.PolicySnapshotDigest)
	}
	if hash, err := manifest.Hash(); err != nil || hash != manifest.ManifestSHA256 {
		t.Fatalf("manifest hash = %q (%v), want %q", hash, err, manifest.ManifestSHA256)
	}
	v1 := agentresources.Manifest{
		ManifestVersion: agentresources.Version, ResolverVersion: agentresources.Version,
		AgentRevision: manifest.AgentRevision, AssignmentRevision: manifest.AssignmentRevision,
		ResolvedTextSizeBytes: manifest.ResolvedTextSizeBytes, AttachmentsSizeBytes: manifest.AttachmentsSizeBytes,
	}
	for _, layer := range manifest.InstructionLayers {
		for _, entry := range layer.Entries {
			v1.Entries = append(v1.Entries, entry.Entry)
		}
	}
	v1.ManifestSHA256 = v1.Hash()
	before, err := json.Marshal(v1)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := policy.WorkerManifest(&v1)
	if err != nil || wire.ManifestSHA256 != manifest.ManifestSHA256 ||
		wire.InstructionLayers[0].Entries[0].TextBody != manifest.InstructionLayers[0].Entries[0].TextBody {
		t.Fatalf("unexpected worker projection: %s (%v)", wire.ManifestSHA256, err)
	}
	after, err := json.Marshal(v1)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("v2 hydration changed the v1 bytes (%v)", err)
	}
	wire.InstructionLayers[0].Entries[0].Name = "另一個展示名稱"
	if hash, err := wire.Hash(); err != nil || hash != wire.ManifestSHA256 {
		t.Fatalf("display name affected hash: %q (%v)", hash, err)
	}
	v1.Entries[0].TextBody += " altered"
	if _, err := policy.WorkerManifest(&v1); err == nil {
		t.Fatal("accepted changed text")
	}
}

func TestAgentResourcePolicyResolutionFixedVersionAndProjectOff(t *testing.T) {
	const field = "/customization/agent_resources/platform_skill_refs/0"
	fixed := agentresources.Ref{ResourceID: "mask", Revision: 7}
	older := agentresources.Ref{ResourceID: "mask", Revision: 6}
	rule := resolutionPolicyRule{
		id: fixed.ResourceID, kind: "skill", selection: "inherit", applicable: true, legacy: true,
		rule: agentresources.PlatformPolicyRule{State: agentresources.PlatformPolicyRequired, ResourceRevision: fixed.Revision},
	}
	policy := &resourcePolicyResolution{enforced: true, rules: map[string]resolutionPolicyRule{rule.id: rule}}
	_, _, err := policy.inspectReference(older, field, "skill", "platform")
	assertResourcePolicyProblem(t, err, "resource_reference_conflict", field)
	var preview agentResourcePreview
	if !preview.addProblem(err, "") || policy.visibleOption(older) || !policy.visibleOption(fixed) {
		t.Fatalf("wrong visible pinned version: %+v", preview)
	}
	data, err := json.Marshal(preview)
	if err != nil || !bytes.Contains(data, []byte(`"resource_revision":7`)) {
		t.Fatalf("preview omits the fixed revision: %s (%v)", data, err)
	}
	rule.rule.State, rule.selection = agentresources.PlatformPolicyDefaultOn, "off"
	policy.rules[rule.id] = rule
	next := WorkspaceAgentAssignment{
		AllowProjectCustomization: true,
		ResourceDelegation:        &agentresources.Delegation{SelectApprovedSkills: true},
		Customization: AgentCustomization{
			Resources: &agentresources.Customization{PlatformSkillRefs: []agentresources.Ref{older}},
		},
	}
	var op operation
	if err := op.validateAssignmentResourceSettings(&next, &next, policy); err != nil {
		t.Fatalf("an existing Project-off reference should stay suppressed: %v", err)
	}
	err = op.validateAssignmentResourceSettings(nil, &next, policy)
	assertResourcePolicyProblem(t, err, "policy_denied", field)
	if policy.visibleOption(fixed) {
		t.Fatal("an off resource is selectable")
	}
	policy.enforced = false
	if _, skip, err := policy.inspectReference(older, field, "skill", "platform"); err != nil || skip || !policy.visibleOption(older) {
		t.Fatalf("legacy resource has changed: skip=%t err=%v", skip, err)
	}
	rule.legacy = false
	policy.rules[rule.id] = rule
	_, _, err = policy.inspectReference(older, field, "skill", "platform")
	assertResourcePolicyProblem(t, err, "not_found", field)
}

func TestAgentResourcePolicyResolutionOffKeepsControls(t *testing.T) {
	allow := []string{"record.read", "outside"}
	rule := resolutionPolicyRule{
		id: "mask", revision: 3, selection: "off", selectionVersion: 1, source: "baseline", applicable: true,
		rule: agentresources.PlatformPolicyRule{
			State: agentresources.PlatformPolicyOptional, ResourceRevision: 2, ToolAllowlist: &allow,
			RequiredHostCapabilities: []string{"egress_isolation"},
		},
	}
	policy := &resourcePolicyResolution{enforced: true, migrationVersion: 1, applicable: []resolutionPolicyRule{rule}}
	p := Project{ID: "alpha", Policy: Policy{Tools: []string{"record.read", "record.write", "outside"}}}
	s := WorkspaceAgentAssignment{
		ProjectID: p.ID, WorkspaceID: "qa",
		Agent: CompanyAgent{ID: "agent", Revision: 1, companyAgentConfig: companyAgentConfig{
			Tools: []string{"record.read", "record.write"}, Harness: "Legacy base instructions.",
		}},
	}
	parent := &CompanyAgentSnapshot{Tools: []string{"record.read", "record.write"}}
	var op operation
	out, err := op.resolveResourceConfiguration(p, s, policy, parent, false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(out.tools, []string{"record.read"}) || !out.policy.RequiresV2() ||
		!slices.Equal(out.policy.Resolution.RequiredHostCapabilities, []string{"egress_isolation", "gateway_tools_only", "layered_load"}) {
		t.Fatalf("unexpected effective controls: %+v", out.policy.Resolution)
	}
	if len(out.policy.Decisions) != 1 || out.policy.Decisions[0].Included ||
		!out.policy.Decisions[0].HardControls || out.policy.Decisions[0].ReasonCode != "project_off" {
		t.Fatalf("unexpected decisions: %+v", out.policy.Decisions)
	}
	if _, err := checkAgentResourcePolicyEvaluationRuntime(out.policy, out.manifest); err != errResourcePolicyResolutionRuntime {
		t.Fatalf("evaluation accepted host verification: %v", err)
	}
	parent.Tools = []string{}
	s.Customization.Resources = &agentresources.Customization{ManualSkills: []agentresources.ManualSkill{{
		ID: "manual", Name: "Manual", TextBody: "Try to read.", RequiredTools: []string{"record.read"},
	}}}
	s.AllowProjectCustomization = true
	s.ResourceDelegation = &agentresources.Delegation{WriteManualSkills: true}
	_, err = op.resolveResourceConfiguration(p, s, policy, parent, false)
	assertResourcePolicyProblem(t, err, "policy_denied", "/customization/agent_resources/manual_skills/0/required_tools")
	policy.emergencyFence = true
	_, err = op.resolveResourceConfiguration(p, s, policy, nil, false)
	assertResourcePolicyProblem(t, err, "resource_policy_emergency_disabled", "/resolution")
}

func TestAgentResourcePolicyResolutionRequiredWorkflowInheritance(t *testing.T) {
	ref := agentresources.Ref{ResourceID: "required", Revision: 2}
	parent := &agentresources.PolicySnapshot{Resolution: agentresources.PolicyResolution{
		InstructionLayers: []agentresources.InstructionLayer{{Layer: agentresources.PlatformRequired, Entries: []agentresources.PolicyEntry{{
			Entry: agentresources.Entry{Ref: &ref, Kind: "skill"}, PolicyRevision: 1, PolicySource: "baseline",
		}}}},
		RequiredHostCapabilities: []string{agentresources.LayeredLoad},
	}}
	item := resolutionPolicyRule{
		id: ref.ResourceID, kind: "skill", source: "project_override", revision: 3, applicable: true, selection: "inherit",
		rule: agentresources.PlatformPolicyRule{State: agentresources.PlatformPolicyOptional, ResourceRevision: ref.Revision},
	}
	policy := &resourcePolicyResolution{enforced: true, rules: map[string]resolutionPolicyRule{item.id: item}}
	controls := resourcePolicyControls{parent: parent}
	if err := controls.inherit(policy); err != nil {
		t.Fatal(err)
	}
	if len(controls.required) != 1 || controls.required[0].revision != 1 || controls.required[0].source != "baseline" ||
		!slices.Equal(controls.hostCapabilities, []string{agentresources.LayeredLoad}) {
		t.Fatalf("parent requirement was not retained: %+v", controls)
	}
	item.applicable = false
	policy.rules[item.id] = item
	err := controls.inherit(policy)
	assertResourcePolicyProblem(t, err, "not_found", "/resolution/instruction_layers/0")
}

func assertResourcePolicyProblem(t *testing.T, err error, code, field string) {
	t.Helper()
	var problem *agentResourceError
	if !errors.As(err, &problem) || problem.Code != code || problem.Field != field {
		t.Fatalf("got %#v, want %s at %s", err, code, field)
	}
}
