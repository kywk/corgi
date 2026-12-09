package runtime

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/whippet/corgi/internal/modelmeter"
)

// DirectModelBinding is the deployment configuration for one Project model.
type DirectModelBinding struct {
	Endpoint      string `json:"endpoint"`
	Model         string `json:"model"`
	CredentialEnv string `json:"credential_env"`
}

// DirectModelConfig adds node-owned backups keyed by administrator-approved route keys.
type DirectModelConfig struct {
	DirectModelBinding
	Fallbacks map[string]DirectModelBinding `json:"fallbacks,omitempty"`
}

// DirectModels holds the usable local bindings. Credentials are loaded once
// from the node environment and sent only to the bound provider.
type DirectModels struct {
	projects map[ProjectKey]map[string]directModel
	client   http.Client
}

type directModel struct {
	primary   directProvider
	fallbacks map[string]directProvider
}

type directProvider struct {
	endpoint   string
	model      string
	credential string
}

// NewDirectModels loads configured bindings. Incomplete bindings stay unready.
func NewDirectModels(projects map[ProjectKey]map[string]DirectModelBinding) (*DirectModels, error) {
	configs := make(map[ProjectKey]map[string]DirectModelConfig, len(projects))
	for id, models := range projects {
		configs[id] = make(map[string]DirectModelConfig, len(models))
		for modelID, binding := range models {
			configs[id][modelID] = DirectModelConfig{DirectModelBinding: binding}
		}
	}
	return NewConfiguredDirectModels(configs)
}

// NewConfiguredDirectModels loads the primary and optional backups for each
// Project and model. Only the primary determines v1 readiness.
func NewConfiguredDirectModels(projects map[ProjectKey]map[string]DirectModelConfig) (*DirectModels, error) {
	models := &DirectModels{projects: make(map[ProjectKey]map[string]directModel), client: noRedirectClient(nil)}
	nodeToken := os.Getenv("GATEWAY_NODE_TOKEN")
	for project, bindings := range projects {
		if !identifier.MatchString(project.ProjectID) || !identifier.MatchString(project.WorkspaceID) {
			return nil, errors.New("invalid direct model Project ID")
		}
		ready := make(map[string]directModel)
		for modelID, binding := range bindings {
			if !identifier.MatchString(modelID) {
				return nil, errors.New("invalid direct model ID")
			}
			primary, ok := loadDirectProvider(binding.DirectModelBinding, nodeToken)
			if !ok {
				continue
			}
			model := directModel{primary: primary, fallbacks: make(map[string]directProvider)}
			seen := map[string]bool{primary.endpoint: true}
			if len(binding.Fallbacks) > modelmeter.MaxRouteAttempts-1 {
				return nil, errors.New("too many direct model fallback bindings")
			}
			for key, candidate := range binding.Fallbacks {
				if !identifier.MatchString(key) || key == modelmeter.PrimaryRoute || seen[candidate.Endpoint] {
					return nil, errors.New("invalid or duplicate direct model fallback binding")
				}
				seen[candidate.Endpoint] = true
				if provider, ok := loadDirectProvider(candidate, nodeToken); ok {
					model.fallbacks[key] = provider
				}
			}
			ready[modelID] = model
		}
		if len(ready) != 0 {
			models.projects[project] = ready
		}
	}
	return models, nil
}

func loadDirectProvider(binding DirectModelBinding, nodeToken string) (directProvider, bool) {
	credential := os.Getenv(binding.CredentialEnv)
	if !deploymentURL(binding.Endpoint) || strings.TrimSpace(binding.Model) == "" ||
		credential == "" || credential == nodeToken ||
		strings.IndexFunc(credential, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return directProvider{}, false
	}
	return directProvider{binding.Endpoint, binding.Model, credential}, true
}

// ReadyModels returns the Project-scoped IDs for ManagerConfig.ReadyModels.
func (m *DirectModels) ReadyModels() []ProjectReadyModels {
	ready := make([]ProjectReadyModels, 0, len(m.projects))
	for project, models := range m.projects {
		ids := make([]string, 0, len(models))
		for modelID := range models {
			ids = append(ids, modelID)
		}
		slices.Sort(ids)
		ready = append(ready, ProjectReadyModels{project, ids})
	}
	slices.SortFunc(ready, func(a, b ProjectReadyModels) int {
		return cmp.Or(strings.Compare(a.WorkspaceID, b.WorkspaceID), strings.Compare(a.ProjectID, b.ProjectID))
	})
	return ready
}

const (
	modelReserved  = "reserved"
	modelSucceeded = "succeeded"
	modelFailed    = "failed"
	modelUnknown   = "unknown"
	modelNotSent   = "not_sent"
)

