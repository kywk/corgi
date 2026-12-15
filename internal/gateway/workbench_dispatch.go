package gateway

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"
)

type WorkbenchTaskTarget = WorkbenchTarget

type WorkbenchTaskSubmission struct {
	Target         WorkbenchTaskTarget `json:"target"`
	Input          json.RawMessage     `json:"input"`
	IdempotencyKey string              `json:"idempotency_key"`
}

type workbenchTargetRoute struct {
	WorkbenchTaskTarget
	Strategy string   `json:"strategy,omitempty"`
	Agents   []string `json:"-"`
}

type workbenchDispatchModel struct {
	ProviderID string `json:"provider_id"`
	ModelID    string `json:"provider_model_id"`
	Version    int64  `json:"model_version"`
}

// The publication owner supplies membership and resolves pinned resources.
// The provider owner supplies a single composite binding and its live grant.
type workbenchDispatchSource interface {
	catalog(*operation, Scope) (int64, []workbenchTargetRoute, error)
	// Resolve the latest publication with zero values, or the admitted revision and time of an existing task.
	resolve(*operation, Scope, WorkbenchTaskTarget, string, int64, time.Time) (WorkbenchAttemptConfiguration, error)
	binding(*operation, Scope, CompanyAgentSnapshot) (workbenchDispatchModel, error)
}

var (
	errWorkbenchDispatchUnavailable = &apiError{503, "workbench_dispatch_unavailable", "Workbench dispatch dependencies are unavailable"}
)

func (op *operation) consumerKeyProject(identity WorkbenchConsumerIdentity) (Project, error) {
	if !validID(identity.SourceKeyID) || !validID(identity.UserID) {
		return Project{}, errUnauthenticated
	}
	if !validWorkbenchScope(identity.Scope) {
		return Project{}, errNotFound
	}
	var scope Scope
	var lineageID string
	var suspended bool
	err := op.row(`SELECT k.workspace_id,c.project_id,k.lineage_id,l.suspended_at IS NOT NULL
 FROM gateway_keys k JOIN gateway_key_lineages l USING(workspace_id,lineage_id)
 JOIN gateway_workspaces w ON w.id=k.workspace_id AND w.status='active'
 JOIN gateway_consumers c ON (c.workspace_id,c.lineage_id)=(k.workspace_id,k.lineage_id)
 `+activeClientJoin+` JOIN gateway_projects p ON (p.workspace_id,p.id)=(c.workspace_id,c.project_id)
 WHERE k.id=$1 AND k.workspace_id=$2 AND c.project_id=$3 AND p.status='active'
 AND k.revoked_at IS NULL AND l.revoked_at IS NULL AND k.expires_at>$4
 AND (k.revoke_after IS NULL OR k.revoke_after>$4) AND c.enabled
 AND 'discover'=ANY(cp.actions) AND '*'=ANY(cp.targets) AND 'discover'=ANY(c.actions) AND '*'=ANY(c.targets) FOR SHARE`,
		identity.SourceKeyID, identity.Scope.WorkspaceID, identity.Scope.ProjectID, op.now).
		Scan(&scope.WorkspaceID, &scope.ProjectID, &lineageID, &suspended)
	if err != nil {
		return Project{}, authFailure(err)
	}
	if suspended {
		return Project{}, errCredentialSuspended
	}
	op.actor = principal{
		Identity:      Identity{WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID, UserID: identity.UserID},
		AdminIdentity: AdminIdentity{Actor: Actor{Kind: "consumer", ID: identity.UserID, Role: "consumer"}},
		keyID:         identity.SourceKeyID,
		keyLineageID:  lineageID,
		credentialID:  identity.SourceKeyID,
	}
	return op.consumerProject()
}

func (op *operation) workbenchCatalog(scope Scope) (int64, []workbenchTargetRoute, error) {
	if op.gateway.workbenchDispatch == nil {
		return 0, nil, errWorkbenchDispatchUnavailable
	}
	return op.gateway.workbenchDispatch.catalog(op, scope)
}

