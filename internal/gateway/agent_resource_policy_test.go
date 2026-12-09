package gateway

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/whippet/corgi/internal/agentresources"
)

func TestAgentResourcePolicyDraftWire(t *testing.T) {
	const open = `{"state":"optional","resource_revision":3,"agent_ids":[],"capabilities":[],"tool_allowlist":[]}`
	const blocked = `{"state":"blocked"}`
	cases := []struct {
		rule string
		ok   bool
	}{
		{open, true},
		{blocked, true},
		{`{"state":"required","resource_revision":1,"agent_ids":["summarizer"],"capabilities":["summarize"]}`, true},
		{`{"state":"blocked","order":0}`, false},
		{`{"state":"blocked","agent_ids":[]}`, false},
		{`{"state":"optional","resource_revision":1,"agent_ids":[]}`, false},
		{`{"state":"optional","resource_revision":1,"agent_ids":[],"capabilities":null}`, false},
		{`{"state":"optional","resource_revision":1,"agent_ids":["same","same"],"capabilities":[]}`, false},
		{`{"state":"default_on","resource_revision":0,"agent_ids":[],"capabilities":[]}`, false},
		{`{"state":"required","resource_revision":1,"agent_ids":[],"capabilities":[],"order":-1}`, false},
		{`{"state":"blocked","state":"blocked"}`, false},
		{`{"State":"blocked"}`, false},
		{`{"state":"blocked","unexpected":[]}`, false},
	}
	for _, tc := range cases {
		t.Run(tc.rule, func(t *testing.T) {
			raw := `{"base_revision":0,"expected_draft_version":0,"reason":"fixture","settings":{"baseline":` +
				tc.rule + `,"project_overrides":[],"clear_emergency_disable_ids":[]}}`
			r := httptest.NewRequest("PUT", "/policy/draft", strings.NewReader(raw))
			r.Header.Set("Content-Type", "application/json")
			var input agentResourcePolicyDraftInput
			err := decodeAgentResourcePolicy(r, &input)
			var settings agentresources.PlatformPolicyRules
			if err == nil {
				settings, err = input.validate()
			}
			if (err == nil) != tc.ok {
				t.Fatalf("validation got %v, want accepted=%t", err, tc.ok)
			}
			if tc.rule == open {
				data, err := json.Marshal(settings.Baseline)
				if err != nil {
					t.Fatal(err)
				}
				var wire map[string]json.RawMessage
				if err := json.Unmarshal(data, &wire); err != nil {
					t.Fatal(err)
				}
				for _, field := range []string{"agent_ids", "capabilities", "tool_allowlist"} {
					if string(wire[field]) != "[]" {
						t.Errorf("open rule changed empty %s to %s", field, wire[field])
					}
				}
			}
		})
	}
}

func TestAgentResourcePolicyRuleSelectionAndReplacement(t *testing.T) {
	required := agentresources.PlatformPolicyRule{
		State: agentresources.PlatformPolicyRequired, ResourceRevision: 3,
		AgentIDs: []string{"summary"}, Capabilities: []string{"write"}, ToolAllowlist: &[]string{"notes.read"},
	}
	settings := implicitAgentResourcePolicy("fixture").Settings
	settings.ProjectOverrides = []agentresources.PlatformPolicyProjectOverride{{ProjectID: "project-a", Rule: required}}
	if settings.RuleForProject("workspace-a", "project-b").State != agentresources.PlatformPolicyBlocked ||
		!required.Matches("summary", "write") || required.Matches("summary", "read") || required.Matches("review", "write") {
		t.Fatal("Project override or selector intersection differs from the P0 rule")
	}
	if !selectedAgentResourcePolicyContent(required, "off", false) {
		t.Fatal("Project selection disabled required content")
	}
	optional := required
	optional.State = agentresources.PlatformPolicyOptional
	if !selectedAgentResourcePolicyContent(optional, "inherit", true) || selectedAgentResourcePolicyContent(optional, "inherit", false) ||
		selectedAgentResourcePolicyContent(optional, "off", true) {
		t.Fatal("optional rule did not preserve delegation and explicit off")
	}
	if replacementAgentResourcePolicyCovers(required, optional) {
		t.Fatal("optional rule restored an old mandatory scope")
	}
	weaker := required
	weaker.ToolAllowlist = nil
	if replacementAgentResourcePolicyCovers(required, weaker) {
		t.Fatal("replacement removed a frozen hard control")
	}
	broader := required
	broader.AgentIDs, broader.ResourceRevision = nil, 4
	if !replacementAgentResourcePolicyCovers(required, broader) || replacementAgentResourcePolicyCovers(broader, required) {
		t.Fatal("replacement coverage did not compare the full frozen selector")
	}
	other := required
	other.Capabilities = []string{"read"}
	if agentResourcePolicyRulesOverlap(required, other) {
		t.Fatal("mutually exclusive capabilities were treated as overlapping")
	}
}