type modelReservation struct {
	RequestID      string             `json:"request_id"`
	Status         string             `json:"status"`
	Dispatch       *bool              `json:"dispatch"`
	DispatchBefore time.Time          `json:"dispatch_before"`
	Accounting     int                `json:"accounting_version"`
	RouteAttempt   int                `json:"route_attempt"`
	LedgerState    string             `json:"ledger_state"`
	Limits         *modelmeter.Limits `json:"limits"`
	DispatchToken  string             `json:"dispatch_token"`
	RouteKey       string             `json:"route_key"`
	RouteDeadline  time.Time          `json:"route_deadline"`
	NextRouteKeys  []string           `json:"next_route_keys"`
	RouteFailure   string             `json:"route_failure"`
}

type modelReceipt struct {
	requestID     string
	sha256        string
	bindingDigest string
	profile       string
	routeKey      string
	routeAttempt  int
	routeDeadline time.Time
	status        string
	routeFailure  string
	accounting    int
	dispatchToken string
	usage         modelmeter.Usage
}

func (r *modelReceipt) reserve(ctx context.Context, client *NodeClient, lease Lease) (modelReservation, error) {
	var reservation modelReservation
	err := client.attempt(ctx, lease, "/model/reserve", struct {
		LeaseVersion int64  `json:"lease_version"`
		RequestID    string `json:"request_id"`
		SHA256       string `json:"request_sha256"`
		RouteAttempt int    `json:"route_attempt,omitempty"`
		RouteKey     string `json:"route_key,omitempty"`
	}{lease.LeaseVersion, r.requestID, r.sha256, r.routeAttempt, r.routeKey}, &reservation, func(req *http.Request) {
		req.Header.Set(modelmeter.BindingHeader, r.bindingDigest)
		if r.profile != "" {
			req.Header.Set(modelmeter.FallbackHeader, r.profile)
		}
	})
	if err != nil {
		return modelReservation{}, err
	}
	if reservation.RequestID != r.requestID || reservation.Dispatch == nil {
		return modelReservation{}, errors.New("invalid Gateway model reservation")
	}
	switch reservation.Accounting {
	case 1:
		if reservation.RouteAttempt == r.sequence() && !*reservation.Dispatch &&
			(reservation.Limits == nil || reservation.Limits.Valid()) && r.acceptsRoute(reservation) {
			switch reservation.LedgerState {
			case "reserved", "started", "pending", "settled", "released":
				r.accounting = 1
				if reservation.RouteKey != "" {
					r.routeKey, r.routeAttempt, r.routeDeadline = reservation.RouteKey, reservation.RouteAttempt, reservation.RouteDeadline
				}
				return reservation, nil
			}
		}
	case 0:
		if r.routeKey != "" || reservation.RouteKey != "" {
			break
		}
		switch reservation.Status {
		case modelReserved:
			if !*reservation.Dispatch || !reservation.DispatchBefore.IsZero() {
				return reservation, nil
			}
		case modelSucceeded, modelFailed, modelUnknown:
			if !*reservation.Dispatch {
				return reservation, nil
			}
		}
	}
	return modelReservation{}, errors.New("invalid Gateway model reservation")
}

func (r *modelReceipt) sequence() int {
	return max(1, r.routeAttempt)
}

func (r *modelReceipt) acceptsRoute(reservation modelReservation) bool {
	if reservation.RouteKey == "" {
		return r.routeKey == "" && reservation.RouteDeadline.IsZero()
	}
	if r.profile == "" || reservation.RouteDeadline.IsZero() ||
		!r.routeDeadline.IsZero() && !reservation.RouteDeadline.Equal(r.routeDeadline) {
		return false
	}
	expected := r.routeKey
	if expected == "" {
		expected = modelmeter.PrimaryRoute
	}
	return reservation.RouteKey == expected
}

