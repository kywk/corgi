package gateway

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"
)

// WorkbenchTaskTarget is the consumer's typed dispatch key.
type WorkbenchTaskTarget struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

func (t WorkbenchTaskTarget) valid() bool {
	return (t.Type == "agent" || t.Type == "group") && validID(t.ID)
}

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
	binding(*operation, Scope, string, string) (workbenchDispatchModel, error)
}

var (
	errWorkbenchDispatchUnavailable = &apiError{503, "workbench_dispatch_unavailable", "Workbench dispatch dependencies are unavailable"}
)

func (g *Gateway) workbenchDispatchRoutes() {
	g.route("GET /v1/workbench/targets", RoleProject, "", listWorkbenchTargets)
	g.route("POST /v1/workbench/tasks", RoleProject, "task.create", createWorkbenchTask)
	g.route("GET /v1/workbench/tasks/{id}", RoleProject, "", getWorkbenchDispatchTask)
}

// The HTTP credential identifies exactly one confirmed Project using the PW02
// projection. Embedded callers can supply a verified replacement identity.
func (op *operation) workbenchHTTPIdentity() (WorkbenchConsumerIdentity, error) {
	var identity WorkbenchConsumerIdentity
	if op.request.URL.RawQuery != "" {
		return identity, invalid("Workbench dispatch does not accept query parameters")
	}
	if op.actor.keyID == "" {
		return identity, errUnauthenticated
	}
	if len(op.actor.WorkspaceIDs) != 1 {
		return identity, errNotFound
	}
	identity.SourceKeyID, identity.UserID = op.actor.keyID, op.actor.UserID
	err := op.row(`SELECT project_id,workspace_id FROM gateway_workbench_consumer_key_sources WHERE key_id=$1`,
		identity.SourceKeyID).Scan(&identity.Scope.ProjectID, &identity.Scope.WorkspaceID)
	return identity, missing(err)
}

func listWorkbenchTargets(op *operation) (reply, error) {
	identity, err := op.workbenchHTTPIdentity()
	if err != nil {
		return reply{}, err
	}
	legacy, _, err := op.workbenchConsumerScope(identity)
	if err != nil {
		return reply{}, err
	}
	revision, routes, err := op.workbenchCatalog(identity.Scope)
	if errors.Is(err, errNotFound) {
		revision, routes, err = 0, nil, nil
	}
	if err != nil {
		return reply{}, err
	}
	targets := make([]workbenchTargetRoute, 0, len(routes))
	for _, route := range routes {
		_, _, err := op.selectWorkbenchCandidate(identity.Scope, legacy.ProjectID, route.WorkbenchTaskTarget,
			0, time.Time{}, route.Agents, 0)
		if err == nil {
			targets = append(targets, route)
		} else if !workbenchCandidateDenied(err) {
			return reply{}, err
		}
	}
	return respond(http.StatusOK, struct {
		PublicationRevision int64                  `json:"publication_revision"`
		Targets             []workbenchTargetRoute `json:"targets"`
	}{revision, targets}), nil
}

func createWorkbenchTask(op *operation) (reply, error) {
	identity, err := op.workbenchHTTPIdentity()
	if err != nil {
		return reply{}, err
	}
	var body WorkbenchTaskSubmission
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	id, err := op.enqueueWorkbenchTask(identity, body)
	if err != nil {
		return reply{}, err
	}
	return accepted(id), nil
}

