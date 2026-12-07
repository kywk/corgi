package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/runtime"
)

type fault string

const (
	invalidRequest               fault = "invalid_request"
	invalidState                 fault = "invalid_state"
	unauthenticated              fault = "unauthenticated"
	notFound                     fault = "not_found"
	policyDenied                 fault = "policy_denied"
	staleLease                   fault = "stale_lease"
	resourceDigestMismatch       fault = "resource_digest_mismatch"
	resourcePolicyLoadRequired   fault = "resource_policy_load_required"
	resourcePolicyEmergency      fault = "resource_policy_emergency_disabled"
	resourcePolicyStepFailed     fault = "resource_policy_step_failed"
	resourcePolicyResultMismatch fault = "resource_policy_result_mismatch"
	idempotencyConflict          fault = "idempotency_conflict"
	gatewayUnavailable           fault = "gateway_unavailable"
	resultStoreUnavailable       fault = "result_store_unavailable"
	reclaimPending               fault = "reclaim_pending"
	toolOutcomeUnknown           fault = "tool_outcome_unknown"
	toolFailed                   fault = "tool_failed"
	capacityExhausted            fault = "capacity_exhausted"
)

func (f fault) retryable() bool {
	return f == gatewayUnavailable || f == resultStoreUnavailable || f == reclaimPending || f == resourcePolicyLoadRequired
}

type assignment struct {
	runtime.Assignment
	deliveredResources *deliveredManifest
	// Where the Gateway placed a Manager-mode claim (empty without worker_pool).
	workerPool string
	workerSlot int
}

// wirePool is one group as the Gateway sees it.
type wirePool struct {
	PoolID   string `json:"pool_id"`
	HostType string `json:"host_type,omitempty"`
	Model    string `json:"model,omitempty"`
	Capacity int    `json:"capacity"`
}

// The Gateway also supplies an unsigned display name for some entries.
type deliveredManifest struct {
	agentresources.Manifest
	Entries []deliveredEntry `json:"entries"`
}

type deliveredEntry struct {
	agentresources.Entry
	Name string `json:"name,omitempty"`
}

type nodeBeat struct {
	Agent struct {
		NodeID                    string                       `json:"node_id"`
		Kind                      string                       `json:"kind"`
		Mode                      string                       `json:"mode"`
		ModelRoute                string                       `json:"model_route"`
		AgentResourceCapabilities *agentresources.Capabilities `json:"agent_resource_capabilities,omitempty"`
	} `json:"agent"`
	Assignments      []assignment `json:"assignments"`
	Interval         int64        `json:"heartbeat_interval_seconds"`
	resourceProtocol bool
	policyProtocol   bool
}

type gatewayClient struct {
	client   *http.Client
	baseURL  string
	nodePath string
	token    string
}

func newGatewayClient(cfg config) gatewayClient {
	return gatewayClient{cfg.gatewayHTTP, cfg.GatewayURL + "/v1", "/nodes/" + url.PathEscape(cfg.NodeID), cfg.nodeToken}
}

func (g gatewayClient) register(ctx context.Context, kind string, capabilities []string, pools []wirePool) (nodeBeat, fault) {
	return g.beat(ctx, "/register", struct {
		Kind         string     `json:"kind"`
		ModelRoute   string     `json:"model_route"`
		Capabilities []string   `json:"capabilities"`
		Draining     bool       `json:"draining"`
		WorkerPools  []wirePool `json:"worker_pools,omitempty"`
	}{kind, "external", capabilities, true, pools})
}

func (g gatewayClient) heartbeat(ctx context.Context, leases []runtime.Lease, draining bool, capabilities *agentresources.Capabilities) (nodeBeat, fault) {
	return g.beat(ctx, "/heartbeat", struct {
		Draining                  bool                         `json:"draining"`
		Leases                    []runtime.Lease              `json:"leases,omitempty"`
		AgentResourceCapabilities *agentresources.Capabilities `json:"agent_resource_capabilities,omitempty"`
	}{draining, leases, capabilities})
}

func (g gatewayClient) beat(ctx context.Context, path string, payload any) (nodeBeat, fault) {
	var beat nodeBeat
	status, headers, code := g.request(ctx, path, payload, &beat)
	if status == http.StatusNoContent {
		code = gatewayUnavailable
	}
	beat.resourceProtocol = headers.Get(agentresources.ProtocolHeader) == "1"
	beat.policyProtocol = headers.Get(agentresources.PolicyProtocolHeader) == "2" && beat.resourceProtocol
	return beat, code
}

// rootURL is the deployment root that session transport paths are relative to.
func (g gatewayClient) rootURL() string { return strings.TrimSuffix(g.baseURL, "/v1") }

