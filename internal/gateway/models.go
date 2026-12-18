package gateway

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/lib/pq"
	"github.com/whippet/corgi/internal/modelmeter"
	"github.com/whippet/corgi/runtime"
)

const (
	routeGateway    = "gateway"
	routeNodeDirect = "node_direct"
	routeNone       = "none"
	routeExternal   = "external"
)

func parseModelRoutes(input json.RawMessage, prior []string) ([]string, error) {
	if input == nil {
		if len(prior) != 0 {
			return prior, nil
		}
		return []string{routeGateway}, nil
	}
	var routes []string
	if err := json.Unmarshal(input, &routes); err != nil || len(routes) == 0 || len(routes) > 2 ||
		!subset(routes, []string{routeGateway, routeNodeDirect}) || (len(routes) == 2 && routes[0] == routes[1]) {
		return nil, invalid("Model routes must contain gateway, node_direct or both")
	}
	return routes, nil
}

func (g *Gateway) sealCredential(project, id, credential string) ([]byte, error) {
	nonce := make([]byte, g.cipher.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return g.cipher.Seal(nonce, nonce, []byte(credential), []byte(project+"\x00"+id)), nil
}

func (g *Gateway) openCredential(project, id string, encrypted []byte) (string, error) {
	size := g.cipher.NonceSize()
	if len(encrypted) < size {
		return "", errors.New("stored model credential is invalid")
	}
	plain, err := g.cipher.Open(nil, encrypted[:size], encrypted[size:], []byte(project+"\x00"+id))
	return string(plain), err
}

type schedulingModel struct {
	providerID, modelID string
	providerKind        string
	version             int64
	routes              []string
	enabled             bool
	present             bool
	credential          bool
}

func (m schedulingModel) configuredOn(route string) bool {
	if route == routeExternal {
		return m.enabled && m.providerKind == providerManager && m.present
	}
	return m.enabled && slices.Contains(m.routes, route) && (route != routeGateway || m.present)
}

func (m schedulingModel) readyOn(route string) bool {
	return m.configuredOn(route) && (route == routeNodeDirect || m.credential)
}

const schedulingModelFields = `m.provider_id,m.model_id,p.kind,m.version,m.routes,m.present,
	(a.provider_id IS NOT NULL AND (a.available_until IS NULL OR a.available_until>$2))`

const grantedProviderModels = ` FROM gateway_provider_models m
	JOIN gateway_providers p ON p.id=m.provider_id
	JOIN gateway_provider_grants g ON g.provider_id=m.provider_id
	LEFT JOIN gateway_provider_availability a ON a.provider_id=p.id
	WHERE g.workspace_id=$1 AND g.enabled AND p.enabled AND m.enabled`

func scanSchedulingModel(row scanner) (schedulingModel, error) {
	var m schedulingModel
	err := row.Scan(&m.providerID, &m.modelID, &m.providerKind, &m.version, pq.Array(&m.routes), &m.present, &m.credential)
	m.enabled = err == nil
	return m, err
}

func (op *operation) selectableProviderModels(workspaceID string, modelIDs []string) ([]schedulingModel, error) {
	rows, err := op.rows(`SELECT `+schedulingModelFields+grantedProviderModels+`
		AND ($3::text[] IS NULL OR m.model_id=ANY($3))
		ORDER BY m.provider_id,m.model_id`, workspaceID, op.now, pq.Array(modelIDs))
	if err != nil {
		return nil, err
	}
	return collect(rows, scanSchedulingModel)
}

func (op *operation) schedulingModels(p Project) (map[string]schedulingModel, error) {
	models := make(map[string]schedulingModel)
	if len(p.Policy.ModelIDs) == 0 {
		return models, nil
	}
	all, err := op.selectableProviderModels(p.WorkspaceID, p.Policy.ModelIDs)
	if err != nil {
		return nil, err
	}
	for _, m := range all {
		if !m.readyOn(routeGateway) && !m.readyOn(routeNodeDirect) {
			continue
		}
		if _, duplicate := models[m.modelID]; duplicate {
			models[m.modelID] = schedulingModel{}
		} else {
			models[m.modelID] = m
		}
	}
	return models, nil
}

func (m schedulingModel) ref() ProviderModelRef {
	return ProviderModelRef{ProviderID: m.providerID, ModelID: m.modelID}
}

func (op *operation) findProviderModel(workspaceID, modelID, route string) (schedulingModel, error) {
	all, err := op.selectableProviderModels(workspaceID, []string{modelID})
	if err != nil {
		return schedulingModel{}, err
	}
	var match schedulingModel
	for _, m := range all {
		if !(m.readyOn(route) || route == "" && (m.readyOn(routeGateway) || m.readyOn(routeNodeDirect))) {
			continue
		}
		if match.enabled {
			return schedulingModel{}, errPolicy
		}
		match = m
	}
	if !match.enabled {
		return schedulingModel{}, errPolicy
	}
	return match, nil
}

func (op *operation) schedulingProviderModel(workspaceID string, ref ProviderModelRef) (schedulingModel, error) {
	return scanSchedulingModel(op.row(`SELECT `+schedulingModelFields+grantedProviderModels+`
		AND m.provider_id=$3 AND m.model_id=$4`, workspaceID, op.now, ref.ProviderID, ref.ModelID))
}

// Reconstruct an approved binding without depending on the provider heartbeat.
// Runtime status and admission still require readyProviderModel.
func (op *operation) requireConfiguredAgentModel(workspaceID string, agent CompanyAgent) error {
	m, err := op.schedulingProviderModel(workspaceID, agent.providerModel())
	if errors.Is(err, sql.ErrNoRows) || err == nil && !m.configuredOn(agent.ModelRoute) {
		return errPolicy
	}
	return err
}

func (op *operation) readyProviderModel(workspaceID string, ref ProviderModelRef, route string) (schedulingModel, error) {
	m, err := op.schedulingProviderModel(workspaceID, ref)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !m.readyOn(route) {
		return schedulingModel{}, errPolicy
	}
	return m, err
}

func (op *operation) claimProviderModel(workspaceID, taskID, modelID, route string, workbench bool) (schedulingModel, error) {
	if modelID == "" && !workbench {
		return schedulingModel{}, nil
	}
	var ref ProviderModelRef
	var version int64
	err := op.row(`SELECT COALESCE(d.provider_id,b.provider_id),COALESCE(d.provider_model_id,b.model_id),COALESCE(d.model_version,0)
		FROM gateway_tasks t
		LEFT JOIN gateway_task_model_bindings b ON b.task_id=t.id
		LEFT JOIN gateway_dispatches d ON d.task_id=t.id
		WHERE t.id=$1 AND (b.task_id IS NOT NULL OR d.task_id IS NOT NULL)`, taskID).Scan(&ref.ProviderID, &ref.ModelID, &version)
	if errors.Is(err, sql.ErrNoRows) {
		return schedulingModel{}, errPolicy
	}
	if err != nil {
		return schedulingModel{}, err
	}
	m, err := op.readyProviderModel(workspaceID, ref, route)
	if err == nil && workbench && m.version != version {
		return schedulingModel{}, errPolicy
	}
	return m, err
}

func (op *operation) attemptProviderModel(attemptID string) (ProviderModelRef, error) {
	var ref ProviderModelRef
	err := op.row(`SELECT COALESCE(d.provider_id,b.provider_id),COALESCE(d.provider_model_id,b.model_id)
		FROM gateway_attempts a LEFT JOIN gateway_task_model_bindings b ON b.task_id=a.task_id
		LEFT JOIN gateway_dispatch_attempts d ON d.attempt_id=a.id
		WHERE a.id=$1 AND (b.task_id IS NOT NULL OR d.attempt_id IS NOT NULL)`, attemptID).
		Scan(&ref.ProviderID, &ref.ModelID)
	if errors.Is(err, sql.ErrNoRows) {
		return ref, errPolicy
	}
	return ref, err
}

func (op *operation) requireAttemptModel(a attemptState, t taskState) error {
	if t.ModelID == "" {
		return nil
	}
	ref, err := op.attemptProviderModel(a.ID)
	if err != nil {
		return err
	}
	m, err := op.readyProviderModel(t.WorkspaceID, ref, a.ModelRoute)
	if err == nil && m.version != a.ModelVersion {
		return errPolicy
	}
	return err
}

var (
	errModelPending  = &apiError{409, "model_request_pending", "Model request has already been sent"}
	errModelProvider = &apiError{502, "model_provider_failed", "Model provider request failed"}
)

type modelCall struct {
	Version   int64           `json:"lease_version"`
	RequestID string          `json:"request_id"`
	Request   json.RawMessage `json:"request"`
}

type modelDispatch struct {
	endpoint        string
	credential      string
	body            []byte
	key             modelRouteAttempt
	fallback        *modelFallback
	deadline        *time.Time
	payload         map[string]json.RawMessage
	hash            []byte
	providerID      string
	providerKind    string
	managerRevision int64
	// providerOutbound routes the call through the provider's own session
	// instead of an endpoint; attemptID names the call's owner in that table.
	providerOutbound bool
	attemptID        string
}

// modelWaitHold is how long a waiting /model request holds its connection
// (D9), under the 60 second proxy read timeout the contract assumes.
var modelWaitHold = 25 * time.Second

const (
	modelWaitHeader = "X-Gateway-Model-Wait"
	// The detached dispatch may outlive the model deadline by this much to settle the receipt.
	modelSettleSlack = 30 * time.Second
)

// modelPollInterval is how often a held retry re-reads the receipt when no notification arrives.
var modelPollInterval = time.Second

func (g *Gateway) handleModel(w http.ResponseWriter, r *http.Request) {
	var call modelCall
	var dispatch *modelDispatch
	var actor principal
	var hold bool
	out, err := g.execute(r, gateNode, "model.request", func(op *operation) (reply, error) {
		if err := decode(r, &call, false); err != nil {
			return reply{}, err
		}
		if values := r.Header.Values(modelWaitHeader); len(values) != 0 {
			if len(values) != 1 || values[0] != "1" {
				return reply{}, invalid(modelWaitHeader + " accepts only 1")
			}
			hold = true
		}
		var out reply
		var err error
		out, dispatch, err = op.prepareModel(call)
		actor = op.actor
		return out, err
	})
	switch {
	case err == nil && dispatch != nil && hold:
		out, err = g.dispatchHeld(r, call, dispatch, actor)
	case err == nil && dispatch != nil:
		callCtx, cancel := context.WithTimeout(r.Context(), g.callTimeout())
		defer cancel()
		out, err = g.dispatchManagedModel(r.WithContext(callCtx), call, dispatch, actor)
	case hold && errors.Is(err, errModelPending):
		out, err = g.holdPendingModel(r, call)
	}
	if err != nil {
		if canceledRequest(r.Context(), err) {
			return
		}
		var fault *apiError
		if !errors.As(err, &fault) {
			log.Printf("gateway: model operation failed (%T)", err)
			fault = errInternal
		}
		writeError(w, fault)
		return
	}
	writeReply(w, out)
}

func pendingModelReply(requestID string) reply {
	return respond(http.StatusAccepted, map[string]any{"request_id": requestID, "status": "pending", "retry_after_seconds": 1})
}

// callTimeout is GATEWAY_MODEL_CALL_TIMEOUT (D6).
func (g *Gateway) callTimeout() time.Duration {
	if g.modelCallTimeout <= 0 {
		return defaultModelCallTimeout
	}
	return g.modelCallTimeout
}

// dispatchHeld runs the dispatch detached from this request, so it survives the
// 202 and the retries that follow, and holds the response for up to 25 seconds.
func (g *Gateway) dispatchHeld(r *http.Request, call modelCall, dispatch *modelDispatch, actor principal) (reply, error) {
	base := g.runCtx
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithTimeout(base, g.callTimeout()+modelSettleSlack)
	type result struct {
		out reply
		err error
	}
	done := make(chan result, 1)
	detached := r.Clone(ctx)
	go func() {
		defer cancel()
		out, err := g.dispatchManagedModel(detached, call, dispatch, actor)
		done <- result{out, err}
	}()
	timer := time.NewTimer(modelWaitHold)
	defer timer.Stop()
	select {
	case res := <-done:
		return res.out, res.err
	case <-timer.C:
		return pendingModelReply(call.RequestID), nil
	case <-r.Context().Done():
		return reply{}, r.Context().Err()
	}
}

// holdPendingModel serves a retry of a request that is still running, here or
// on another instance. It waits for the receipt to leave pending, then answers
// from the receipt like any retry; it never starts another dispatch.
func (g *Gateway) holdPendingModel(r *http.Request, call modelCall) (reply, error) {
	attemptID := r.PathValue("attempt_id")
	sub := g.sessions.Notifier().Subscribe(modelKey(attemptID, call.RequestID), "")
	defer sub.Close()
	timer := time.NewTimer(modelWaitHold)
	defer timer.Stop()
	tick := time.NewTicker(modelPollInterval)
	defer tick.Stop()
	for {
		var status string
		err := g.db.QueryRowContext(r.Context(), `SELECT status FROM gateway_model_calls WHERE attempt_id=$1 AND request_id=$2`,
			attemptID, call.RequestID).Scan(&status)
		if err == nil && status != modelPending && status != modelReserved {
			return g.replayModel(r, call)
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return reply{}, err
		}
		select {
		case <-sub.Ready():
			sub.Take()
		case <-tick.C:
		case <-timer.C:
			return pendingModelReply(call.RequestID), nil
		case <-r.Context().Done():
			return reply{}, r.Context().Err()
		}
	}
}

// replayModel answers a retry from the stored receipt.
func (g *Gateway) replayModel(r *http.Request, call modelCall) (reply, error) {
	var dispatch *modelDispatch
	out, err := g.execute(r, gateNode, "model.request", func(op *operation) (reply, error) {
		var out reply
		var err error
		out, dispatch, err = op.prepareModel(call)
		return out, err
	})
	if err == nil && dispatch != nil {
		// The receipt vanished; do not dispatch from a replay.
		return reply{}, errModelPending
	}
	return out, err
}

func (g *Gateway) dispatchManagedModel(r *http.Request, call modelCall, dispatch *modelDispatch, actor principal) (reply, error) {
	if dispatch.deadline != nil {
		ctx, cancel := context.WithDeadline(r.Context(), *dispatch.deadline)
		defer cancel()
		r = r.WithContext(ctx)
	}
	for {
		out, retry, err := g.dispatchModelRoute(r, call, dispatch, actor)
		if err != nil || !retry || dispatch.fallback == nil || r.Context().Err() != nil ||
			dispatch.key.Sequence >= maxModelRouteAttempts {
			return out, err
		}
		keys := dispatch.fallback.nextKeys(routeGateway, dispatch.key.RouteKey)
		if len(keys) == 0 {
			return out, nil
		}
		next := modelRouteAttempt{RequestID: call.RequestID, Sequence: dispatch.key.Sequence + 1, RouteKey: keys[0]}
		_, err = g.execute(r, gateNode, "model.request", func(op *operation) (reply, error) {
			a, t, err := op.modelAttempt(call.Version, call.RequestID, routeGateway)
			if err != nil {
				return reply{}, err
			}
			deadline, err := op.nextModelDeadline(a, next, dispatch.fallback)
			if err != nil {
				return reply{}, err
			}
			dispatch, err = op.prepareGatewayRoute(a, t, next, dispatch.payload, dispatch.hash, dispatch.fallback, deadline)
			return reply{}, err
		})
		if r.Context().Err() != nil {
			return out, nil
		}
		if err != nil {
			return reply{}, err
		}
	}
}

func (g *Gateway) dispatchModelRoute(r *http.Request, call modelCall, dispatch *modelDispatch, actor principal) (reply, bool, error) {
	var token string
	var dispatchBefore time.Time
	var coolingDown bool
	_, startErr := g.execute(r, gateNode, "model.start", func(op *operation) (reply, error) {
		a, t, err := op.modelAttempt(call.Version, call.RequestID, routeGateway)
		if err != nil {
			return reply{}, err
		}
		if err := op.runningAttempt(a, t); err != nil {
			return reply{}, err
		}
		var entry modelLedgerEntry
		entry, token, err = op.startRoutedModel(a, t, dispatch.key, tokenHash(string(dispatch.body)))
		if err == nil && token != "" && dispatch.providerKind == providerManager {
			err = op.row(`SELECT manager_revision FROM gateway_providers WHERE id=$1`, dispatch.providerID).
				Scan(&dispatch.managerRevision)
		}
		dispatchBefore = a.ExpiresAt
		if err == nil && entry.State == ledgerReleased {
			coolingDown = entry.Reason == modelmeter.RouteCoolingDown
			if !coolingDown {
				return reply{}, errStale
			}
			op.event.Outcome, op.taskEvent.reason = entry.Outcome, entry.Reason
		}
		return reply{}, err
	})
	if startErr == nil && token == "" {
		if coolingDown {
			return respond(errModelProvider.status, map[string]*apiError{"error": errModelProvider}), true, nil
		}
		return reply{}, false, errModelPending
	}

	started := time.Now()
	observation := modelObservation{Status: modelNotSent}
	var response json.RawMessage
	if startErr == nil && r.Context().Err() == nil && time.Now().Before(dispatchBefore) {
		response, observation = g.invokeModel(r.Context(), dispatch)
	}
	elapsed := time.Since(started).Milliseconds()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer cancel()
	var retry bool
	out, err := g.execute(r.Clone(ctx), "", "model.result", func(op *operation) (reply, error) {
		// Evidence belongs to the original dispatch even if access was revoked
		// or the task was cancelled while the provider was running.
		op.actor = actor
		op.event.Actor = &actor.Actor
		op.event.NodeID, op.event.CredentialID = actor.nodeID, actor.credentialID
		a, t, err := op.modelAttempt(call.Version, call.RequestID, routeGateway)
		if err != nil {
			return reply{}, err
		}
		policyErr := op.checkAttemptPolicy(a, t)
		if policyErr != nil {
			response = nil
		}
		entry, err := op.reconcileRoutedModel(a, t, dispatch.key, observation, response, token, true)
		if err != nil {
			return reply{}, err
		}
		if err := op.gateway.sessions.Notifier().Notify(op.ctx, op.tx,
			Notification{Key: modelKey(a.ID, call.RequestID), Reason: WakeWork}); err != nil {
			return reply{}, err
		}
		op.event.Outcome, retry = entry.Outcome, entry.State == ledgerReleased && fallbackReason(entry.Reason) && policyErr == nil
		op.taskEvent.durationMS = &elapsed
		if policyErr == nil && fallbackReason(entry.Reason) {
			op.taskEvent.reason = entry.Reason
		} else if observation.Status == modelUnknown && policyErr == nil {
			op.taskEvent.reason = modelUnknown
		}
		if policyErr != nil {
			var fault *apiError
			if !errors.As(policyErr, &fault) {
				return reply{}, policyErr
			}
			return respond(fault.status, map[string]*apiError{"error": fault}), nil
		}
		if observation.Status != modelSucceeded {
			if t.workbench && confirmedWorkbenchModelNotSent(entry) {
				return respond(errWorkbenchModelNotSent.status, map[string]*apiError{"error": errWorkbenchModelNotSent}), nil
			}
			return respond(errModelProvider.status, map[string]*apiError{"error": errModelProvider}), nil
		}
		return respond(200, response), nil
	})
	if startErr != nil {
		return reply{}, false, startErr
	}
	return out, retry, err
}

func (op *operation) prepareModel(call modelCall) (reply, *modelDispatch, error) {
	a, t, err := op.modelAttempt(call.Version, call.RequestID, routeGateway)
	if err != nil {
		return reply{}, nil, err
	}
	if err := op.checkAttemptPolicy(a, t); err != nil {
		return reply{}, nil, err
	}
	input, err := canonicalJSON(call.Request)
	if err != nil {
		return reply{}, nil, err
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(input, &payload); err != nil || payload == nil {
		return reply{}, nil, invalid("Expected a Chat Completions request object")
	}
	if err := validateChatRequest(payload); err != nil {
		return reply{}, nil, err
	}
	hash := jsonHash(input)
	receipt, err := op.modelReceipt(a.ID, call.RequestID)
	if err == nil {
		if !bytes.Equal(hash, receipt.hash) {
			return reply{}, nil, errConflict
		}
		switch receipt.status {
		case modelSucceeded:
			if len(receipt.response) == 0 {
				return reply{}, nil, errModelProvider
			}
			return respond(200, receipt.response), nil, nil
		case modelFailed:
			if t.workbench {
				notSent, err := op.workbenchModelRequestNotSent(a.ID, call.RequestID)
				if err != nil {
					return reply{}, nil, err
				}
				if notSent {
					return reply{}, nil, errWorkbenchModelNotSent
				}
			}
			return reply{}, nil, errModelProvider
		case modelUnknown:
			return reply{}, nil, errModelProvider
		default:
			return reply{}, nil, errModelPending
		}
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return reply{}, nil, err
	}
	ref, err := op.attemptProviderModel(a.ID)
	if err != nil {
		return reply{}, nil, err
	}
	fallback, err := op.attemptFallback(ref, a)
	if err != nil {
		return reply{}, nil, err
	}
	key := primaryRouteAttempt(call.RequestID)
	var deadline *time.Time
	if fallback != nil && len(fallback.nextKeys(routeGateway, key.RouteKey)) != 0 &&
		modelmeter.SupportsProfile(fallback.Profile, modelmeter.FallbackProfile(payload)) {
		deadline, err = op.nextModelDeadline(a, key, fallback)
		if err != nil {
			return reply{}, nil, err
		}
	} else {
		fallback = nil
	}
	dispatch, err := op.prepareGatewayRoute(a, t, key, payload, hash, fallback, deadline)
	return reply{}, dispatch, err
}

func (op *operation) prepareGatewayRoute(a attemptState, t taskState, key modelRouteAttempt, payload map[string]json.RawMessage,
	hash []byte, fallback *modelFallback, deadline *time.Time) (*modelDispatch, error) {
	if err := op.checkAttemptPolicy(a, t); err != nil {
		return nil, err
	}
	ref, err := op.attemptProviderModel(a.ID)
	if err != nil {
		return nil, err
	}
	dispatch := modelDispatch{key: key, fallback: fallback, deadline: deadline, payload: payload, hash: hash,
		attemptID: a.ID, providerID: ref.ProviderID}
	var model, credentialID, credentialScope string
	var encrypted []byte
	if key.RouteKey == primaryModelRoute {
		var providerID, kind, mode string
		if err := op.row(`SELECT p.endpoint,m.model_id,p.credential,p.id,p.kind,p.connection_mode
			FROM gateway_provider_models m
			JOIN gateway_providers p ON p.id=m.provider_id
			WHERE m.provider_id=$1 AND m.model_id=$2 AND m.enabled AND m.present AND m.version=$3
				AND p.enabled AND 'gateway'=ANY(m.routes)`,
			ref.ProviderID, ref.ModelID, a.ModelVersion).Scan(&dispatch.endpoint, &model, &encrypted, &providerID, &kind, &mode); err != nil {
			return nil, missing(err)
		}
		credentialID, credentialScope = providerID, providerCredentialScope
		dispatch.providerID, dispatch.providerKind = providerID, kind
		dispatch.providerOutbound = mode == providerOutbound
		if kind == providerOpenAI {
			dispatch.endpoint += "/chat/completions"
		}
	} else {
		target := fallback.target(routeGateway, key.RouteKey)
		if target == nil {
			return nil, errPolicy
		}
		dispatch.endpoint, model, encrypted = target.Endpoint, target.Model, target.EncryptedCredential
		credentialID, credentialScope = fallbackCredentialID(ref.ModelID, key.RouteKey), ref.ProviderID
	}
	if !dispatch.providerOutbound {
		dispatch.credential, err = op.gateway.openCredential(credentialScope, credentialID, encrypted)
		if err != nil {
			return nil, err
		}
	}
	maxOutput, bounded := modelmeter.BoundedChat(payload)
	entry, created, err := op.reserveManagedModel(a, t, dispatch.key, modelReservationOptions{
		ref: ref, requestHash: hash, requestedOutput: maxOutput, unbounded: !bounded, routeDeadline: deadline,
	})
	if err != nil {
		return nil, err
	}
	if !created {
		return nil, errModelPending
	}
	wire := maps.Clone(payload)
	wire["model"], _ = json.Marshal(model)
	if deadline != nil {
		wire["stream"], wire["store"] = json.RawMessage("false"), json.RawMessage("false")
	}
	if entry.Price != nil {
		entry.Price.Limits.Apply(wire)
	}
	dispatch.body, _ = json.Marshal(wire)
	op.taskEvent.reason = "reserved"
	return &dispatch, nil
}

func validateChatRequest(payload map[string]json.RawMessage) error {
	var messages []json.RawMessage
	if err := json.Unmarshal(payload["messages"], &messages); err != nil || len(messages) == 0 {
		return invalid("Chat Completions messages are required")
	}
	for _, field := range []string{"stream", "store"} {
		if raw := payload[field]; raw != nil && !bytes.Equal(raw, []byte("false")) {
			return invalid("Model requests must be non-streaming and cannot request provider storage")
		}
	}
	if raw := payload["n"]; raw != nil && !bytes.Equal(raw, []byte("1")) {
		return invalid("Model requests can ask for one completion")
	}
	if raw := payload["tools"]; raw != nil {
		var tools []struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(raw, &tools); err != nil {
			return invalid("Invalid model tools")
		}
		for _, tool := range tools {
			if tool.Type != "function" {
				return invalid("Model tools must be function declarations")
			}
		}
	}
	return nil
}

func (g *Gateway) invokeModel(ctx context.Context, dispatch *modelDispatch) (json.RawMessage, modelObservation) {
	// One deadline for every route (D6); the HTTP client's own timeout equals it.
	ctx, cancel := context.WithTimeout(ctx, g.callTimeout())
	defer cancel()
	if dispatch.providerOutbound {
		return g.invokeOutboundModel(ctx, dispatch)
	}
	if dispatch.providerKind == providerManager {
		manager := runtime.NewMCPModelProvider(dispatch.endpoint, dispatch.credential, g.modelHTTP)
		body, err := manager.Chat(ctx, dispatch.providerID, dispatch.managerRevision, dispatch.body)
		if err != nil {
			return nil, modelObservation{Status: modelUnknown}
		}
		return observeModelResponse(body, dispatch.credential, http.StatusOK)
	}
	resp, fault := modelmeter.PostProvider(ctx, g.modelHTTP, dispatch.endpoint, dispatch.credential, dispatch.body)
	if fault != "" {
		if modelmeter.BeforeSend(fault) {
			observation := modelObservation{Status: modelNotSent}
			if fault == modelmeter.ProviderConnectFailed {
				observation.Failure = fault
			}
			return nil, observation
		}
		return nil, modelObservation{Status: modelUnknown}
	}
	defer resp.Body.Close()
	const limit = 2 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, modelObservation{Status: modelUnknown}
	}
	if len(body) > limit {
		return nil, modelObservation{Status: modelFailed}
	}
	return observeModelResponse(body, dispatch.credential, resp.StatusCode)
}

func observeModelResponse(body []byte, credential string, status int) (json.RawMessage, modelObservation) {
	body = bytes.TrimSpace(body)
	if len(body) == 0 || body[0] != '{' || !json.Valid(body) {
		return nil, modelObservation{Status: modelFailed}
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil || credential != "" && echoesCredential(value, credential) {
		return nil, modelObservation{Status: modelFailed}
	}
	usage := modelmeter.ChatUsage(body)
	if status != http.StatusOK {
		return nil, modelObservation{Status: modelFailed, Usage: usage}
	}
	return body, modelObservation{Status: modelSucceeded, Usage: usage}
}

func echoesCredential(value any, secret string) bool {
	switch v := value.(type) {
	case string:
		return v == secret || strings.Contains(v, "Bearer "+secret) ||
			(len(secret) >= 16 && strings.Contains(v, secret))
	case []any:
		for _, item := range v {
			if echoesCredential(item, secret) {
				return true
			}
		}
	case map[string]any:
		for key, item := range v {
			if echoesCredential(key, secret) || echoesCredential(item, secret) {
				return true
			}
		}
	}
	return false
}
