package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

// MCPGrantMetaKey is the tools/call _meta key for the consumed Gateway grant.
// The server may use it as identity context only for an authenticated adapter.
const MCPGrantMetaKey = "com.github.whippet.corgi/grant"

// MCPToolBinding maps a Gateway tool ID to an MCP tool and its model alias.
// An empty FunctionName uses Name when it is a valid model function name.
type MCPToolBinding struct {
	Name         string `json:"name"`
	FunctionName string `json:"function_name,omitempty"`
}

// MCPConfig binds one Project to a deployment-owned Streamable HTTP server.
// Token authenticates to that server. ProjectKey is sent only to the Gateway.
type MCPConfig struct {
	Endpoint   string
	Token      string
	ProjectKey string
	Tools      map[string]MCPToolBinding
	HTTPClient *http.Client
}

type mcpServer struct {
	endpoint   string
	token      string
	project    ProjectKey
	projectKey string
	gateway    *NodeClient
	client     http.Client
	tools      map[string]MCPToolBinding
}

// NewMCPChatWorker adds Project-specific MCP bindings to the managed chat loop.
// A configured binding takes precedence over a static tool with the same ID in
// that Project. Other tools continue to use the supplied ToolExecutor.
func NewMCPChatWorker(client *NodeClient, tools []ToolDefinition, execute ToolExecutor, store ResultStore, projects map[ProjectKey]MCPConfig) (Worker, error) {
	w, err := newMCPChatWorker(client, tools, execute, store, projects)
	if err != nil {
		return nil, err
	}
	return w.run, nil
}

func newMCPChatWorker(client *NodeClient, tools []ToolDefinition, execute ToolExecutor, store ResultStore, projects map[ProjectKey]MCPConfig) (*chatWorker, error) {
	w, err := newChatWorker(client, tools, execute, store)
	if err != nil {
		return nil, err
	}
	w.mcp = make(map[ProjectKey]*mcpServer, len(projects))
	for project, config := range projects {
		endpoint, err := url.Parse(config.Endpoint)
		if err != nil || (endpoint.Scheme != "http" && endpoint.Scheme != "https") || endpoint.Hostname() == "" ||
			endpoint.User != nil || endpoint.Fragment != "" || endpoint.RawQuery != "" || endpoint.ForceQuery ||
			!identifier.MatchString(project.ProjectID) || !identifier.MatchString(project.WorkspaceID) || config.ProjectKey == "" ||
			strings.ContainsAny(config.ProjectKey+config.Token, " \t\r\n\x00") || len(config.Tools) == 0 {
			return nil, fmt.Errorf("invalid MCP configuration for project %q", project.ProjectID)
		}
		server := &mcpServer{
			endpoint: endpoint.String(), token: config.Token, project: project, projectKey: config.ProjectKey,
			gateway: client, client: noRedirectClient(config.HTTPClient), tools: make(map[string]MCPToolBinding, len(config.Tools)),
		}
		server.client.Jar = nil
		aliases := make(map[string]bool, len(config.Tools))
		for id, binding := range config.Tools {
			if binding.FunctionName == "" {
				binding.FunctionName = binding.Name
			}
			if !identifier.MatchString(id) || binding.Name == "" || !utf8.ValidString(binding.Name) || utf8.RuneCountInString(binding.Name) > 128 ||
				!functionName.MatchString(binding.FunctionName) || aliases[binding.FunctionName] {
				return nil, fmt.Errorf("invalid MCP tool binding %q for project %q", id, project.ProjectID)
			}
			server.tools[id] = binding
			aliases[binding.FunctionName] = true
		}
		w.mcp[project] = server
	}
	return w, nil
}