func (g gatewayClient) openSession(ctx context.Context, fallbacks int) (sessionOpened, int, http.Header, fault) {
	var opened sessionOpened
	status, headers, code := g.request(ctx, "/sessions", struct {
		ProtocolVersion    int    `json:"protocol_version"`
		ClientName         string `json:"client_name"`
		ClientVersion      string `json:"client_version"`
		TransportFallbacks int    `json:"transport_fallbacks"`
	}{1, "worker-mcp", "1", fallbacks}, &opened)
	return opened, status, headers, code
}

// closeSession is best effort: an unclosed session expires with its lease.
func (g gatewayClient) closeSession(ctx context.Context, sessionID string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete,
		g.baseURL+g.nodePath+"/sessions/"+url.PathEscape(sessionID), nil)
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Bearer "+g.token)
	if resp, err := g.client.Do(req); err == nil {
		resp.Body.Close()
	}
}

// claim asks for one task. A non-empty pool names the seat the work is for.
func (g gatewayClient) claim(ctx context.Context, requestID, pool string, slot int) (*assignment, fault) {
	var response struct {
		Assignment json.RawMessage `json:"assignment"`
	}
	body := map[string]any{"request_id": requestID}
	if pool != "" {
		body["worker_pool"], body["worker_slot"] = pool, slot
	}
	status, _, code := g.request(ctx, "/claim", body, &response)
	if code != "" || status == http.StatusNoContent {
		return nil, code
	}
	var a assignment
	if !isObject(response.Assignment) || json.Unmarshal(response.Assignment, &a) != nil {
		return nil, gatewayUnavailable
	}
	var extra struct {
		AgentResources *deliveredManifest `json:"agent_resources"`
		WorkerPool     string             `json:"worker_pool"`
		WorkerSlot     int                `json:"worker_slot"`
	}
	if json.Unmarshal(response.Assignment, &extra) != nil {
		return nil, gatewayUnavailable
	}
	if a.AgentResources != nil {
		a.deliveredResources = extra.AgentResources
	}
	a.workerPool, a.workerSlot = extra.WorkerPool, extra.WorkerSlot
	return &a, ""
}

func (g gatewayClient) resourcesLoaded(ctx context.Context, lease runtime.Lease, event agentresources.LoadEvent) (agentresources.LoadReceipt, fault) {
	var receipt agentresources.LoadReceipt
	code := g.post(ctx, attemptPath(lease, "/agent-resources/loaded"), struct {
		Version int64 `json:"lease_version"`
		agentresources.LoadEvent
	}{lease.LeaseVersion, event}, &receipt)
	if code == "" && (receipt.AttemptID != lease.AttemptID || receipt.LoadEvent != event || receipt.ReportedAt.IsZero()) {
		code = gatewayUnavailable
	}
	return receipt, code
}

func (g gatewayClient) verifyAttachment(ctx context.Context, lease runtime.Lease, attachment agentresources.Attachment) fault {
	path := attemptPath(lease, "/agent-resources/attachments/"+url.PathEscape(attachment.AssetID))
	endpoint := g.baseURL + g.nodePath + path + "?lease_version=" + strconv.FormatInt(lease.LeaseVersion, 10)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return notFound
	}
	req.Header.Set("Authorization", "Bearer "+g.token)
	req.Header.Set("Accept", "application/octet-stream")
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := g.client.Do(req)
	if err != nil {
		return gatewayUnavailable
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusConflict:
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxHTTPBody+1))
		code := decodeGateway(resp.StatusCode, body, err == nil && len(body) <= maxHTTPBody, nil)
		if code == staleLease || code == resourceDigestMismatch || code == resourcePolicyEmergency {
			return code
		}
		return notFound
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		return gatewayUnavailable
	case resp.StatusCode != http.StatusOK:
		return notFound
	}
	encoding := resp.Header.Values("Content-Encoding")
	if resp.Uncompressed || resp.Header.Get("Content-Type") != "application/octet-stream" ||
		resp.Header.Get("Content-Range") != "" ||
		len(encoding) > 0 && (len(encoding) != 1 || !strings.EqualFold(encoding[0], "identity")) {
		return notFound
	}
	if resp.ContentLength != int64(attachment.SizeBytes) {
		return resourceDigestMismatch
	}
	matches, err := matchesAttachment(resp.Body, attachment)
	if err != nil {
		return gatewayUnavailable
	}
	if !matches {
		return resourceDigestMismatch
	}
	return ""
}

func (g gatewayClient) grant(ctx context.Context, lease runtime.Lease, callID, toolID string, arguments json.RawMessage) (runtime.ToolGrant, fault) {
	var grant runtime.ToolGrant
	code := g.post(ctx, attemptPath(lease, "/tool-grants"), struct {
		Version   int64           `json:"lease_version"`
		CallID    string          `json:"call_id"`
		ToolID    string          `json:"tool_id"`
		Arguments json.RawMessage `json:"arguments"`
	}{lease.LeaseVersion, callID, toolID, arguments}, &grant)
	return grant, code
}

