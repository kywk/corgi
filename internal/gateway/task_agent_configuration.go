package gateway

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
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

	AgentResources *agentresources.Manifest       `json:"agent_resources,omitempty"`
	ResourcePolicy *agentresources.PolicySnapshot `json:"agent_resource_policy,omitempty"`
}

type currentTaskAgentSettings struct {
	taskAgentSettings
	PolicyVersion             int64      `json:"policy_version"`
	AgentPublishedAt          *time.Time `json:"agent_published_at,omitempty"`
	AssignmentPublishedAt     *time.Time `json:"assignment_published_at,omitempty"`
	AgentEnabled              bool       `json:"agent_enabled"`
	AllowProjectCustomization bool       `json:"allow_project_customization"`
	InheritsSkills            bool       `json:"inherits_skills"`

	AgentResourceBlockers []AgentResourceProblem `json:"agent_resource_blockers,omitempty"`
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
	PublicationRevision    *int64                    `json:"publication_revision"`

	AgentResourceDeliveries       []agentResourceDelivery       `json:"agent_resource_deliveries,omitempty"`
	AgentResourcePolicyDeliveries []agentResourcePolicyDelivery `json:"agent_resource_policy_deliveries,omitempty"`
}

type agentResourceDelivery struct {
	AttemptID    string                      `json:"attempt_id"`
	NodeID       string                      `json:"node_id"`
	DispatchedAt time.Time                   `json:"dispatched_at"`
	LoadedEvent  *agentresources.LoadReceipt `json:"loaded_event,omitempty"`
}

type agentResourcePolicyDelivery struct {
	agentResourceDelivery
	LeaseVersion int64                  `json:"lease_version"`
	StepEvidence []resourceStepEvidence `json:"step_evidence"`
}

func agentResourceDeliveryView(attemptID, nodeID string, dispatchedAt time.Time, raw []byte) (agentResourceDelivery, error) {
	d := agentResourceDelivery{AttemptID: attemptID, NodeID: nodeID, DispatchedAt: dispatchedAt.UTC()}
	if raw != nil {
		if err := json.Unmarshal(raw, &d.LoadedEvent); err != nil {
			return d, err
		}
	}
	return d, nil
}

func getTaskAgentConfiguration(op *operation) (reply, error) {
	query, err := eventQueryValues(op.request.URL.RawQuery, "project_id", "workspace_id",
		"workbench_project_id", "workbench_workspace_id")
	if err != nil {
		return reply{}, err
	}
	scope, err := op.queryOperationsScope(query)
	if err != nil {
		return reply{}, err
	}
	id := op.request.PathValue("id")
	if !validID(id) {
		return reply{}, errNotFound
	}
	comparison := taskAgentConfiguration{TaskID: id, ObservedAt: op.now}
	var snapshot, resources []byte
	var harness, domainInstructions *bool
	args := []any{id, scope.ProjectID, scope.WorkspaceID}
	allowed := op.operationsScopeFilter(scope, "t.project_id", "t.workspace_id", &args)
	err = op.row(`SELECT t.project_id,t.workspace_id,`+taskOriginalAgent+`,t.created_at,
		COALESCE((submitted.snapshot->>'policy_version')::bigint,t.policy_version),t.payload_purged_at IS NOT NULL,
		submitted.snapshot - CASE WHEN t.payload_purged_at IS NULL THEN ARRAY['harness','domain_instructions','agent_resources']
            ELSE ARRAY['harness','domain_instructions','agent_resources','tools','skills'] END,
		gateway_agent_resource_metadata(submitted.snapshot->'agent_resources'),
		CASE WHEN t.payload_purged_at IS NULL THEN submitted.snapshot->>'harness' <> '' END,
		CASE WHEN t.payload_purged_at IS NULL THEN submitted.snapshot->>'domain_instructions' <> '' END,d.publication_revision
		FROM gateway_tasks t LEFT JOIN gateway_attempts a ON a.id=t.attempt_id AND a.task_id=t.id`+op.operationsDispatchJoins()+`
		CROSS JOIN LATERAL (SELECT COALESCE(d.initial_snapshot->'agent_snapshot',t.agent_snapshot) AS snapshot) submitted
		WHERE t.id=$1 AND ($2='' OR t.project_id=$2)
		AND ($3='' OR t.workspace_id=$3) AND `+allowed, args...).Scan(&comparison.ProjectID, &comparison.WorkspaceID,
		&comparison.AgentID, &comparison.SubmittedAt, &comparison.SubmittedPolicyVersion, &comparison.SnapshotPurged,
		&snapshot, &resources, &harness, &domainInstructions, &comparison.PublicationRevision)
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
			if resources != nil {
				if err := json.Unmarshal(resources, &comparison.Snapshot.AgentResources); err != nil {
					return reply{}, err
				}
			}
		}
	}
	if comparison.AgentID != "" {
		comparison.Current, err = op.currentTaskAgentSettings(comparison.Scope, comparison.AgentID)
		if err != nil {
			return reply{}, err
		}
	}
	comparison.AgentResourceDeliveries, err = op.taskAgentResourceDeliveries(id)
	if err != nil {
		return reply{}, err
	}
	comparison.AgentResourcePolicyDeliveries, err = op.taskAgentResourcePolicyDeliveries(id)
	if err != nil {
		return reply{}, err
	}
	return respond(200, comparison), nil
}

