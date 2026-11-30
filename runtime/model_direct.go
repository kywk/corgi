package runtime

import (
	"bytes"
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

// DirectModels holds the usable local bindings. Credentials are loaded once
// from the node environment and sent only to the bound provider.
type DirectModels struct {
	projects map[string]map[string]directProvider
	client   http.Client
}

type directProvider struct {
	endpoint   string
	model      string
	credential string
}

// NewDirectModels loads configured bindings. Incomplete bindings stay unready.
func NewDirectModels(projects map[string]map[string]DirectModelBinding) (*DirectModels, error) {
	models := &DirectModels{projects: make(map[string]map[string]directProvider), client: noRedirectClient(nil)}
	nodeToken := os.Getenv("GATEWAY_NODE_TOKEN")
	for projectID, bindings := range projects {
		if !identifier.MatchString(projectID) {
			return nil, errors.New("invalid direct model Project ID")
		}
		ready := make(map[string]directProvider)
		for modelID, binding := range bindings {
			if !identifier.MatchString(modelID) {
				return nil, errors.New("invalid direct model ID")
			}
			credential := os.Getenv(binding.CredentialEnv)
			if !deploymentURL(binding.Endpoint) || strings.TrimSpace(binding.Model) == "" ||
				credential == "" || credential == nodeToken ||
				strings.IndexFunc(credential, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
				continue
			}
			ready[modelID] = directProvider{binding.Endpoint, binding.Model, credential}
		}
		if len(ready) != 0 {
			models.projects[projectID] = ready
		}
	}
	return models, nil
}

// ReadyModels returns the Project-scoped IDs for ManagerConfig.ReadyModels.
func (m *DirectModels) ReadyModels() map[string][]string {
	ready := make(map[string][]string, len(m.projects))
	for projectID, models := range m.projects {
		ids := make([]string, 0, len(models))
		for modelID := range models {
			ids = append(ids, modelID)
		}
		slices.Sort(ids)
		ready[projectID] = ids
	}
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
}

type modelReceipt struct {
	requestID     string
	sha256        string
	bindingDigest string
	status        string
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
	}{lease.LeaseVersion, r.requestID, r.sha256}, &reservation, func(req *http.Request) {
		req.Header.Set(modelmeter.BindingHeader, r.bindingDigest)
	})
	if err != nil {
		return modelReservation{}, err
	}
	if reservation.RequestID != r.requestID || reservation.Dispatch == nil {
		return modelReservation{}, errors.New("invalid Gateway model reservation")
	}
	switch reservation.Accounting {
	case 1:
		if reservation.RouteAttempt == 1 && !*reservation.Dispatch &&
			(reservation.Limits == nil || reservation.Limits.Valid()) {
			switch reservation.LedgerState {
			case "reserved", "started", "pending", "settled", "released":
				r.accounting = 1
				return reservation, nil
			}
		}
	case 0:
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

func (r *modelReceipt) start(ctx context.Context, client *NodeClient, lease Lease, payload []byte) (modelReservation, error) {
	digest := sha256.Sum256(payload)
	var reservation modelReservation
	err := client.attempt(ctx, lease, "/model/start", struct {
		LeaseVersion int64  `json:"lease_version"`
		RequestID    string `json:"request_id"`
		RouteAttempt int    `json:"route_attempt"`
		SHA256       string `json:"request_sha256"`
	}{lease.LeaseVersion, r.requestID, 1, hex.EncodeToString(digest[:])}, &reservation)
	if err != nil {
		return modelReservation{}, err
	}
	if reservation.RequestID != r.requestID || reservation.Accounting != 1 || reservation.RouteAttempt != 1 ||
		reservation.Dispatch == nil || (*reservation.Dispatch &&
		(reservation.DispatchBefore.IsZero() || reservation.DispatchToken == "" || reservation.LedgerState != "started")) {
		return modelReservation{}, errors.New("invalid Gateway model dispatch permit")
	}
	r.dispatchToken = reservation.DispatchToken
	return reservation, nil
}

func (r *modelReceipt) settle(ctx context.Context, client *NodeClient, lease Lease) error {
	var response struct {
		RequestID string `json:"request_id"`
		Status    string `json:"status"`
	}
	request := struct {
		LeaseVersion  int64             `json:"lease_version"`
		RequestID     string            `json:"request_id"`
		Status        string            `json:"status"`
		RouteAttempt  int               `json:"route_attempt,omitempty"`
		DispatchToken string            `json:"dispatch_token,omitempty"`
		Usage         *modelmeter.Usage `json:"usage,omitempty"`
	}{LeaseVersion: lease.LeaseVersion, RequestID: r.requestID, Status: r.status}
	if r.accounting == 1 {
		request.RouteAttempt = 1
		request.Usage = &r.usage
		if r.status == modelNotSent {
			request.DispatchToken = r.dispatchToken
		}
	}
	err := client.attempt(ctx, lease, "/model/settle", request, &response)
	if err == nil && (response.RequestID != r.requestID || response.Status != r.status) {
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
}

func (e *directModelError) Error() string {
	message := fmt.Sprintf("model_route=node_direct node_id=%s attempt_id=%s request_id=%s code=%s", e.nodeID, e.attemptID, e.requestID, e.code)
	if e.providerHTTP != 0 {
		return fmt.Sprintf("%s provider_http=%d", message, e.providerHTTP)
	}
	return message
}

func (c *NodeClient) directModelError(lease Lease, requestID, code string, status int) *directModelError {
	return &directModelError{c.nodeID, lease.AttemptID, requestID, code, status}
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
	for {
		err := call(ctx)
		if err == nil || !modelControlRetryable(err) || ctx.Err() != nil {
			return err
		}
		pause(ctx, 200*time.Millisecond)
		if ctx.Err() != nil {
			return err
		}
	}
}

func (m *DirectModels) complete(ctx context.Context, client *NodeClient, lease Lease, provider directProvider, requestID string,
	request chatRequest, decode func([]byte) (chatChoice, error)) (chatChoice, error) {
	payload, err := json.Marshal(struct {
		chatRequest
		Model string `json:"model"`
	}{request, provider.model})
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
	if guard != nil {
		guard.model = receipt
	}
	var reservation modelReservation
	err = retryModelControl(ctx, func(ctx context.Context) error {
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

	result := providerResult{status: modelUnknown, code: "model_request_outcome_unknown"}
	if receipt.accounting == 1 {
		reservation, payload, result = prepareDirectDispatch(ctx, client, lease, receipt, reservation, payload)
	}
	if reservation.Dispatch != nil && *reservation.Dispatch {
		result = m.dispatch(ctx, guard, provider, reservation.DispatchBefore, payload, decode)
	}
	if result.status == "" {
		// A replayed or unacknowledged start may belong to another caller
		// holding the only permit. Leave possible dispatches to reconciliation.
		return chatChoice{}, client.directModelError(lease, requestID, result.code, 0)
	}
	if receipt.accounting == 0 && result.status == modelNotSent {
		result.status = modelUnknown
		if result.code == "provider_request_invalid" {
			result.status = modelFailed
		}
	}
	receipt.status, receipt.usage = result.status, result.usage
	err = retryModelControl(context.WithoutCancel(ctx), func(ctx context.Context) error {
		return receipt.settle(ctx, client, lease)
	})
	if guard != nil && (err == nil || !modelControlRetryable(err)) {
		guard.model = nil
	}
	if err != nil {
		return chatChoice{}, client.directModelError(lease, requestID, modelControlCode(err), 0)
	}
	if result.code != "" {
		return chatChoice{}, client.directModelError(lease, requestID, result.code, result.httpStatus)
	}
	return result.choice, nil
}

func prepareDirectDispatch(ctx context.Context, client *NodeClient, lease Lease, receipt *modelReceipt,
	reservation modelReservation, payload []byte) (modelReservation, []byte, providerResult) {
	if reservation.Limits != nil {
		var body map[string]json.RawMessage
		if err := json.Unmarshal(payload, &body); err != nil {
			return modelReservation{}, nil, providerResult{status: modelNotSent, code: "provider_request_invalid"}
		}
		reservation.Limits.Apply(body)
		payload, _ = json.Marshal(body)
	}
	if ctx.Err() != nil {
		return modelReservation{}, nil, providerResult{status: modelNotSent, code: "model_dispatch_expired"}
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
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, provider.endpoint, bytes.NewReader(payload))
	if err != nil {
		return providerResult{status: modelNotSent, code: "provider_request_invalid"}
	}
	// The reservation authorizes one provider dispatch, so the body cannot be replayed.
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+provider.credential)
	if !directLeaseActive(ctx, guard) || !time.Now().Before(before) {
		return providerResult{status: modelNotSent, code: "model_dispatch_expired"}
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return providerResult{status: modelUnknown, code: "provider_transport_error"}
	}
	defer resp.Body.Close()
	const maxReply = 2 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxReply+1))
	if err != nil {
		return providerResult{status: modelUnknown, code: "provider_transport_error"}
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
