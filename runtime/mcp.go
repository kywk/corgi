package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/whippet/corgi/internal/connector/mcp"
)

// MCPGrantMetaKey is the tools/call _meta key for the consumed Gateway grant.
// The server may use it as identity context only for an authenticated adapter.
const MCPGrantMetaKey = mcp.GrantMetaKey

// MCPToolBinding maps a Gateway tool ID to an MCP tool and its model alias.
// An empty FunctionName uses Name when it is a valid model function name.
type MCPToolBinding = mcp.Binding

// MCPConfig binds one Project to a deployment-owned Streamable HTTP server.
// Token authenticates to that server. ProjectKey is sent only to the Gateway.
type MCPConfig struct {
	Endpoint   string
	Token      string
	ProjectKey string
	Tools      map[string]MCPToolBinding
	HTTPClient *http.Client
}

// ReviewMCPTools discovers deployment candidates without granting execution.
// Inspect Review before pinning SHA256 in the worker and approving it at Gateway.
// The Project key is never needed for review.
func ReviewMCPTools(ctx context.Context, project ProjectKey, cfg MCPConfig) (map[string]MCPToolDefinition, error) {
	session, defs, err := mcp.Discover(ctx, mcp.Config{
		WorkspaceID: project.WorkspaceID, ProjectID: project.ProjectID, Endpoint: cfg.Endpoint,
		Token: cfg.Token, HTTPClient: cfg.HTTPClient, Tools: cfg.Tools,
	})
	if err != nil {
		return nil, err
	}
	defer session.Close()
	return defs, nil
}

type MCPToolDefinition = mcp.Definition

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
			endpoint: config.Endpoint, token: config.Token, project: project, projectKey: config.ProjectKey,
			gateway: client, client: noRedirectClient(config.HTTPClient), tools: make(map[string]MCPToolBinding, len(config.Tools)),
		}
		server.client.Jar = nil
		aliases := make(map[string]bool, len(config.Tools))
		for id, binding := range config.Tools {
			if binding.FunctionName == "" {
				binding.FunctionName = binding.Name
			}
			if !resourceDigest.MatchString(binding.SHA256) || !identifier.MatchString(id) || binding.Name == "" || !utf8.ValidString(binding.Name) || utf8.RuneCountInString(binding.Name) > 128 ||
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
	server := s.server
	session, defs, err := mcp.Discover(ctx, mcp.Config{
		WorkspaceID: server.project.WorkspaceID, ProjectID: server.project.ProjectID,
		Endpoint: server.endpoint, Token: server.token, HTTPClient: &server.client, Tools: bindings,
	})
	if err != nil {
		return nil, err
	}
	s.tools = session
	tools := make(map[string]ToolDefinition, len(defs))
	for id, d := range defs {
		tools[id] = ToolDefinition{ID: id, Name: bindings[id].FunctionName, Description: d.Description, Parameters: d.Parameters}
	}
	return tools, nil
}

func (s *mcpSession) close(context.Context) {
	if s.tools != nil {
		s.tools.Close()
	}
}

func (s *mcpSession) execute(ctx context.Context, grant ToolGrant, arguments json.RawMessage) (json.RawMessage, error) {
	return s.tools.Call(ctx, mcp.Grant(grant), arguments, s.consume)
}

func (s *mcpSession) consume(ctx context.Context, grant mcp.Grant, arguments json.RawMessage, digest string) (mcp.Grant, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var consumed mcp.Grant
	gateway := s.server.gateway
	status, _, err := postGateway(ctx, &gateway.client, gateway.baseURL+"/tool-grants/"+url.PathEscape(grant.ID)+"/consume",
		s.server.projectKey, grant.UserID, struct {
			Arguments json.RawMessage `json:"arguments"`
			Digest    string          `json:"binding_sha256"`
		}{arguments, digest}, &consumed)
	if err != nil {
		return mcp.Grant{}, fmt.Errorf("consume MCP tool grant: %w", err)
	}
	if status != http.StatusOK {
		return mcp.Grant{}, errors.New("MCP grant consumption denied")
	}
	return consumed, nil
}