func (g gatewayClient) consume(ctx context.Context, key string, grant runtime.ToolGrant, arguments json.RawMessage) (runtime.ToolGrant, fault) {
	var consumed runtime.ToolGrant
	status, body, received := postJSON(ctx, g.client, g.baseURL+"/tool-grants/"+url.PathEscape(grant.ID)+"/consume",
		key, grant.UserID, struct {
			Arguments json.RawMessage `json:"arguments"`
		}{arguments})
	code := decodeGateway(status, body, received, &consumed)
	if status == http.StatusNoContent {
		code = gatewayUnavailable
	}
	return consumed, code
}

func (g gatewayClient) finish(ctx context.Context, lease workLease, f finishRecord) fault {
	var task struct {
		ID     string `json:"task_id"`
		Status string `json:"status"`
	}
	var output *string
	if f.Status == "succeeded" && f.GatewayVerified {
		output = &f.Output
	}
	code := g.post(ctx, attemptPath(lease.Lease, "/finish"), struct {
		Version   int64   `json:"lease_version"`
		Status    string  `json:"status"`
		Reclaimed bool    `json:"reclaimed"`
		ResultRef string  `json:"result_ref,omitempty"`
		Output    *string `json:"output,omitempty"`
	}{lease.LeaseVersion, f.Status, true, f.ResultRef, output}, &task)
	if code == "" && (task.ID != lease.TaskID || task.Status != f.Status) {
		return gatewayUnavailable
	}
	return code
}

func attemptPath(lease runtime.Lease, suffix string) string {
	return "/attempts/" + url.PathEscape(lease.AttemptID) + suffix
}

func (g gatewayClient) post(ctx context.Context, path string, payload, result any) fault {
	status, _, code := g.request(ctx, path, payload, result)
	if status == http.StatusNoContent {
		return gatewayUnavailable
	}
	return code
}

func (g gatewayClient) request(ctx context.Context, path string, payload, result any) (int, http.Header, fault) {
	limit := maxHTTPBody
	switch path {
	case "/register", "/heartbeat", "/claim":
		// Keep the legacy assignment budget plus room for the JSON-encoded
		// manifest, including escapes and ordered tool identifiers.
		limit += 3 << 20
	}
	status, headers, body, received := postBoundedJSON(ctx, g.client, g.baseURL+g.nodePath+path, g.token, "", payload, limit)
	return status, headers, decodeGateway(status, body, received, result)
}

func decodeGateway(status int, body []byte, received bool, result any) fault {
	if status == http.StatusUnauthorized {
		return unauthenticated
	}
	if !received {
		return gatewayUnavailable
	}
	switch status {
	case http.StatusOK:
		if isObject(body) && json.Unmarshal(body, result) == nil {
			return ""
		}
	case http.StatusNoContent:
		return ""
	case http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound, http.StatusConflict:
		var envelope struct {
			Error struct {
				Code fault `json:"code"`
			} `json:"error"`
		}
		if json.Unmarshal(body, &envelope) == nil {
			switch envelope.Error.Code {
			case invalidRequest, invalidState, notFound, policyDenied, staleLease, idempotencyConflict, capacityExhausted, resourceDigestMismatch,
				resourcePolicyLoadRequired, resourcePolicyEmergency, resourcePolicyStepFailed, resourcePolicyResultMismatch:
				return envelope.Error.Code
			}
		}
	}
	return gatewayUnavailable
}

// Read bounded JSON and leave all response diagnostics at the trust boundary.
func postJSON(ctx context.Context, client *http.Client, endpoint, token, userID string, payload any) (int, []byte, bool) {
	status, _, body, received := postBoundedJSON(ctx, client, endpoint, token, userID, payload, maxHTTPBody)
	return status, body, received
}

func postBoundedJSON(ctx context.Context, client *http.Client, endpoint, token, userID string, payload any, limit int) (int, http.Header, []byte, bool) {
	data, err := json.Marshal(payload)
	if err != nil {
		return 0, nil, nil, false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
	if err != nil {
		return 0, nil, nil, false
	}
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if userID != "" {
		req.Header.Set("X-Gateway-User-ID", userID)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, nil, false
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	return resp.StatusCode, resp.Header, body, err == nil && len(body) <= limit
}

func validReceiptLease(a assignment) bool {
	return a.LeaseVersion > 0 && identifier.MatchString(a.AttemptID) && identifier.MatchString(a.TaskID) && !a.ExpiresAt.IsZero()
}

func validHeartbeatInterval(seconds int64) bool {
	return seconds > 0 && seconds <= int64((1<<63-1)/time.Second)
}
