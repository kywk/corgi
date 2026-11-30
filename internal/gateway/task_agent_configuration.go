package gateway

import (
	"encoding/json"
	"time"
)

// Project only configuration metadata. Task payloads and instruction text are
// available through execution paths, with their own authorization and retention.
type taskAgentSettings struct {
	AgentRevision                int64         `json:"agent_revision,omitempty"`
	AssignmentRevision           int64         `json:"assignment_revision,omitempty"`
	Capability                   string        `json:"capability"`
	ModelID                      string        `json:"model_id"`
	ModelRoute                   string        `json:"model_route"`
	ModelRequests                int64         `json:"model_requests"`
	Tools                        []string      `json:"tools"`
	Skills                       []string      `json:"skills"`
	Pricing                      *AgentPricing `json:"pricing"`
	HarnessConfigured            *bool         `json:"harness_configured,omitempty"`
	DomainInstructionsConfigured *bool         `json:"domain_instructions_configured,omitempty"`
}

type currentTaskAgentSettings struct {
	taskAgentSettings
	PolicyVersion             int64      `json:"policy_version"`
	AgentPublishedAt          *time.Time `json:"agent_published_at,omitempty"`
	AssignmentPublishedAt     *time.Time `json:"assignment_published_at,omitempty"`
	AgentEnabled              bool       `json:"agent_enabled"`
	AllowProjectCustomization bool       `json:"allow_project_customization"`
	InheritsSkills            bool       `json:"inherits_skills"`
}

type taskAgentConfiguration struct {
	Scope
	TaskID                 string                    `json:"task_id"`
	AgentID                string                    `json:"agent_id,omitempty"`
	SubmittedAt            time.Time                 `json:"submitted_at"`
	SubmittedPolicyVersion int64                     `json:"submitted_policy_version"`
	ObservedAt             time.Time                 `json:"observed_at"`
	SnapshotPurged         bool                      `json:"snapshot_purged"`
	Snapshot               *taskAgentSettings        `json:"snapshot"`
	Current                *currentTaskAgentSettings `json:"current"`
}

func getTaskAgentConfiguration(op *operation) (reply, error) {
	if _, err := eventQueryValues(op.request.URL.RawQuery, "project_id", "workspace_id"); err != nil {
		return reply{}, err
	}
	scope, err := op.queryScope()
	if err != nil {
		return reply{}, err
	}
	id := op.request.PathValue("id")
	if !validID(id) {
		return reply{}, errNotFound
	}
	comparison := taskAgentConfiguration{TaskID: id, ObservedAt: op.now}
	var snapshot []byte
	var harness, domainInstructions *bool
	args := []any{id, scope.ProjectID, scope.WorkspaceID}
	allowed := op.scopeFilter("t.project_id", "t.workspace_id", &args)
	err = op.row(`SELECT t.project_id,t.workspace_id,t.agent_id,t.created_at,t.policy_version,t.payload_purged_at IS NOT NULL,
		t.agent_snapshot - ARRAY['harness','domain_instructions'],
		(t.agent_snapshot->>'harness') <> '', (t.agent_snapshot->>'domain_instructions') <> ''
		FROM gateway_tasks t WHERE t.id=$1 AND ($2='' OR t.project_id=$2)
		AND ($3='' OR t.workspace_id=$3) AND `+allowed, args...).Scan(&comparison.ProjectID, &comparison.WorkspaceID,
		&comparison.AgentID, &comparison.SubmittedAt, &comparison.SubmittedPolicyVersion, &comparison.SnapshotPurged,
		&snapshot, &harness, &domainInstructions)
	if err != nil {
		return reply{}, missing(err)
	}
	asUTC(&comparison.SubmittedAt)
	if snapshot != nil {
		if err := json.Unmarshal(snapshot, &comparison.Snapshot); err != nil {
			return reply{}, err
		}
		if comparison.Snapshot != nil {
			comparison.Snapshot.HarnessConfigured = harness
			comparison.Snapshot.DomainInstructionsConfigured = domainInstructions
		}
	}
	if comparison.AgentID != "" {
		comparison.Current, err = op.currentTaskAgentSettings(comparison.Scope, comparison.AgentID)
		if err != nil {
			return reply{}, err
		}
	}
	return respond(200, comparison), nil
}

func (op *operation) currentTaskAgentSettings(scope Scope, agentID string) (*currentTaskAgentSettings, error) {
	assignment, err := op.workspaceAgent(scope.ProjectID, scope.WorkspaceID, agentID)
	if err == errNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	current := currentTaskAgentSettings{
		AgentEnabled: assignment.Agent.Enabled, AllowProjectCustomization: assignment.AllowProjectCustomization,
		InheritsSkills: !assignment.AllowProjectCustomization || assignment.Customization.Skills == nil,
	}
	err = op.row(`SELECT p.policy_version,
		(SELECT published_at FROM gateway_release_revisions WHERE project_id='' AND workspace_id='' AND agent_id=$3 AND revision=$4),
		(SELECT published_at FROM gateway_release_revisions WHERE project_id=$1 AND workspace_id=$2 AND agent_id=$3 AND revision=$5)
		FROM gateway_projects p WHERE p.id=$1`, scope.ProjectID, scope.WorkspaceID, agentID, assignment.Agent.Revision, assignment.Revision).
		Scan(&current.PolicyVersion, &current.AgentPublishedAt, &current.AssignmentPublishedAt)
	if err != nil {
		return nil, err
	}
	asUTC(current.AgentPublishedAt)
	asUTC(current.AssignmentPublishedAt)
	s := assignment.snapshot(current.PolicyVersion)
	harness, domainInstructions := s.Harness != "", s.DomainInstructions != ""
	current.taskAgentSettings = taskAgentSettings{
		AgentRevision: s.AgentRevision, AssignmentRevision: s.AssignmentRevision,
		Capability: s.Capability, ModelID: s.ModelID, ModelRoute: s.ModelRoute, ModelRequests: s.ModelRequests,
		Tools: s.Tools, Skills: s.Skills, Pricing: &s.Pricing,
		HarnessConfigured: &harness, DomainInstructionsConfigured: &domainInstructions,
	}
	return &current, nil
}