func (op *operation) currentWorkbenchRoute(scope Scope, target WorkbenchTaskTarget) (int64, workbenchTargetRoute, error) {
	revision, routes, err := op.workbenchCatalog(scope)
	if err != nil {
		return 0, workbenchTargetRoute{}, err
	}
	for _, route := range routes {
		if route.WorkbenchTaskTarget == target {
			return revision, route, nil
		}
	}
	return 0, workbenchTargetRoute{}, errNotFound
}

func taskSubmissionHash(scope Scope, actor principal, body WorkbenchTaskSubmission, a2aContext *string) []byte {
	return jsonHash(struct {
		Scope        Scope
		UserID       string
		KeyLineageID string
		Submission   WorkbenchTaskSubmission
		A2AContext   *string `json:",omitempty"`
	}{scope, actor.UserID, actor.keyLineageID, body, a2aContext})
}

func (op *operation) enqueueWorkbenchTask(p Project, body WorkbenchTaskSubmission) (string, error) {
	if !body.Target.valid() || !validID(body.IdempotencyKey) {
		return "", invalid("Invalid task target or idempotency_key")
	}
	var err error
	body.Input, err = canonicalJSON(body.Input)
	if err != nil {
		return "", err
	}
	if err := p.checkCreation(); err != nil {
		return "", err
	}
	scope := Scope{WorkspaceID: p.WorkspaceID, ProjectID: p.ID}
	if op.actor.WorkspaceID != scope.WorkspaceID || op.actor.ProjectID != scope.ProjectID {
		return "", errForbidden
	}
	enabled, err := op.dispatchTargetEnabled(scope, body.Target)
	if err != nil {
		return "", err
	}
	if !enabled {
		return "", errNotFound
	}
	var alias string
	err = op.row(`SELECT alias FROM gateway_publications WHERE workspace_id=$1 AND project_id=$2 AND id=$3`, scope.WorkspaceID, scope.ProjectID, publicationBinding{Target: body.Target}.id()).Scan(&alias)
	switch err {
	case nil:
		if err := op.checkPublishedAvailability(alias, "invoke"); err != nil {
			return "", err
		}
	case sql.ErrNoRows:
		if !op.actor.allows("invoke", body.Target.ID) {
			return "", errForbidden
		}
	default:
		return "", err
	}
	revision, route, err := op.currentWorkbenchRoute(scope, body.Target)
	if err != nil {
		return "", err
	}
	hash := taskSubmissionHash(scope, op.actor, body, nil)
	existing, existingHash, err := op.taskSubmission(scope, body.IdempotencyKey)
	if err == nil {
		if _, _, err := op.selectWorkbenchCandidate(scope, body.Target, 0, time.Time{}, route.Agents, 0); err != nil {
			return "", err
		}
		if !bytes.Equal(hash, existingHash) {
			return "", errConflict
		}
		if err := op.checkTaskResourcePolicyByID(existing); err != nil && !errors.Is(err, errResourceRevoked) {
			return "", err
		}
		op.event.TaskID = existing
		return existing, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	candidates, err := op.workbenchCandidateOrder(scope, revision, route)
	if err != nil {
		return "", err
	}
	candidate, skipped, err := op.selectWorkbenchCandidate(scope, body.Target, 0, time.Time{}, candidates, 0)
	if err != nil {
		return "", err
	}
	id, err := randomID("task-")
	if err != nil {
		return "", err
	}
	if err := op.insertTask(id, p, candidate.Snapshot, body.Input, op.actor.keyID, body.IdempotencyKey, hash, nil); err != nil {
		return "", err
	}
	if err := op.recordWorkbenchDispatch(id, scope, route.Strategy, candidates, candidate, skipped); err != nil {
		return "", err
	}
	op.event.TaskID, op.event.AgentID = id, candidate.Snapshot.AgentID
	return id, nil
}

func (op *operation) workbenchCandidateOrder(scope Scope, revision int64, route workbenchTargetRoute) ([]string, error) {
	if route.Strategy != "round_robin" || len(route.Agents) < 2 {
		return route.Agents, nil
	}
	var start int
	err := op.row(`INSERT INTO gateway_dispatch_round_robin (workspace_id,project_id,group_id,publication_revision,next_index)
		VALUES ($1,$2,$3,$4,1) ON CONFLICT (workspace_id,project_id,group_id,publication_revision)
		DO UPDATE SET next_index=(gateway_dispatch_round_robin.next_index+1)%$5
		RETURNING (next_index+$5-1)%$5`, scope.WorkspaceID, scope.ProjectID, route.ID, revision, len(route.Agents)).Scan(&start)
	if err != nil {
		return nil, err
	}
	return rotateWorkbenchCandidates(route.Agents, start), nil
}

func rotateWorkbenchCandidates(agents []string, start int) []string {
	return slices.Concat(agents[start:], agents[:start])
}

type workbenchCandidate struct {
	index int
	WorkbenchAttemptConfiguration
	Model workbenchDispatchModel
}

type workbenchSkippedAgent struct {
	AgentID    string `json:"agent_id"`
	ReasonCode string `json:"reason_code"`
}

func workbenchCandidateDenied(err error) bool {
	var fault *apiError
	if !errors.As(err, &fault) {
		return false
	}
	switch fault.Code {
	case errNotFound.Code, errPolicy.Code, errResourceRevoked.Code, errResourcePolicyEmergencyDisabled.Code:
		return true
	default:
		return false
	}
}

func (op *operation) resolveWorkbenchCandidate(scope Scope, target WorkbenchTaskTarget,
	agentID string, revision int64, admitted time.Time) (workbenchCandidate, error) {
	source := op.gateway.workbenchDispatch
	if source == nil {
		return workbenchCandidate{}, errWorkbenchDispatchUnavailable
	}
	config, err := source.resolve(op, scope, target, agentID, revision, admitted)
	if err != nil {
		return workbenchCandidate{}, err
	}
	if config.Snapshot.AgentID != agentID {
		return workbenchCandidate{}, errPolicy
	}
	model, err := source.binding(op, scope, config.Snapshot)
	return workbenchCandidate{WorkbenchAttemptConfiguration: config, Model: model}, err
}

func (op *operation) selectWorkbenchCandidate(scope Scope, target WorkbenchTaskTarget,
	revision int64, admitted time.Time, candidates []string, start int) (workbenchCandidate, []workbenchSkippedAgent, error) {
	skipped := []workbenchSkippedAgent{}
	lastErr := error(errNotFound)
	for i := start; i < len(candidates); i++ {
		candidate, err := op.resolveWorkbenchCandidate(scope, target, candidates[i], revision, admitted)
		if err == nil {
			candidate.index = i
			return candidate, skipped, nil
		}
		if !workbenchCandidateDenied(err) {
			return workbenchCandidate{}, nil, err
		}
		lastErr = err
		skipped = append(skipped, workbenchSkippedAgent{candidates[i], err.Error()})
	}
	return workbenchCandidate{}, skipped, lastErr
}

// Admission and failover select only enabled members. The shared Workspace
// lock serializes this read with management writes, including a first switch.
func (op *operation) dispatchTargetEnabled(s Scope, target WorkbenchTarget) (bool, error) {
	var enabled bool
	if err := op.row("SELECT true FROM gateway_workspaces WHERE id=$1 AND status='active' FOR SHARE", s.WorkspaceID).Scan(&enabled); err != nil {
		return false, missing(err)
	}
	err := op.row(`SELECT NOT EXISTS(SELECT FROM gateway_target_availability WHERE
 (workspace_id,project_id,target_kind,target_id)=($1,$2,$3,$4) AND NOT enabled)`, s.WorkspaceID, s.ProjectID, target.Type, target.ID).Scan(&enabled)
	return enabled, missing(err)
}