func (s *mcpSession) discover(ctx context.Context, bindings map[string]MCPToolBinding) (map[string]ToolDefinition, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := s.connect(ctx); err != nil {
		return nil, fmt.Errorf("connect MCP: %w", err)
	}
	type tool struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		InputSchema json.RawMessage `json:"inputSchema"`
	}
	selected := make(map[string]tool, len(bindings))
	if s.protocol == mcpCurrentVersion {
		s.toolHeaders = make(map[string]mcpHeaderBindings, len(bindings))
	}
	for _, binding := range bindings {
		selected[binding.Name] = tool{}
	}
	cursors := make(map[string]bool)
	cursor := ""
	for page := 0; ; page++ {
		if page >= 32 || cursors[cursor] {
			return nil, errors.New("invalid MCP tools pagination")
		}
		cursors[cursor] = true
		request := mcpRequest{Method: "tools/list", Params: map[string]any{}}
		if cursor != "" {
			request.Params["cursor"] = cursor
		}
		var result struct {
			Tools      []tool `json:"tools"`
			NextCursor string `json:"nextCursor"`
		}
		if err := s.rpc(ctx, request, &result); err != nil {
			return nil, fmt.Errorf("list MCP tools: %w", err)
		}
		if result.Tools == nil {
			return nil, errors.New("invalid MCP tools list")
		}
		for _, tool := range result.Tools {
			if previous, wanted := selected[tool.Name]; wanted {
				var input struct {
					Type string `json:"type"`
				}
				if previous.InputSchema != nil || json.Unmarshal(tool.InputSchema, &input) != nil || input.Type != "object" {
					return nil, fmt.Errorf("invalid or duplicate MCP definition for %q", tool.Name)
				}
				if s.protocol == mcpCurrentVersion {
					headers, err := parseMCPHeaderBindings(tool.InputSchema)
					if err != nil {
						return nil, fmt.Errorf("invalid MCP header schema for %q: %w", tool.Name, err)
					}
					s.toolHeaders[tool.Name] = headers
				}
				selected[tool.Name] = tool
			}
		}
		cursor = result.NextCursor
		if cursor == "" {
			break
		}
	}
	tools := make(map[string]ToolDefinition, len(bindings))
	for id, binding := range bindings {
		tool := selected[binding.Name]
		if tool.InputSchema == nil {
			return nil, fmt.Errorf("configured MCP tool %q was not discovered", binding.Name)
		}
		tools[id] = ToolDefinition{ID: id, Name: binding.FunctionName, Description: tool.Description, Parameters: tool.InputSchema}
	}
	return tools, nil
}

func (s *mcpSession) execute(ctx context.Context, grant ToolGrant, arguments json.RawMessage) (json.RawMessage, error) {
	binding, ok := s.server.tools[grant.ToolID]
	if !ok || grant.ProjectID != s.server.project.ProjectID || grant.WorkspaceID != s.server.project.WorkspaceID {
		return nil, errors.New("tool grant has no MCP binding in this project")
	}
	// Match Gateway's JSON normalization so the server receives the same
	// object that was authorized, without float conversion or duplicate keys.
	var values map[string]any
	decoder := json.NewDecoder(bytes.NewReader(arguments))
	decoder.UseNumber()
	if !jsonObject(arguments) || decoder.Decode(&values) != nil {
		return nil, errors.New("invalid MCP tool arguments")
	}
	arguments, err := json.Marshal(values)
	if err != nil {
		return nil, err
	}
	headers, err := s.toolHeaders[binding.Name].argumentHeaders(values)
	if err != nil {
		return nil, err
	}
	consumed, err := s.consume(ctx, grant, arguments)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	request := mcpRequest{
		Method:  "tools/call",
		Params:  map[string]any{"name": binding.Name, "arguments": arguments, "_meta": map[string]any{MCPGrantMetaKey: consumed}},
		headers: headers,
	}
	var result struct {
		Content           json.RawMessage `json:"content,omitempty"`
		StructuredContent json.RawMessage `json:"structuredContent,omitempty"`
		IsError           bool            `json:"isError,omitempty"`
	}
	callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := s.rpc(callCtx, request, &result); err != nil {
		if callCtx.Err() != nil {
			s.cancelCall(ctx)
		}
		return nil, fmt.Errorf("call MCP tool: %w", err)
	}
	if result.IsError {
		return nil, errors.New("MCP tool reported an error")
	}
	if content := bytes.TrimSpace(result.Content); len(content) > 0 && content[0] != '[' {
		return nil, errors.New("invalid MCP tool result content")
	}
	if result.Content == nil && result.StructuredContent == nil ||
		s.protocol != mcpCurrentVersion && result.StructuredContent != nil && !jsonObject(result.StructuredContent) {
		return nil, errors.New("invalid MCP tool result")
	}
	return json.Marshal(result)
}

func (s *mcpSession) consume(ctx context.Context, grant ToolGrant, arguments json.RawMessage) (ToolGrant, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var consumed ToolGrant
	gateway := s.server.gateway
	status, _, err := postGateway(ctx, &gateway.client, gateway.baseURL+"/tool-grants/"+url.PathEscape(grant.ID)+"/consume",
		s.server.projectKey, grant.UserID, struct {
			Arguments json.RawMessage `json:"arguments"`
		}{arguments}, &consumed)
	if err != nil {
		return ToolGrant{}, fmt.Errorf("consume MCP tool grant: %w", err)
	}
	if status != http.StatusOK || consumed.ID != grant.ID || consumed.ProjectID != grant.ProjectID ||
		consumed.WorkspaceID != grant.WorkspaceID || consumed.UserID != grant.UserID || consumed.TaskID != grant.TaskID ||
		consumed.AttemptID != grant.AttemptID || consumed.ToolID != grant.ToolID ||
		!consumed.ExpiresAt.Equal(grant.ExpiresAt) || !consumed.ExpiresAt.After(time.Now()) {
		return ToolGrant{}, errors.New("consumed grant does not match the MCP tool call")
	}
	return consumed, nil
}