func (r *modelReceipt) start(ctx context.Context, client *NodeClient, lease Lease, payload []byte) (modelReservation, error) {
	digest := sha256.Sum256(payload)
	var reservation modelReservation
	err := client.attempt(ctx, lease, "/model/start", struct {
		LeaseVersion int64  `json:"lease_version"`
		RequestID    string `json:"request_id"`
		RouteAttempt int    `json:"route_attempt"`
		SHA256       string `json:"request_sha256"`
		RouteKey     string `json:"route_key,omitempty"`
	}{lease.LeaseVersion, r.requestID, r.sequence(), hex.EncodeToString(digest[:]), r.routeKey}, &reservation)
	if err != nil {
		return modelReservation{}, err
	}
	if reservation.RequestID != r.requestID || reservation.Accounting != 1 || reservation.RouteAttempt != r.sequence() ||
		reservation.RouteKey != r.routeKey || !r.acceptsRoute(reservation) ||
		reservation.Dispatch == nil || (*reservation.Dispatch &&
		(reservation.DispatchBefore.IsZero() || reservation.DispatchToken == "" || reservation.LedgerState != "started" ||
			!r.routeDeadline.IsZero() && reservation.DispatchBefore.After(r.routeDeadline))) {
		return modelReservation{}, errors.New("invalid Gateway model dispatch permit")
	}
	r.dispatchToken = reservation.DispatchToken
	return reservation, nil
}

func (r *modelReceipt) settle(ctx context.Context, client *NodeClient, lease Lease) error {
	var response struct {
		RequestID    string `json:"request_id"`
		Status       string `json:"status"`
		RouteAttempt int    `json:"route_attempt"`
		RouteKey     string `json:"route_key"`
	}
	request := struct {
		LeaseVersion  int64             `json:"lease_version"`
		RequestID     string            `json:"request_id"`
		Status        string            `json:"status"`
		RouteAttempt  int               `json:"route_attempt,omitempty"`
		RouteKey      string            `json:"route_key,omitempty"`
		RouteFailure  string            `json:"route_failure,omitempty"`
		DispatchToken string            `json:"dispatch_token,omitempty"`
		Usage         *modelmeter.Usage `json:"usage,omitempty"`
	}{LeaseVersion: lease.LeaseVersion, RequestID: r.requestID, Status: r.status}
	if r.accounting == 1 {
		request.RouteAttempt = r.sequence()
		request.RouteKey = r.routeKey
		request.RouteFailure = r.routeFailure
		request.Usage = &r.usage
		if r.status == modelNotSent {
			request.DispatchToken = r.dispatchToken
		}
	}
	err := client.attempt(ctx, lease, "/model/settle", request, &response)
	if err == nil && (response.RequestID != r.requestID || response.Status != r.status ||
		r.routeKey != "" && (response.RouteKey != r.routeKey || response.RouteAttempt != r.sequence())) {
		return errors.New("invalid Gateway model settlement")
	}
	return err
}

// Reconciliation never dispatches. The v1 receipt combines reservation and
// dispatch permission, while the newer protocol can release an unused hold.
func (r *modelReceipt) reconcile(ctx context.Context, client *NodeClient, lease Lease) error {
	if r.status == "" {
		reservation, err := r.reserve(ctx, client, lease)
		if err != nil || reservation.Status != modelReserved {
			return err
		}
		if r.accounting == 1 {
			if reservation.LedgerState != "reserved" {
				return nil
			}
			r.status = modelNotSent
		} else {
			r.status = modelUnknown
		}
	}
	return r.settle(ctx, client, lease)
}

type directModelError struct {
	nodeID, attemptID, requestID string
	code                         string
	providerHTTP                 int
	notSent                      bool
}

func (e *directModelError) Error() string {
	message := fmt.Sprintf("model_route=node_direct node_id=%s attempt_id=%s request_id=%s code=%s", e.nodeID, e.attemptID, e.requestID, e.code)
	if e.providerHTTP != 0 {
		return fmt.Sprintf("%s provider_http=%d", message, e.providerHTTP)
	}
	return message
}

func (c *NodeClient) directModelError(lease Lease, requestID, code string, status int) *directModelError {
	return &directModelError{nodeID: c.nodeID, attemptID: lease.AttemptID, requestID: requestID, code: code, providerHTTP: status}
}

func (e *directModelError) Is(target error) bool {
	return e.notSent && target == errWorkbenchModelNotSent
}

func modelControlCode(err error) string {
	var api *APIError
	if errors.As(err, &api) {
		return api.Code
	}
	return "model_receipt_unconfirmed"
}

func modelControlRetryable(err error) bool {
	var api *APIError
	return !errors.As(err, &api) || api.Status >= 500 || api.Status == http.StatusRequestTimeout || api.Status == http.StatusTooManyRequests
}

func retryModelControl(ctx context.Context, call func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	for try := 1; ; try++ {
		err := call(ctx)
		if err == nil || !modelControlRetryable(err) || ctx.Err() != nil || try == 3 {
			return err
		}
		pause(ctx, 200*time.Millisecond)
		if ctx.Err() != nil {
			return err
		}
	}
}

