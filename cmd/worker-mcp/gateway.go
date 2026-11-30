package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/whippet/corgi/runtime"
)

type fault string

const (
	invalidRequest         fault = "invalid_request"
	invalidState           fault = "invalid_state"
	unauthenticated        fault = "unauthenticated"
	notFound               fault = "not_found"
	policyDenied           fault = "policy_denied"
	staleLease             fault = "stale_lease"
	idempotencyConflict    fault = "idempotency_conflict"
	gatewayUnavailable     fault = "gateway_unavailable"
	resultStoreUnavailable fault = "result_store_unavailable"
	reclaimPending         fault = "reclaim_pending"
	toolOutcomeUnknown     fault = "tool_outcome_unknown"
	toolFailed             fault = "tool_failed"
)

func (f fault) retryable() bool {
	return f == gatewayUnavailable || f == resultStoreUnavailable || f == reclaimPending
}

type assignment struct {
	runtime.Assignment
	ModelRoute string `json:"model_route"`
}

type nodeBeat struct {
	Agent struct {
		NodeID     string `json:"node_id"`
		Kind       string `json:"kind"`
		Mode       string `json:"mode"`
		ModelRoute string `json:"model_route"`
	} `json:"agent"`
	Assignments []assignment `json:"assignments"`
	Interval    int64        `json:"heartbeat_interval_seconds"`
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

func (g gatewayClient) register(ctx context.Context, capabilities []string) (nodeBeat, fault) {
	var beat nodeBeat
	code := g.post(ctx, "/register", struct {
		Kind         string   `json:"kind"`
		ModelRoute   string   `json:"model_route"`
		Capabilities []string `json:"capabilities"`
		Draining     bool     `json:"draining"`
	}{"worker", "external", capabilities, true}, &beat)
	return beat, code
}

func (g gatewayClient) heartbeat(ctx context.Context, leases []runtime.Lease, draining bool) (nodeBeat, fault) {
	var beat nodeBeat
	code := g.post(ctx, "/heartbeat", struct {
		Draining bool            `json:"draining"`
		Leases   []runtime.Lease `json:"leases,omitempty"`
	}{draining, leases}, &beat)
	return beat, code
}

func (g gatewayClient) claim(ctx context.Context, requestID string) (*assignment, fault) {
	var response struct {
		Assignment *assignment `json:"assignment"`
	}
	status, code := g.request(ctx, "/claim", map[string]string{"request_id": requestID}, &response)
	if code == "" && status != http.StatusNoContent && response.Assignment == nil {
		code = gatewayUnavailable
	}
	return response.Assignment, code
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
	code := g.post(ctx, attemptPath(lease.Lease, "/finish"), struct {
		Version   int64  `json:"lease_version"`
		Status    string `json:"status"`
		Reclaimed bool   `json:"reclaimed"`
		ResultRef string `json:"result_ref,omitempty"`
	}{lease.LeaseVersion, f.Status, true, f.ResultRef}, &task)
	if code == "" && (task.ID != lease.TaskID || task.Status != f.Status) {
		return gatewayUnavailable
	}
	return code
}

func attemptPath(lease runtime.Lease, suffix string) string {
	return "/attempts/" + url.PathEscape(lease.AttemptID) + suffix
}

func (g gatewayClient) post(ctx context.Context, path string, payload, result any) fault {
	status, code := g.request(ctx, path, payload, result)
	if status == http.StatusNoContent {
		return gatewayUnavailable
	}
	return code
}

func (g gatewayClient) request(ctx context.Context, path string, payload, result any) (int, fault) {
	status, body, received := postJSON(ctx, g.client, g.baseURL+g.nodePath+path, g.token, "", payload)
	return status, decodeGateway(status, body, received, result)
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
			case invalidRequest, invalidState, notFound, policyDenied, staleLease, idempotencyConflict:
				return envelope.Error.Code
			}
		}
	}
	return gatewayUnavailable
}

// Read bounded JSON and leave all response diagnostics at the trust boundary.
func postJSON(ctx context.Context, client *http.Client, endpoint, token, userID string, payload any) (int, []byte, bool) {
	data, err := json.Marshal(payload)
	if err != nil {
		return 0, nil, false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
	if err != nil {
		return 0, nil, false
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
		return 0, nil, false
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxHTTPBody+1))
	return resp.StatusCode, body, err == nil && len(body) <= maxHTTPBody
}

func validReceiptLease(a assignment) bool {
	return a.LeaseVersion > 0 && identifier.MatchString(a.AttemptID) && identifier.MatchString(a.TaskID) && !a.ExpiresAt.IsZero()
}

func validHeartbeatInterval(seconds int64) bool {
	return seconds > 0 && seconds <= int64((1<<63-1)/time.Second)
}
