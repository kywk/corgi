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
	"net/url"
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

type Model struct {
	ID                   string             `json:"id"`
	ProjectID            string             `json:"project_id"`
	Name                 string             `json:"name"`
	Endpoint             string             `json:"endpoint"`
	Model                string             `json:"model"`
	Enabled              bool               `json:"enabled"`
	CredentialConfigured bool               `json:"credential_configured"`
	Version              int64              `json:"version"`
	Routes               []string           `json:"routes"`
	Fallback             *modelFallbackInfo `json:"fallback,omitempty"`
	ProviderModel        *ProviderModelRef  `json:"provider_model,omitempty"`
}

const modelFields = `id,project_id,name,endpoint,model,enabled,` + modelCredentialConfigured + `,version,routes,` +
	currentModelFallback + `,provider_id,provider_model_id`

const modelCredentialConfigured = `COALESCE((SELECT p.credential IS NOT NULL FROM gateway_workbench_providers p
	WHERE p.id=gateway_models.provider_id),credential IS NOT NULL)`

func scanModel(row scanner) (Model, error) {
	var m Model
	var raw []byte
	var providerID, providerModelID *string
	err := row.Scan(&m.ID, &m.ProjectID, &m.Name, &m.Endpoint, &m.Model, &m.Enabled,
		&m.CredentialConfigured, &m.Version, pq.Array(&m.Routes), &raw, &providerID, &providerModelID)
	if providerID != nil && providerModelID != nil {
		m.ProviderModel = &ProviderModelRef{ProviderID: *providerID, ModelID: *providerModelID}
	}
	if err == nil && raw != nil {
		err = json.Unmarshal(raw, &m.Fallback)
	}
	return m, missing(err)
}

func listModels(op *operation) (reply, error) {
	p, err := op.managedProject()
	if err != nil {
		return reply{}, err
	}
	rows, err := op.rows("SELECT "+modelFields+" FROM gateway_models WHERE project_id=$1 ORDER BY id", p.ID)
	if err != nil {
		return reply{}, err
	}
	models, err := collect(rows, scanModel)
	return respond(200, map[string][]Model{"models": models}), err
}