func (m *DirectModels) complete(ctx context.Context, client *NodeClient, lease Lease, model directModel, requestID string,
	request chatRequest, decode func([]byte) (chatChoice, error)) (chatChoice, error) {
	provider := model.primary
	payload, err := directPayload(request, provider)
	if err != nil {
		return chatChoice{}, err
	}
	guard, _ := ctx.Value(leaseGuardKey{}).(*leaseGuard)
	if !directLeaseActive(ctx, guard) {
		return chatChoice{}, client.directModelError(lease, requestID, "stale_lease", 0)
	}
	digest := sha256.Sum256(payload)
	receipt := &modelReceipt{
		requestID: requestID, sha256: hex.EncodeToString(digest[:]), bindingDigest: modelmeter.BindingDigest(provider.endpoint, provider.model),
	}
	if len(model.fallbacks) != 0 {
		var logical map[string]json.RawMessage
		_ = json.Unmarshal(payload, &logical)
		receipt.profile = modelmeter.FallbackProfile(logical)
	}

	var providerNotSent bool
	routeCtx := ctx
	for {
		if guard != nil {
			guard.model = receipt
		}
		var reservation modelReservation
		err = retryModelControl(routeCtx, func(ctx context.Context) error {
			var err error
			reservation, err = receipt.reserve(ctx, client, lease)
			return err
		})
		if err != nil {
			if guard != nil && !modelControlRetryable(err) {
				guard.model = nil
			}
			return chatChoice{}, client.directModelError(lease, requestID, modelControlCode(err), 0)
		}
		if reservation.Status != modelReserved || receipt.accounting == 1 && reservation.LedgerState != "reserved" {
			if guard != nil {
				guard.model = nil
			}
			return chatChoice{}, client.directModelError(lease, requestID, "model_request_already_recorded", 0)
		}
		if receipt.sequence() == 1 && !receipt.routeDeadline.IsZero() {
			var cancel context.CancelFunc
			routeCtx, cancel = context.WithDeadline(ctx, receipt.routeDeadline)
			defer cancel()
		}

		result, err := m.completeRoute(routeCtx, client, lease, guard, receipt, reservation, provider, payload, decode)
		if err != nil {
			return chatChoice{}, err
		}
		if result.code == "" {
			return result.choice, nil
		}
		// Every previous route was settled as not_sent before advancing here.
		providerNotSent = providerNotSent || receipt.routeFailure == modelmeter.ProviderConnectFailed
		var nextKey string
		if receipt.routeKey != "" && receipt.status == modelNotSent &&
			(receipt.routeFailure == modelmeter.ProviderConnectFailed || result.code == modelmeter.RouteCoolingDown) &&
			receipt.sequence() < modelmeter.MaxRouteAttempts && directLeaseActive(routeCtx, guard) {
			for _, key := range reservation.NextRouteKeys {
				if candidate, ok := model.fallbacks[key]; ok && candidate.credential != client.token {
					provider, nextKey = candidate, key
					break
				}
			}
		}
		if nextKey == "" {
			failure := client.directModelError(lease, requestID, result.code, result.httpStatus)
			failure.notSent = receipt.status == modelNotSent && providerNotSent && directLeaseActive(ctx, guard)
			return chatChoice{}, failure
		}
		receipt = &modelReceipt{
			requestID: requestID, sha256: receipt.sha256, profile: receipt.profile,
			routeKey: nextKey, routeAttempt: receipt.sequence() + 1, routeDeadline: receipt.routeDeadline,
			bindingDigest: modelmeter.BindingDigest(provider.endpoint, provider.model),
		}
		payload, err = directPayload(request, provider)
		if err != nil {
			return chatChoice{}, err
		}
	}
}

func directPayload(request chatRequest, provider directProvider) ([]byte, error) {
	return json.Marshal(struct {
		chatRequest
		Model string `json:"model"`
	}{request, provider.model})
}