func (op *operation) taskAgentResourceDeliveries(taskID string) ([]agentResourceDelivery, error) {
	rows, err := op.rows(`SELECT id,node_id,claimed_at,agent_resource_load_receipt FROM gateway_attempts
		WHERE task_id=$1 AND agent_resource_manifest_sha256 IS NOT NULL AND agent_resource_policy_snapshot_digest IS NULL
		ORDER BY claimed_at,id`, taskID)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (agentResourceDelivery, error) {
		var id, nodeID string
		var dispatchedAt time.Time
		var receipt []byte
		if err := row.Scan(&id, &nodeID, &dispatchedAt, &receipt); err != nil {
			return agentResourceDelivery{}, err
		}
		return agentResourceDeliveryView(id, nodeID, dispatchedAt, receipt)
	})
}

func (op *operation) taskAgentResourcePolicyDeliveries(taskID string) ([]agentResourcePolicyDelivery, error) {
	rows, err := op.rows(`SELECT id,node_id,lease_version,claimed_at,agent_resource_load_receipt FROM gateway_attempts
		WHERE task_id=$1 AND agent_resource_policy_snapshot_digest IS NOT NULL ORDER BY claimed_at,id`, taskID)
	if err != nil {
		return nil, err
	}
	deliveries, err := collect(rows, func(row scanner) (agentResourcePolicyDelivery, error) {
		var id, nodeID string
		var version int64
		var dispatchedAt time.Time
		var receipt []byte
		if err := row.Scan(&id, &nodeID, &version, &dispatchedAt, &receipt); err != nil {
			return agentResourcePolicyDelivery{}, err
		}
		delivery, err := agentResourceDeliveryView(id, nodeID, dispatchedAt, receipt)
		return agentResourcePolicyDelivery{delivery, version, []resourceStepEvidence{}}, err
	})
	if err != nil || len(deliveries) == 0 {
		return deliveries, err
	}
	rows, err = op.rows(resourceStepEvidenceSelect+` WHERE r.task_id=$1 ORDER BY e.attempt_id,e.step_ordinal`, taskID)
	if err != nil {
		return nil, err
	}
	evidence, err := collect(rows, scanResourceStepEvidence)
	if err != nil {
		return nil, err
	}
	index := make(map[string]*agentResourcePolicyDelivery, len(deliveries))
	for i := range deliveries {
		index[deliveries[i].AttemptID] = &deliveries[i]
	}
	for _, step := range evidence {
		if delivery := index[step.AttemptID]; delivery != nil {
			delivery.StepEvidence = append(delivery.StepEvidence, step)
		}
	}
	return deliveries, nil
}

func (op *operation) currentTaskAgentSettings(scope Scope, agentID string) (*currentTaskAgentSettings, error) {
	assignment, err := op.workspaceAgent(scope.ProjectID, scope.WorkspaceID, agentID)
	if err == errNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p, err := op.project(scope.ProjectID)
	if err != nil {
		return nil, err
	}
	current := currentTaskAgentSettings{
		AgentEnabled: assignment.Agent.Enabled, AllowProjectCustomization: assignment.AllowProjectCustomization,
		InheritsSkills: !assignment.AllowProjectCustomization || assignment.Customization.Skills == nil,
		PolicyVersion:  p.PolicyVersion,
	}
	err = op.row(`SELECT
		(SELECT published_at FROM gateway_release_revisions WHERE project_id='' AND workspace_id='' AND agent_id=$3 AND revision=$4),
		(SELECT published_at FROM gateway_release_revisions WHERE project_id=$1 AND workspace_id=$2 AND agent_id=$3 AND revision=$5)`,
		scope.ProjectID, scope.WorkspaceID, agentID, assignment.Agent.Revision, assignment.Revision).
		Scan(&current.AgentPublishedAt, &current.AssignmentPublishedAt)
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
	resolved, err := op.snapshotCompanyAgent(p, assignment)
	if err != nil {
		var resourceErr *agentResourceError
		var fault *apiError
		switch {
		case errors.As(err, &resourceErr):
			current.AgentResourceBlockers = []AgentResourceProblem{resourceErr.AgentResourceProblem}
		case errors.As(err, &fault) && fault.status < 500:
			current.AgentResourceBlockers = []AgentResourceProblem{{Code: fault.Code}}
		default:
			return nil, err
		}
	} else {
		current.Tools, current.ResourcePolicy = resolved.Tools, resolved.ResourcePolicy
		if resolved.Resources != nil {
			metadata := resolved.Resources.Metadata()
			current.AgentResources = &metadata
		}
	}
	return &current, nil
}
