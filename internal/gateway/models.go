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
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/lib/pq"
	"github.com/whippet/corgi/internal/modelmeter"
)

const (
	routeGateway    = "gateway"
	routeNodeDirect = "node_direct"
	routeNone       = "none"
	routeExternal   = "external"
)

type Model struct {
	ID                   string   `json:"id"`
	ProjectID            string   `json:"project_id"`
	Name                 string   `json:"name"`
	Endpoint             string   `json:"endpoint"`
	Model                string   `json:"model"`
	Enabled              bool     `json:"enabled"`
	CredentialConfigured bool     `json:"credential_configured"`
	Version              int64    `json:"version"`
	Routes               []string `json:"routes"`
}

const modelFields = `id,project_id,name,endpoint,model,enabled,credential IS NOT NULL,version,routes`

func scanModel(row scanner) (Model, error) {
	var m Model
	err := row.Scan(&m.ID, &m.ProjectID, &m.Name, &m.Endpoint, &m.Model, &m.Enabled,
		&m.CredentialConfigured, &m.Version, pq.Array(&m.Routes))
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
		Name       string          `json:"name"`
		Endpoint   json.RawMessage `json:"endpoint"`
		Model      json.RawMessage `json:"model"`
		Enabled    *bool           `json:"enabled"`
		Credential json.RawMessage `json:"credential"`
		Routes     json.RawMessage `json:"routes"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if !validID(id) || !validLabel(body.Name, 256) || body.Enabled == nil {
		return reply{}, invalid("Invalid model id, name or enabled state")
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
	createOnly := op.request.Header.Get("If-None-Match") == "*"
	m, err := scanModel(op.row(`INSERT INTO gateway_models (id,project_id,name,endpoint,model,enabled,credential,version,routes)
	VALUES ($1,$2,$3,$4,$5,$6,$7,1,$10) ON CONFLICT (project_id,id) DO UPDATE SET
			name=excluded.name,endpoint=excluded.endpoint,model=excluded.model,enabled=excluded.enabled,
			credential=CASE WHEN $8 THEN excluded.credential ELSE gateway_models.credential END,
			version=gateway_models.version+1,routes=excluded.routes
		WHERE NOT $9 RETURNING `+modelFields,
		id, p.ID, body.Name, endpoint, providerModel, *body.Enabled, encrypted, replaceCredential, createOnly, pq.Array(routes)))
	if createOnly && err == errNotFound {
		return reply{}, errAlreadyExists
	}
	if err != nil {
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
	rows, err := op.rows(`SELECT id,version,routes,enabled,credential IS NOT NULL FROM gateway_models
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
	endpoint   string
	credential string
	body       []byte
	key        modelRouteAttempt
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
	var token string
	var dispatchBefore time.Time
	_, startErr := g.execute(r, roleNode, "model.start", func(op *operation) (reply, error) {
		a, t, err := op.modelAttempt(call.Version, call.RequestID, routeGateway)
		if err != nil {
			return reply{}, err
		}
		var entry modelLedgerEntry
		entry, token, err = op.startManagedModel(a, t, dispatch.key, tokenHash(string(dispatch.body)))
		dispatchBefore = a.ExpiresAt
		if err == nil && entry.State == ledgerReleased {
			err = errStale
		}
		return reply{}, err
	})
	if startErr == nil && token == "" {
		return reply{}, errModelPending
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
		entry, err := op.reconcileManagedModel(a.ID, dispatch.key, observation, response, token, true)
		if err != nil {
			return reply{}, err
		}
		op.event.Outcome = entry.Outcome
		op.taskEvent.durationMS = &elapsed
		if observation.Status == modelUnknown {
			op.taskEvent.reason = modelUnknown
		}
		if policyErr != nil {
			fault := policyErr.(*apiError)
			return respond(fault.status, map[string]*apiError{"error": fault}), nil
		}
		if observation.Status != modelSucceeded {
			return respond(errModelProvider.status, map[string]*apiError{"error": errModelProvider}), nil
		}
		return respond(200, response), nil
	})
	if startErr != nil {
		return reply{}, startErr
	}
	return out, err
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
		case modelFailed, modelUnknown:
			return reply{}, nil, errModelProvider
		default:
			return reply{}, nil, errModelPending
		}
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return reply{}, nil, err
	}
	var dispatch modelDispatch
	var model string
	var encrypted []byte
	if err := op.row(`SELECT endpoint,model,credential FROM gateway_models
		WHERE project_id=$1 AND id=$2 AND enabled AND version=$3`,
		t.ProjectID, t.ModelID, a.ModelVersion).Scan(&dispatch.endpoint, &model, &encrypted); err != nil {
		return reply{}, nil, missing(err)
	}
	dispatch.credential, err = op.gateway.openCredential(t.ProjectID, t.ModelID, encrypted)
	if err != nil {
		return reply{}, nil, err
	}
	maxOutput, bounded := modelmeter.BoundedChat(payload)
	dispatch.key = primaryRouteAttempt(call.RequestID)
	entry, _, err := op.reserveManagedModel(a, t, dispatch.key, modelReservationOptions{
		requestHash: hash, requestedOutput: maxOutput, unbounded: !bounded,
	})
	if err != nil {
		return reply{}, nil, err
	}
	payload["model"], _ = json.Marshal(model)
	if entry.Price != nil {
		entry.Price.Limits.Apply(payload)
	}
	dispatch.body, _ = json.Marshal(payload)
	op.taskEvent.reason = "reserved"
	return reply{}, &dispatch, nil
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
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, dispatch.endpoint, bytes.NewReader(dispatch.body))
	if err != nil || ctx.Err() != nil {
		return nil, modelObservation{Status: modelNotSent}
	}
	r.GetBody = nil
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+dispatch.credential)
	resp, err := g.modelHTTP.Do(r)
	if err != nil {
		return nil, modelObservation{Status: modelUnknown}
	}
	defer resp.Body.Close()
	const limit = 2 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, modelObservation{Status: modelUnknown}
	}
	body = bytes.TrimSpace(body)
	if len(body) == 0 || len(body) > limit || body[0] != '{' || !json.Valid(body) {
		return nil, modelObservation{Status: modelFailed}
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil || echoesCredential(value, dispatch.credential) {
		return nil, modelObservation{Status: modelFailed}
	}
	usage := modelmeter.ChatUsage(body)
	if resp.StatusCode != http.StatusOK {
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