func (m *DirectModels) completeRoute(ctx context.Context, client *NodeClient, lease Lease, guard *leaseGuard, receipt *modelReceipt,
	reservation modelReservation, provider directProvider, payload []byte, decode func([]byte) (chatChoice, error)) (providerResult, error) {
	result := providerResult{status: modelUnknown, code: "model_request_outcome_unknown"}
	if receipt.accounting == 1 {
		reservation, payload, result = prepareDirectDispatch(ctx, client, lease, receipt, reservation, payload)
	}
	if receipt.routeKey != "" && reservation.LedgerState == "released" &&
		reservation.RouteFailure == modelmeter.RouteCoolingDown && reservation.Dispatch != nil && !*reservation.Dispatch {
		result = providerResult{status: modelNotSent, code: modelmeter.RouteCoolingDown}
	} else if reservation.Dispatch != nil && *reservation.Dispatch {
		result = m.dispatch(ctx, guard, provider, reservation.DispatchBefore, payload, decode)
	}
	if result.status == "" {
		// A replayed or unacknowledged start may belong to another caller
		// holding the only permit. Leave possible dispatches to reconciliation.
		return providerResult{}, client.directModelError(lease, receipt.requestID, result.code, 0)
	}
	if receipt.accounting == 0 && result.status == modelNotSent {
		result.status = modelUnknown
		if result.code == modelmeter.ProviderRequestInvalid {
			result.status = modelFailed
		}
	}
	receipt.status, receipt.usage = result.status, result.usage
	if receipt.status == modelNotSent && result.code == modelmeter.ProviderConnectFailed {
		receipt.routeFailure = result.code
	}
	err := retryModelControl(context.WithoutCancel(ctx), func(ctx context.Context) error {
		return receipt.settle(ctx, client, lease)
	})
	if guard != nil && (err == nil || !modelControlRetryable(err)) {
		guard.model = nil
	}
	if err != nil {
		return providerResult{}, client.directModelError(lease, receipt.requestID, modelControlCode(err), 0)
	}
	return result, nil
}

func prepareDirectDispatch(ctx context.Context, client *NodeClient, lease Lease, receipt *modelReceipt,
	reservation modelReservation, payload []byte) (modelReservation, []byte, providerResult) {
	if reservation.Limits != nil {
		var body map[string]json.RawMessage
		if err := json.Unmarshal(payload, &body); err != nil {
			return modelReservation{}, nil, providerResult{status: modelNotSent, code: modelmeter.ProviderRequestInvalid}
		}
		reservation.Limits.Apply(body)
		payload, _ = json.Marshal(body)
	}
	if ctx.Err() != nil {
		return modelReservation{}, nil, providerResult{status: modelNotSent, code: modelmeter.ModelDispatchExpired}
	}
	err := retryModelControl(ctx, func(ctx context.Context) error {
		var err error
		reservation, err = receipt.start(ctx, client, lease, payload)
		return err
	})
	if err != nil {
		return modelReservation{}, nil, providerResult{code: modelControlCode(err)}
	}
	return reservation, payload, providerResult{code: "model_request_outcome_unknown"}
}

func directLeaseActive(ctx context.Context, guard *leaseGuard) bool {
	return ctx.Err() == nil && (guard == nil || guard.active())
}

type providerResult struct {
	choice     chatChoice
	status     string
	code       string
	httpStatus int
	usage      modelmeter.Usage
}

func (m *DirectModels) dispatch(ctx context.Context, guard *leaseGuard, provider directProvider, before time.Time,
	payload []byte, decode func([]byte) (chatChoice, error)) providerResult {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if !directLeaseActive(ctx, guard) || !time.Now().Before(before) {
		return providerResult{status: modelNotSent, code: modelmeter.ModelDispatchExpired}
	}
	resp, fault := modelmeter.PostProvider(ctx, &m.client, provider.endpoint, provider.credential, payload)
	if fault != "" {
		status := modelUnknown
		if modelmeter.BeforeSend(fault) {
			status = modelNotSent
		}
		return providerResult{status: status, code: fault}
	}
	defer resp.Body.Close()
	const maxReply = 2 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxReply+1))
	if err != nil {
		return providerResult{status: modelUnknown, code: modelmeter.ProviderTransportError}
	}
	var response any
	valid := len(body) <= maxReply && json.Unmarshal(body, &response) == nil && !providerEchoesCredential(response, provider.credential)
	var usage modelmeter.Usage
	if valid {
		usage = modelmeter.ChatUsage(body)
	}
	if resp.StatusCode != http.StatusOK {
		return providerResult{status: modelFailed, code: "provider_http_error", httpStatus: resp.StatusCode, usage: usage}
	}
	if !valid {
		return providerResult{status: modelFailed, code: "provider_response_invalid"}
	}
	choice, err := decode(body)
	if err != nil {
		return providerResult{status: modelFailed, code: "provider_response_invalid", usage: usage}
	}
	return providerResult{choice: choice, status: modelSucceeded, usage: usage}
}

func providerEchoesCredential(value any, secret string) bool {
	switch value := value.(type) {
	case string:
		return strings.Contains(value, secret)
	case []any:
		return slices.ContainsFunc(value, func(item any) bool { return providerEchoesCredential(item, secret) })
	case map[string]any:
		for key, item := range value {
			if providerEchoesCredential(key, secret) || providerEchoesCredential(item, secret) {
				return true
			}
		}
	}
	return false
}
