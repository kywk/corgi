package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/whippet/corgi/internal/agentchat"
)

var functionName = agentchat.FunctionName
var errWorkbenchModelNotSent = errors.New("Workbench model request was confirmed not sent")

type ToolDefinition struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

// ToolExecutor sends a grant and the original arguments to the trusted domain
// adapter. The adapter must consume the grant and verify current domain access
// before executing the tool, and complete cleanup before returning.
type ToolExecutor func(context.Context, ToolGrant, json.RawMessage) (json.RawMessage, error)

// ResultStore persists the task output in host-owned storage. Its reference is
// submitted to Gateway and exposed solely through the task owner's task view.
type ResultStore func(context.Context, Assignment, string) (string, error)

type chatWorker struct {
	client  *NodeClient
	tools   map[string]ToolDefinition
	execute ToolExecutor
	store   ResultStore
	mcp     map[ProjectKey]*mcpServer
	direct  *DirectModels
}

// NewChatWorker runs a model/tool loop using the Gateway's managed model path.
// The deployment supplies tool descriptions and trusted execution adapters.
func NewChatWorker(client *NodeClient, tools []ToolDefinition, execute ToolExecutor, store ResultStore) (Worker, error) {
	w, err := newChatWorker(client, tools, execute, store)
	if err != nil {
		return nil, err
	}
	return w.run, nil
}

// NewDirectChatWorker runs the managed chat loop with Project-local provider
// bindings. Run it with Manager for lease renewal and receipt reconciliation.
func NewDirectChatWorker(client *NodeClient, tools []ToolDefinition, execute ToolExecutor, store ResultStore,
	projects map[ProjectKey]MCPConfig, models *DirectModels) (Worker, error) {
	if models == nil {
		return nil, errors.New("direct chat worker requires local model bindings")
	}
	w, err := newMCPChatWorker(client, tools, execute, store, projects)
	if err != nil {
		return nil, err
	}
	w.direct = models
	return w.run, nil
}

func newChatWorker(client *NodeClient, tools []ToolDefinition, execute ToolExecutor, store ResultStore) (*chatWorker, error) {
	if client == nil || store == nil || len(tools) > 0 && execute == nil {
		return nil, errors.New("invalid chat worker configuration")
	}
	w := chatWorker{client: client, tools: make(map[string]ToolDefinition, len(tools)), execute: execute, store: store}
	names := make(map[string]bool, len(tools))
	for _, tool := range tools {
		if !identifier.MatchString(tool.ID) || !functionName.MatchString(tool.Name) || !jsonObject(tool.Parameters) || names[tool.Name] {
			return nil, errors.New("invalid or duplicate tool definition")
		}
		if _, exists := w.tools[tool.ID]; exists {
			return nil, errors.New("duplicate tool ID")
		}
		tool.Parameters = bytes.Clone(tool.Parameters)
		w.tools[tool.ID] = tool
		names[tool.Name] = true
	}
	return &w, nil
}

type (
	chatMessage = agentchat.Message
	chatRequest = agentchat.Request
	chatChoice  = agentchat.Choice
)

