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

// ConsumerIdentity carries an embedding host's verified user and source Key.
// If supplied, Scope must match the Project recorded on the Key.
type ConsumerIdentity struct {
	Scope       Scope
	SourceKeyID string
	UserID      string
}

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
	binding(*operation, Scope, ProviderModelRef) (workbenchDispatchModel, error)
}

var (
	errWorkbenchDispatchUnavailable = &apiError{503, "workbench_dispatch_unavailable", "Workbench dispatch dependencies are unavailable"}
)

func listTargets(op *operation) (reply, error) {
	if op.request.URL.RawQuery != "" {
		return reply{}, invalid("Targets lookup does not accept query parameters")
	}
	p, err := op.consumerProject()
	if err != nil {
		return reply{}, err
	}
	scope := Scope{WorkspaceID: p.WorkspaceID, ProjectID: p.ID}
	revision, routes, err := op.workbenchCatalog(scope)
	if errors.Is(err, errNotFound) {
		revision, routes, err = 0, nil, nil
	}
	if err != nil {
		return reply{}, err
	}
	targets := make([]workbenchTargetRoute, 0, len(routes))
	for _, route := range routes {
		_, _, err := op.selectWorkbenchCandidate(scope, route.WorkbenchTaskTarget,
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

func createTask(op *operation) (reply, error) {
	if op.request.URL.RawQuery != "" {
		return reply{}, invalid("Task submission does not accept query parameters")
	}
	var body WorkbenchTaskSubmission
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	p, err := op.consumerProject()
	if err != nil {
		return reply{}, err
	}
	id, err := op.enqueueWorkbenchTask(p, body)
	if err != nil {
		return reply{}, err
	}
	return accepted(id), nil
}

// SubmitTask accepts a replacement identity already verified by the embedding
// host. Gateway verifies the live source Key and derives its Project scope.
func (g *Gateway) SubmitTask(ctx context.Context, identity ConsumerIdentity, body WorkbenchTaskSubmission) (string, error) {
	tx, now, err := g.transaction(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	op := operation{ctx: ctx, tx: tx, now: now, gateway: g}
	p, err := op.consumerKeyProject(identity)
	if err != nil {
		return "", err
	}
	if err := op.expire(); err != nil {
		return "", err
	}
	op.event.At, op.event.Action, op.event.Outcome = now, "task.create", "ok"
	op.event.UserID, op.event.CredentialID, op.event.Actor = op.actor.UserID, op.actor.credentialID, &op.actor.Actor
	id, err := op.enqueueWorkbenchTask(p, body)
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

func (op *operation) consumerKeyProject(identity ConsumerIdentity) (Project, error) {
	if !validID(identity.SourceKeyID) || !validID(identity.UserID) {
		return Project{}, errUnauthenticated
	}
	var scope Scope
	var lineageID string
	var suspended bool
	err := op.row(`SELECT workspace_id,project_id,lineage_id,suspended_at IS NOT NULL
		FROM gateway_keys WHERE id=$1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>$2)`,
		identity.SourceKeyID, op.now).Scan(&scope.WorkspaceID, &scope.ProjectID, &lineageID, &suspended)
	if err != nil {
		return Project{}, authFailure(err)
	}
	if suspended {
		return Project{}, errCredentialSuspended
	}
	if identity.Scope != (Scope{}) && identity.Scope != scope {
		return Project{}, errNotFound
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
	snapshot := config.Snapshot
	ref := ProviderModelRef{ProviderID: snapshot.ProviderID, ModelID: snapshot.ModelID}
	if snapshot.AgentID != agentID || snapshot.ModelRoute != routeGateway || !ref.valid() || snapshot.ModelRequests < 1 {
		return workbenchCandidate{}, errPolicy
	}
	model, err := source.binding(op, scope, ref)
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