// SubmitWorkbenchTask accepts a replacement identity already verified by
// the embedding host. Gateway verifies the live source key and scope again.
func (g *Gateway) SubmitWorkbenchTask(ctx context.Context, identity WorkbenchConsumerIdentity, body WorkbenchTaskSubmission) (string, error) {
	tx, now, err := g.transaction(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	op := operation{ctx: ctx, tx: tx, now: now, gateway: g}
	if err := op.expire(); err != nil {
		return "", err
	}
	op.event = AuditEvent{At: now, Action: "task.create", Outcome: "ok",
		UserID: identity.UserID, CredentialID: identity.SourceKeyID,
		Actor: &Actor{Kind: "consumer", ID: identity.UserID, Role: RoleProject}}
	id, err := op.enqueueWorkbenchTask(identity, body)
	if err != nil {
		return "", err
	}
	if err := op.audit(op.event); err != nil {
		return "", err
	}
	if err := op.commit(); err != nil {
		return "", err
	}
	return id, nil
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

func workbenchSubmissionHash(user, legacyWorkspace string, body WorkbenchTaskSubmission) []byte {
	if body.Target.Type == "agent" {
		return taskSubmissionHash(user, submitTask{WorkspaceID: legacyWorkspace, AgentID: body.Target.ID,
			Input: body.Input, IdempotencyKey: body.IdempotencyKey}, nil)
	}
	return jsonHash(struct {
		UserID, LegacyWorkspace string
		Submission              WorkbenchTaskSubmission
	}{user, legacyWorkspace, body})
}

func (op *operation) enqueueWorkbenchTask(identity WorkbenchConsumerIdentity, body WorkbenchTaskSubmission) (string, error) {
	if !body.Target.valid() || !validID(body.IdempotencyKey) {
		return "", invalid("Invalid task target or idempotency_key")
	}
	var err error
	body.Input, err = canonicalJSON(body.Input)
	if err != nil {
		return "", err
	}
	legacy, p, err := op.workbenchConsumerScope(identity)
	if err != nil {
		return "", err
	}
	op.event.ProjectID = p.ID
	revision, route, err := op.currentWorkbenchRoute(identity.Scope, body.Target)
	if err != nil {
		return "", err
	}
	hash := workbenchSubmissionHash(identity.UserID, legacy.WorkspaceID, body)
	existing, existingHash, err := op.taskSubmission(p.ID, body.IdempotencyKey)
	if err == nil {
		if _, _, err := op.selectWorkbenchCandidate(identity.Scope, p.ID, body.Target, 0, time.Time{}, route.Agents, 0); err != nil {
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
	candidates, err := op.workbenchCandidateOrder(identity.Scope, revision, route)
	if err != nil {
		return "", err
	}
	candidate, skipped, err := op.selectWorkbenchCandidate(identity.Scope, p.ID, body.Target, 0, time.Time{}, candidates, 0)
	if err != nil {
		return "", err
	}
	id, err := randomID("task-")
	if err != nil {
		return "", err
	}
	if err := op.insertTask(id, p, submitTask{WorkspaceID: legacy.WorkspaceID, AgentID: candidate.Snapshot.AgentID,
		Input: body.Input, IdempotencyKey: body.IdempotencyKey}, candidate.Snapshot, identity.SourceKeyID, hash, nil); err != nil {
		return "", err
	}
	if err := op.recordWorkbenchDispatch(id, identity.Scope, route.Strategy, candidates, candidate, skipped); err != nil {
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
	err := op.row(`INSERT INTO gateway_workbench_round_robin (workspace_id,project_id,group_id,publication_revision,next_index)
		VALUES ($1,$2,$3,$4,1) ON CONFLICT (workspace_id,project_id,group_id,publication_revision)
		DO UPDATE SET next_index=(gateway_workbench_round_robin.next_index+1)%$5
		RETURNING (next_index+$5-1)%$5`, scope.WorkspaceID, scope.ProjectID, route.ID, revision, len(route.Agents)).Scan(&start)
	if err != nil {
		return nil, err
	}
	return slices.Concat(route.Agents[start:], route.Agents[:start]), nil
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

func (op *operation) resolveWorkbenchCandidate(scope Scope, projectID string, target WorkbenchTaskTarget,
	agentID string, revision int64, admitted time.Time) (workbenchCandidate, error) {
	source := op.gateway.workbenchDispatch
	if source == nil {
		return workbenchCandidate{}, errWorkbenchDispatchUnavailable
	}
	config, err := source.resolve(op, scope, target, agentID, revision, admitted)
	if err != nil {
		return workbenchCandidate{}, err
	}
	snapshot := config.Snapshot
	if snapshot.AgentID != agentID || snapshot.ModelRoute != routeGateway || snapshot.ModelID == "" || snapshot.ModelRequests < 1 {
		return workbenchCandidate{}, errPolicy
	}
	model, err := source.binding(op, scope, projectID, snapshot.ModelID)
	return workbenchCandidate{WorkbenchAttemptConfiguration: config, Model: model}, err
}

func (op *operation) selectWorkbenchCandidate(scope Scope, projectID string, target WorkbenchTaskTarget,
	revision int64, admitted time.Time, candidates []string, start int) (workbenchCandidate, []workbenchSkippedAgent, error) {
	skipped := []workbenchSkippedAgent{}
	lastErr := error(errNotFound)
	for i := start; i < len(candidates); i++ {
		candidate, err := op.resolveWorkbenchCandidate(scope, projectID, target, candidates[i], revision, admitted)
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
