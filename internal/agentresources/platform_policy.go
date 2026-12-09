package agentresources

import (
	"encoding/json"
	"slices"
)

type PlatformPolicyState string

const (
	PlatformPolicyBlocked   PlatformPolicyState = "blocked"
	PlatformPolicyOptional  PlatformPolicyState = "optional"
	PlatformPolicyDefaultOn PlatformPolicyState = "default_on"
	PlatformPolicyRequired  PlatformPolicyState = "required"
)

// PlatformPolicyRule is stored separately from the worker manifest.
type PlatformPolicyRule struct {
	State                    PlatformPolicyState  `json:"state"`
	ResourceRevision         int64                `json:"resource_revision,omitempty"`
	AgentIDs                 []string             `json:"agent_ids,omitempty"`
	Capabilities             []string             `json:"capabilities,omitempty"`
	Order                    int64                `json:"order,omitempty"`
	ToolAllowlist            *[]string            `json:"tool_allowlist,omitempty"`
	RequiredHostCapabilities []string             `json:"required_host_capabilities,omitempty"`
	RequiredSteps            []PlatformPolicyStep `json:"required_steps,omitempty"`
}

type PlatformPolicyStep struct {
	StepID           string `json:"step_id"`
	StepType         string `json:"step_type"`
	ContractRevision int64  `json:"contract_revision"`
	ProfileID        string `json:"profile_id"`
	ProfileRevision  int64  `json:"profile_revision"`
}

func (r PlatformPolicyRule) Matches(agentID, capability string) bool {
	return (len(r.AgentIDs) == 0 || slices.Contains(r.AgentIDs, agentID)) &&
		(len(r.Capabilities) == 0 || slices.Contains(r.Capabilities, capability))
}

func (r PlatformPolicyRule) MarshalJSON() ([]byte, error) {
	if r.State == PlatformPolicyBlocked {
		return json.Marshal(struct {
			State PlatformPolicyState `json:"state"`
		}{r.State})
	}
	type ruleFields PlatformPolicyRule
	return json.Marshal(struct {
		ruleFields
		AgentIDs     []string `json:"agent_ids"`
		Capabilities []string `json:"capabilities"`
	}{ruleFields(r), append([]string{}, r.AgentIDs...), append([]string{}, r.Capabilities...)})
}

type PlatformPolicyProjectOverride struct {
	WorkspaceID string             `json:"workspace_id"`
	ProjectID   string             `json:"project_id"`
	Rule        PlatformPolicyRule `json:"rule"`
}

type PlatformPolicyRules struct {
	Baseline                 PlatformPolicyRule              `json:"baseline"`
	ProjectOverrides         []PlatformPolicyProjectOverride `json:"project_overrides"`
	ClearEmergencyDisableIDs []string                        `json:"clear_emergency_disable_ids"`
}

func (r PlatformPolicyRules) RuleForProject(workspaceID, projectID string) PlatformPolicyRule {
	for _, override := range r.ProjectOverrides {
		if override.WorkspaceID == workspaceID && override.ProjectID == projectID {
			return override.Rule
		}
	}
	return r.Baseline
}