func putModel(op *operation) (reply, error) {
	p, err := op.managedProject()
	if err != nil {
		return reply{}, err
	}
	id := op.request.PathValue("model_id")
	var body struct {
		Name          string            `json:"name"`
		Endpoint      json.RawMessage   `json:"endpoint"`
		Model         json.RawMessage   `json:"model"`
		Enabled       *bool             `json:"enabled"`
		Credential    json.RawMessage   `json:"credential"`
		Routes        json.RawMessage   `json:"routes"`
		Fallback      json.RawMessage   `json:"fallback"`
		ProviderModel *ProviderModelRef `json:"provider_model"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if !validID(id) || !validLabel(body.Name, 256) || body.Enabled == nil {
		return reply{}, invalid("Invalid model id, name or enabled state")
	}
	if body.ProviderModel != nil {
		if err := op.authorizeProviderAction(providerSettingsWrite, ""); err != nil {
			return reply{}, err
		}
		if body.Endpoint != nil || body.Model != nil || body.Credential != nil || body.Routes != nil || body.Fallback != nil {
			return reply{}, invalid("provider_model supplies the gateway endpoint, credential and model")
		}
		return op.putProviderBackedModel(p.ID, id, body.Name, *body.Enabled, *body.ProviderModel)
	}
	routes, err := op.modelRoutesForPut(p.ID, id, body.Routes)
	if err != nil {
		return reply{}, err
	}
	gatewayRoute := slices.Contains(routes, routeGateway)
	var endpoint, providerModel string
	var credential *string
	if gatewayRoute {
		if json.Unmarshal(body.Endpoint, &endpoint) != nil || json.Unmarshal(body.Model, &providerModel) != nil {
			return reply{}, invalid("Invalid model endpoint or provider model")
		}
		u, err := url.Parse(endpoint)
		if err != nil || !validLabel(providerModel, 256) || len(endpoint) > 2048 ||
			u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || u.ForceQuery ||
			(u.Scheme != "https" && u.Scheme != "http") {
			return reply{}, invalid("Invalid model endpoint or provider model")
		}
		if body.Credential != nil && json.Unmarshal(body.Credential, &credential) != nil {
			return reply{}, invalid("Invalid model credential")
		}
	} else {
		for _, input := range []json.RawMessage{body.Endpoint, body.Model, body.Credential} {
			if input != nil && !bytes.Equal(input, []byte(`""`)) {
				return reply{}, invalid("Gateway model settings require the gateway route")
			}
		}
	}
	var encrypted any
	replaceCredential := credential != nil || !gatewayRoute
	if credential != nil && *credential != "" {
		if len(*credential) > 8192 || strings.ContainsAny(*credential, " \t\r\n\x00") {
			return reply{}, invalid("Invalid model credential")
		}
		encrypted, err = op.gateway.sealCredential(p.ID, id, *credential)
		if err != nil {
			return reply{}, err
		}
	}
	fallback, err := op.fallbackForPut(p.ID, id, endpoint, providerModel, routes, replaceCredential, body.Fallback)
	if err != nil {
		return reply{}, err
	}
	createOnly := op.request.Header.Get("If-None-Match") == "*"
	m, err := scanModel(op.row(`INSERT INTO gateway_models (id,project_id,name,endpoint,model,enabled,credential,version,routes,fallback,fallback_version)
	VALUES ($1,$2,$3,$4,$5,$6,$7,1,$10,$11,CASE WHEN $11::jsonb IS NULL THEN 0 ELSE 1 END)
	ON CONFLICT (project_id,id) DO UPDATE SET
			name=excluded.name,endpoint=excluded.endpoint,model=excluded.model,enabled=excluded.enabled,
			credential=CASE WHEN $8 THEN excluded.credential ELSE gateway_models.credential END,
			version=gateway_models.version+1,routes=excluded.routes,fallback=excluded.fallback,
			fallback_version=CASE WHEN excluded.fallback IS NULL THEN 0 ELSE gateway_models.version+1 END
		WHERE NOT $9 AND gateway_models.provider_id IS NULL RETURNING `+modelFields,
		id, p.ID, body.Name, endpoint, providerModel, *body.Enabled, encrypted, replaceCredential, createOnly, pq.Array(routes), fallback))
	if createOnly && err == errNotFound {
		return reply{}, errAlreadyExists
	}
	if err == errNotFound {
		return reply{}, errVersion
	}
	if err != nil {
		return reply{}, err
	}
	if _, err := op.exec("DELETE FROM gateway_model_circuits WHERE project_id=$1 AND model_id=$2", p.ID, id); err != nil {
		return reply{}, err
	}
	return respond(200, m), op.expire()
}

func (op *operation) modelRoutesForPut(projectID, id string, input json.RawMessage) ([]string, error) {
	var routes []string
	if input == nil {
		err := op.row("SELECT routes FROM gateway_models WHERE project_id=$1 AND id=$2", projectID, id).
			Scan(pq.Array(&routes))
		if errors.Is(err, sql.ErrNoRows) {
			return []string{routeGateway}, nil
		}
		return routes, err
	}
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
	version    int64
	routes     []string
	enabled    bool
	credential bool
}

func (m schedulingModel) readyOn(route string) bool {
	return m.enabled && slices.Contains(m.routes, route) && (route != routeGateway || m.credential)
}

func (op *operation) schedulingModels(p Project) (map[string]schedulingModel, error) {
	rows, err := op.rows(`SELECT id,version,routes,enabled,`+modelCredentialConfigured+` FROM gateway_models
		WHERE project_id=$1 AND id=ANY($2)`, p.ID, pq.Array(p.Policy.ModelIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	models := make(map[string]schedulingModel)
	for rows.Next() {
		var id string
		var m schedulingModel
		if err := rows.Scan(&id, &m.version, pq.Array(&m.routes), &m.enabled, &m.credential); err != nil {
			return nil, err
		}
		models[id] = m
	}
	return models, rows.Err()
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
}

func (g *Gateway) handleModel(w http.ResponseWriter, r *http.Request) {
	var call modelCall
	var dispatch *modelDispatch
	var actor principal
	out, err := g.execute(r, roleNode, "model.request", func(op *operation) (reply, error) {
		if err := decode(r, &call, false); err != nil {
			return reply{}, err
		}
		var out reply
		var err error
		out, dispatch, err = op.prepareModel(call)
		actor = op.actor
		return out, err
	})
	if err == nil && dispatch != nil {
		out, err = g.dispatchManagedModel(r, call, dispatch, actor)
	}
	if err != nil {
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
		_, err = g.execute(r, roleNode, "model.request", func(op *operation) (reply, error) {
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
	_, startErr := g.execute(r, roleNode, "model.start", func(op *operation) (reply, error) {
		a, t, err := op.modelAttempt(call.Version, call.RequestID, routeGateway)
		if err != nil {
			return reply{}, err
		}
		if dispatch.providerID != "" {
			// expire has rechecked the binding under the dispatch transaction's lock.
			if err := op.runningAttempt(a, t); err != nil {
				return reply{}, err
			}
		}
		var entry modelLedgerEntry
		entry, token, err = op.startRoutedModel(a, t, dispatch.key, tokenHash(string(dispatch.body)))
		if err == nil && token != "" && dispatch.providerKind == providerManager {
			err = op.row(`SELECT manager_revision FROM gateway_workbench_providers WHERE id=$1`, dispatch.providerID).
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
				entry, err := op.modelLedger(a.ID, primaryRouteAttempt(call.RequestID))
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return reply{}, nil, err
				}
				if confirmedWorkbenchModelNotSent(entry) {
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
	fallback, err := op.attemptFallback(a, t)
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
	dispatch := modelDispatch{key: key, fallback: fallback, deadline: deadline, payload: payload, hash: hash}
	var model string
	var encrypted []byte
	credentialID := t.ModelID
	credentialScope := t.ProjectID
	if key.RouteKey == primaryModelRoute {
		var providerID, kind string
		if err := op.row(`SELECT COALESCE(p.endpoint,m.endpoint),m.model,COALESCE(p.credential,m.credential),
			COALESCE(p.id,''),COALESCE(p.kind,'') FROM gateway_models m
			LEFT JOIN gateway_workbench_providers p ON p.id=m.provider_id
			WHERE m.project_id=$1 AND m.id=$2 AND m.enabled AND m.version=$3`,
			t.ProjectID, t.ModelID, a.ModelVersion).Scan(&dispatch.endpoint, &model, &encrypted, &providerID, &kind); err != nil {
			return nil, missing(err)
		}
		if providerID != "" {
			credentialID, credentialScope = providerID, providerCredentialScope
			dispatch.providerID, dispatch.providerKind = providerID, kind
			if kind == providerOpenAI {
				dispatch.endpoint += "/chat/completions"
			}
		}
	} else {
		target := fallback.target(routeGateway, key.RouteKey)
		if target == nil {
			return nil, errPolicy
		}
		dispatch.endpoint, model, encrypted = target.Endpoint, target.Model, target.EncryptedCredential
		credentialID = fallbackCredentialID(t.ModelID, key.RouteKey)
	}
	var err error
	dispatch.credential, err = op.gateway.openCredential(credentialScope, credentialID, encrypted)
	if err != nil {
		return nil, err
	}
	maxOutput, bounded := modelmeter.BoundedChat(payload)
	entry, created, err := op.reserveManagedModel(a, t, dispatch.key, modelReservationOptions{
		requestHash: hash, requestedOutput: maxOutput, unbounded: !bounded, routeDeadline: deadline,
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
	if err := decoder.Decode(&value); err != nil || echoesCredential(value, credential) {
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