func (w chatWorker) run(ctx context.Context, a Assignment) (Outcome, error) {
	if a.ModelID == "" || a.ModelRequests < 1 {
		return Outcome{}, errors.New("task has no managed model")
	}
	var model directModel
	if w.direct != nil {
		if !identifier.MatchString(a.AttemptID) || a.LeaseVersion < 1 {
			return Outcome{}, errors.New("invalid attempt lease")
		}
		if a.ModelRoute != ModelRouteNodeDirect {
			return Outcome{}, w.client.directModelError(a.Lease, "model-0", "model_route_mismatch", 0)
		}
		model = w.direct.projects[ProjectKey{a.WorkspaceID, a.ProjectID}][a.ModelID]
		if model.primary.endpoint == "" || model.primary.credential == w.client.token {
			return Outcome{}, w.client.directModelError(a.Lease, "model-0", "model_not_ready", 0)
		}
	} else if a.ModelRoute != "" && a.ModelRoute != ModelRouteGateway {
		return Outcome{}, errors.New("assignment does not allow the Gateway model route")
	}
	if w.direct != nil || a.HasAgentResources() {
		if a.CancelRequested {
			return Outcome{Status: Cancelled}, nil
		}
		if a.PolicyResources != nil && a.preparedRequest == nil {
			return Outcome{}, errors.New("policy assignment requires managed resource activation")
		}
		if _, managed := ctx.Value(leaseGuardKey{}).(*leaseGuard); !managed {
			var cancel context.CancelFunc
			ctx, cancel = context.WithDeadline(ctx, a.ExpiresAt)
			defer cancel()

		}
	}
	var request chatRequest
	var err error
	if a.preparedRequest != nil {
		request = *a.preparedRequest
	} else {
		request, err = a.newChatRequest()
		if err != nil {
			return Outcome{}, err
		}
	}
	var session *mcpSession
	var discovered map[string]ToolDefinition
	if server := w.mcp[ProjectKey{a.WorkspaceID, a.ProjectID}]; server != nil {
		bindings := make(map[string]MCPToolBinding)
		for _, id := range a.Tools {
			if binding, ok := server.tools[id]; ok {
				bindings[id] = binding
			}
		}
		if len(bindings) > 0 {
			session = &mcpSession{server: server}
			defer session.close(ctx)
			discovered, err = session.discover(ctx, bindings)
			if err != nil {
				return Outcome{}, err
			}
		}
	}
	registeredIDs := make(map[string]string, len(a.Tools))
	allowed := make(map[string]agentchat.ToolHandler, len(a.Tools))
	for _, id := range a.Tools {
		definition, registered := discovered[id]
		execute := w.execute
		if registered {
			execute = session.execute
		} else {
			definition, registered = w.tools[id]
		}
		if !registered {
			return Outcome{}, errors.New("task tool has no configured executor")
		}
		if other := registeredIDs[definition.Name]; other != "" && other != id {
			return Outcome{}, errors.New("task tools use the same function name")
		}
		request.AddTool(agentchat.ToolDefinition(definition))
		registeredIDs[definition.Name] = id
		allowed[definition.Name] = func(ctx context.Context, round int64, index int, arguments json.RawMessage) (string, error) {
			callID := fmt.Sprintf("call-%d-%d", round, index)
			return w.callTool(ctx, a, callID, id, arguments, execute)
		}
	}

	result, err := agentchat.Run(ctx, request, a.ModelRequests, allowed, func(ctx context.Context, round int64, request chatRequest, decode agentchat.Decode) (chatChoice, error) {
		requestID := "model-" + strconv.FormatInt(round, 10)
		if w.direct != nil {
			return w.direct.complete(ctx, w.client, a.Lease, model, requestID, request, decode)
		}
		return w.gatewayCompletion(ctx, a.Lease, requestID, request, decode)
	})
	if err != nil {
		if w.direct == nil && hasCode(err, "workbench_model_not_sent") {
			return Outcome{}, errWorkbenchModelNotSent
		}
		return Outcome{}, err
	}
	if a.RequiresOutput() {
		if !a.ValidOutput(result) {
			return Outcome{}, errors.New("invalid Gateway result candidate")
		}
		return Outcome{Status: Succeeded, Output: &result}, nil
	}
	ref, err := w.store(ctx, a, result)
	if err != nil {
		return Outcome{}, err
	}
	if !resultReference.MatchString(ref) {
		return Outcome{}, errors.New("invalid stored result reference")
	}
	return Outcome{Status: Succeeded, ResultRef: ref}, nil
}

// RequiresOutput reports whether success must bypass the host result store.
func (a Assignment) RequiresOutput() bool {
	return a.OutputRequired || a.GatewayVerified()
}

// ValidOutput additionally requires a JSON value for published tasks.
func (a Assignment) ValidOutput(output string) bool {
	return ValidGatewayOutput(output) && (!a.OutputRequired || json.Valid([]byte(output)))
}

func (a Assignment) newChatRequest() (chatRequest, error) {
	input := agentchat.Input{
		Background: a.Background, DomainInstructions: a.DomainInstructions, Skills: a.Skills, Input: a.Input,
		ResumeInput: a.ResumeInput, PriorResultRef: a.PriorResultRef,
	}
	var request chatRequest
	var err error
	if a.PolicyResources != nil {
		request, err = agentchat.NewPolicyResourceRequest(input, a.PolicyResources)
	} else {
		request, err = agentchat.NewRequest(a.Harness, input)
	}
	if err == nil && a.OutputRequired {
		*request.Messages[0].Content += "\n\nReturn the final result as one valid JSON value without Markdown fences."
	}
	return request, err
}

func (w chatWorker) gatewayCompletion(ctx context.Context, lease Lease, requestID string, request chatRequest,
	decode func([]byte) (chatChoice, error)) (chatChoice, error) {
	payload, err := json.Marshal(request)
	if err != nil {
		return chatChoice{}, err
	}
	response, err := w.client.Model(ctx, lease, requestID, payload)
	if err != nil {
		return chatChoice{}, err
	}
	return decode(response)
}

func (w chatWorker) callTool(ctx context.Context, a Assignment, callID, toolID string, arguments json.RawMessage, execute ToolExecutor) (string, error) {
	grant, err := w.client.GrantTool(ctx, a.Lease, callID, toolID, arguments)
	if err != nil {
		return "", err
	}
	if !identifier.MatchString(grant.ID) || !grant.ExpiresAt.After(time.Now()) || grant.TaskID != a.TaskID || grant.AttemptID != a.AttemptID ||
		grant.ProjectID != a.ProjectID || grant.WorkspaceID != a.WorkspaceID || grant.UserID != a.UserID || grant.ToolID != toolID {
		return "", errors.New("tool grant does not match the assignment")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	output, err := execute(ctx, grant, arguments)
	if err != nil {
		return "", err
	}
	if !json.Valid(output) {
		return "", errors.New("invalid tool output")
	}
	return string(output), nil
}

func jsonObject(value json.RawMessage) bool {
	return agentchat.JSONObject(value)
}
