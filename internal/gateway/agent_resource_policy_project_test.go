package gateway

import (
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/whippet/corgi/internal/agentresources"
)

func TestProjectAgentResourcePolicyScopeAndState(t *testing.T) {
	rule := projectResourcePolicyRule{Rule: agentresources.PlatformPolicyRule{
		AgentIDs: []string{"reader", "other-project-agent", "wrong-capability"}, Capabilities: []string{"work", "other-capability"},
	}}
	assignment := func(id, capability string) WorkspaceAgentAssignment {
		return WorkspaceAgentAssignment{AgentID: id, Agent: CompanyAgent{companyAgentConfig: companyAgentConfig{Capability: capability}}}
	}
	ids, caps, visible := rule.projectSelectors([]WorkspaceAgentAssignment{
		assignment("reader", "work"), assignment("wrong-capability", "review"), assignment("wrong-agent", "other-capability"),
	})
	if !visible || !slices.Equal(ids, []string{"reader"}) || !slices.Equal(caps, []string{"work"}) {
		t.Fatalf("unexpected selectors %v %v %t", ids, caps, visible)
	}
	_, _, visible = rule.projectSelectors([]WorkspaceAgentAssignment{assignment("reader", "review")})
	if visible {
		t.Fatal("only one matching selector made the rule visible")
	}

	row := effectiveProjectResource{State: agentresources.PlatformPolicyOptional, Selection: "inherit"}
	if state, reason := projectResourceEffectiveState(row, false); state != "conditional" || reason != "delegated_optional" {
		t.Fatalf("unexpected state %s %s", state, reason)
	}
	row.Selection, row.Conditional = "on", true
	if state, reason := projectResourceEffectiveState(row, false); state != "conditional" || reason != "project_on" {
		t.Fatalf("unexpected state %s %s", state, reason)
	}
	row.Selection = "off"
	if state, reason := projectResourceEffectiveState(row, true); state != "blocked" || reason != "resource_policy_emergency_disabled" {
		t.Fatalf("unexpected state %s %s", state, reason)
	}
}

func TestProjectAgentResourcePolicyMutationJSON(t *testing.T) {
	for _, body := range []string{
		`{"expected_migration_version":null}`,
		`{"expected_migration_version":0,"expected_migration_version":1}`,
		`{"EXPECTED_MIGRATION_VERSION":0}`,
		`{}`,
	} {
		req := httptest.NewRequest("POST", "/", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if _, err := decodeProjectResourcePolicyInput[map[string]int](req, "expected_migration_version"); err == nil {
			t.Fatalf("accepted %s", body)
		}
	}
}

func TestProjectAgentResourcePolicyNodeApproval(t *testing.T) {
	n := Node{Agent: Agent{ID: "worker", ModelRoute: "none"}}
	reported := map[string][]string{"worker": {"layered_load", "gateway_tools_only"}}
	needs := []string{"layered_load", "gateway_tools_only"}
	approvals := []projectResourceNodeApproval{
		{NodeID: "worker", ModelRoute: "none", Capabilities: []string{"layered_load"}},
		{NodeID: "worker", ModelRoute: "none", WorkspaceID: "other-workspace", Capabilities: needs},
	}
	if projectResourceNodeApproved(n, "qa", needs, reported, approvals) {
		t.Fatal("accepted an unapproved capability")
	}
	approvals[1].WorkspaceID = "qa"
	if !projectResourceNodeApproved(n, "qa", needs, reported, approvals) {
		t.Fatal("a fully approved and declared node was rejected")
	}
}
