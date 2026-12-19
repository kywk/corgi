// Package runtime runs Corgi tasks against its versioned node API.
package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/whippet/corgi/internal/agentchat"
	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/internal/modelmeter"
)

var identifier = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,127}$`)

type APIError struct {
	Status int
	Code   string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("gateway HTTP %d (%s)", e.Status, e.Code)
}

func hasCode(err error, code string) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.Code == code
}

type ModelRoute string

const (
	ModelRouteGateway    ModelRoute = "gateway"
	ModelRouteNodeDirect ModelRoute = "node_direct"
)

type Lease struct {
	AttemptID    string `json:"attemptId"`
	LeaseVersion int64  `json:"version"`
}

// ConsumerTool is a request channel only. It never grants local execution.
type ConsumerTool struct {
	Name      string `json:"name"`
	Execution string `json:"execution"`
}

type ConsumerToolCall struct {
	ToolCallID string         `json:"toolCallId"`
	Name       string         `json:"name"`
	Arguments  map[string]any `json:"arguments"`
}

type Assignment struct {
	ConsumerTools  []ConsumerTool `json:"consumer_tools,omitempty"`
	OutputRequired bool           `json:"output_required,omitempty"`
	Lease
	ExpiresAt          time.Time                      `json:"leaseExpiresAt"`
	TargetAlias        string                         `json:"targetAlias"`
	TaskID             string                         `json:"taskId"`
	ProjectID          string                         `json:"projectId"`
	WorkspaceID        string                         `json:"workspaceId"`
	UserID             string                         `json:"user_id"`
	AgentID            string                         `json:"agent_id,omitempty"`
	Capability         string                         `json:"capability"`
	Input              json.RawMessage                `json:"input"`
	Background         string                         `json:"background"`
	Tools              []string                       `json:"tools"`
	PolicyVersion      int64                          `json:"policy_version"`
	CancelRequested    bool                           `json:"cancel_requested"`
	ReasonCode         string                         `json:"reason_code"`
	ResumeInput        json.RawMessage                `json:"resume_input"`
	PriorResultRef     string                         `json:"prior_result_ref"`
	ModelID            string                         `json:"model_id"`
	ModelRequests      int64                          `json:"model_requests"`
	ModelRoute         ModelRoute                     `json:"model_route,omitempty"`
	WorkerProviderID   string                         `json:"worker_provider_id,omitempty"`
	Harness            string                         `json:"harness,omitempty"`
	DomainInstructions string                         `json:"domain_instructions,omitempty"`
	Skills             []string                       `json:"skills,omitempty"`
	PolicyResources    *agentresources.PolicyManifest `json:"agent_resources,omitempty"`
	preparedRequest    *agentchat.Request
}

type ToolGrant struct {
	ID          string    `json:"grant_id"`
	ProjectID   string    `json:"project_id"`
	WorkspaceID string    `json:"workspace_id"`
	UserID      string    `json:"user_id"`
	TaskID      string    `json:"task_id"`
	AttemptID   string    `json:"attempt_id"`
	ToolID      string    `json:"tool_id"`
	ExpiresAt   time.Time `json:"expires_at"`
}

// Reconciliation needs only the lease identity, even when Gateway includes the
// full work snapshot in a heartbeat response.
type leaseStatus struct {
	Lease
	ExpiresAt       time.Time `json:"expires_at"`
	CancelRequested bool      `json:"cancel_requested"`
}

type heartbeat struct {
	Agent                    nodeHeartbeatAgent `json:"agent"`
	Assignments              []leaseStatus      `json:"assignments"`
	HeartbeatIntervalSeconds int64              `json:"heartbeat_interval_seconds"`
}

type nodeHeartbeatAgent struct {
	nodeIdentity
	AgentResourceCapabilities *agentresources.Capabilities `json:"agent_resource_capabilities,omitempty"`
}

type nodeIdentity struct {
	NodeID     string     `json:"node_id"`
	Kind       string     `json:"kind"`
	ModelRoute ModelRoute `json:"model_route"`
}

// ProjectKey identifies a Project together with its Workspace.
type ProjectKey struct {
	WorkspaceID string `json:"workspace_id"`
	ProjectID   string `json:"project_id"`
}

// ProjectReadyModels lists the model IDs a node-direct node can serve for one Project.
type ProjectReadyModels struct {
	ProjectKey
	ModelIDs []string `json:"model_ids"`
}

// WorkerPool declares the seats of an external node. A model-bound pool
// declares both ProviderID and Model.
type WorkerPool struct {
	PoolID     string `json:"pool_id"`
	HostType   string `json:"host_type,omitempty"`
	ProviderID string `json:"provider_id,omitempty"`
	Model      string `json:"model,omitempty"`
	Capacity   int    `json:"capacity"`
}

type nodeReadiness struct {
	ReadyModelIDs             *[]string                    `json:"ready_model_ids,omitempty"`
	ReadyModels               *[]ProjectReadyModels        `json:"ready_models,omitempty"`
	AgentResourceCapabilities *agentresources.Capabilities `json:"agent_resource_capabilities,omitempty"`
}

type NodeClient struct {
	baseURL  string
	rootURL  string // Gateway deployment root, without /v1
	nodeID   string
	nodePath string
	token    string
	client   http.Client
}

// NewNodeClient binds the runtime to one provisioned node credential. The base
// URL points at the Gateway deployment root, without /v1.
func NewNodeClient(baseURL, nodeID, token string, client *http.Client) (*NodeClient, error) {
	u, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") ||
		u.User != nil || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" ||
		!identifier.MatchString(nodeID) || token == "" || strings.ContainsAny(token, "\r\n") {
		return nil, errors.New("invalid Gateway URL or node credential")
	}
	return &NodeClient{
		baseURL: u.String() + "/v1", rootURL: u.String(), nodeID: nodeID, nodePath: "/nodes/" + url.PathEscape(nodeID),
		token: token, client: noRedirectClient(client),
	}, nil
}

func noRedirectClient(client *http.Client) http.Client {
	var configured http.Client
	if client != nil {
		configured = *client
	}
	configured.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return configured
}

func (c *NodeClient) register(ctx context.Context, config ManagerConfig, readiness nodeReadiness) (heartbeat, error) {
	return c.nodeBeat(ctx, "/register", struct {
		nodeReadiness
		Capabilities []string   `json:"capabilities"`
		Draining     bool       `json:"draining"`
		Kind         string     `json:"kind,omitempty"`
		ModelRoute   ModelRoute `json:"model_route,omitempty"`
	}{readiness, config.Capabilities, false, config.Kind, config.ModelRoute})
}

func (c *NodeClient) nodeBeat(ctx context.Context, path string, body any) (heartbeat, error) {
	var response heartbeat
	_, _, err := c.post(ctx, path, body, &response)
	return response, err
}

func (c *NodeClient) claim(ctx context.Context, requestID string) (*Assignment, error) {
	var response struct {
		Assignment *Assignment `json:"assignment"`
	}
	status, _, err := c.post(ctx, "/claim", struct {
		RequestID string `json:"request_id"`
	}{requestID}, &response)
	if err == nil && status != http.StatusNoContent && response.Assignment == nil {
		return nil, errors.New("Gateway claim omitted its assignment")
	}
	return response.Assignment, err
}

// FinishRequest is shared by managed workers and the MCP bridge.
type FinishRequest struct {
	Version int64  `json:"version"`
	Status  string `json:"status"`
	Output  any    `json:"output"`
}

// FinishRequest preserves structured output as JSON, including large integers.
func (result Outcome) FinishRequest(version int64, notSent bool) FinishRequest {
	status := map[Status]string{Succeeded: "completed", WaitingInput: "input-required", Failed: "failed", Cancelled: "canceled"}[result.Status]
	req := FinishRequest{Version: version, Status: status, Output: struct{}{}}
	switch {
	case result.Output != nil:
		req.Output = *result.Output
		if json.Valid([]byte(*result.Output)) {
			req.Output = json.RawMessage(*result.Output)
		}
	case result.ToolCall != nil:
		req.Output = map[string]any{"toolCall": result.ToolCall}
	case result.ResultRef != "":
		req.Output = map[string]string{"resultRef": result.ResultRef}
	case notSent:
		req.Output = map[string]string{"dispatchOutcome": "not_sent"}
	}
	return req
}

func (c *NodeClient) finish(ctx context.Context, lease Lease, result Outcome, notSent bool) error {
	return c.attempt(ctx, lease, "/finish", result.FinishRequest(lease.LeaseVersion, notSent), nil)
}

// Model sends a non-streaming Chat Completions request through the Gateway.
// The Gateway selects the model, supplies credentials, and accounts for usage.
func (c *NodeClient) Model(ctx context.Context, lease Lease, requestID string, request json.RawMessage) (json.RawMessage, error) {
	var response json.RawMessage
	err := c.attempt(ctx, lease, "/model", struct {
		LeaseVersion int64           `json:"lease_version"`
		RequestID    string          `json:"request_id"`
		Request      json.RawMessage `json:"request"`
	}{lease.LeaseVersion, requestID, request}, &response)
	return response, err
}

// GrantTool obtains a lease-scoped grant for a registered tool and arguments.
// The domain adapter must consume it and verify the user's access.
func (c *NodeClient) GrantTool(ctx context.Context, lease Lease, callID, toolID string, args json.RawMessage) (ToolGrant, error) {
	var grant ToolGrant
	err := c.attempt(ctx, lease, "/tool-grants", struct {
		LeaseVersion int64           `json:"lease_version"`
		CallID       string          `json:"call_id"`
		ToolID       string          `json:"tool_id"`
		Arguments    json.RawMessage `json:"arguments"`
	}{lease.LeaseVersion, callID, toolID, args}, &grant)
	return grant, err
}

func (c *NodeClient) attempt(ctx context.Context, lease Lease, endpoint string, body, result any, headers ...func(*http.Request)) error {
	if !identifier.MatchString(lease.AttemptID) || lease.LeaseVersion < 1 {
		return errors.New("invalid attempt lease")
	}
	_, _, err := c.post(ctx, "/attempts/"+url.PathEscape(lease.AttemptID)+endpoint, body, result, headers...)
	return err
}

func (c *NodeClient) post(ctx context.Context, path string, body, result any, headers ...func(*http.Request)) (int, http.Header, error) {
	timeout := 5 * time.Second
	if strings.HasSuffix(path, "/model") {
		timeout = 65 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	headers = append(headers, func(req *http.Request) {
		req.Header.Set(modelmeter.AccountingHeader, "1")
	})
	status, responseHeaders, err := postGateway(ctx, &c.client, c.baseURL+c.nodePath+path, c.token, body, result, headers...)
	if status == http.StatusNoContent && path != "/claim" {
		return status, responseHeaders, errors.New("unexpected empty Gateway response")
	}
	return status, responseHeaders, err
}

func postGateway(ctx context.Context, client *http.Client, endpoint, token string, body, result any, headers ...func(*http.Request)) (int, http.Header, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return 0, nil, fmt.Errorf("encode Gateway request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)

	req.Header.Set("Content-Type", "application/json")
	for _, configure := range headers {
		configure(req)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	status := resp.StatusCode
	if status == http.StatusNoContent {
		return status, resp.Header, nil
	}
	if status != http.StatusOK {
		var envelope struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		code := "unexpected_response"
		if json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(&envelope) == nil && identifier.MatchString(envelope.Error.Code) {
			code = envelope.Error.Code
		}
		return status, resp.Header, &APIError{Status: status, Code: code}
	}
	if result == nil {
		_, err := io.Copy(io.Discard, resp.Body)
		return status, resp.Header, err
	}
	decoder := json.NewDecoder(resp.Body)
	if decoder.Decode(result) != nil || decoder.Decode(new(any)) != io.EOF {
		return status, resp.Header, errors.New("invalid Gateway response")
	}
	return status, resp.Header, nil
}
