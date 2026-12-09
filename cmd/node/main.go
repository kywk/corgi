package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/runtime"
)

type config struct {
	GatewayURL    string                   `json:"gateway_url"`
	GatewayCAFile string                   `json:"gateway_ca_file"`
	NodeID        string                   `json:"node_id"`
	Kind          string                   `json:"kind"`
	ModelRoute    runtime.ModelRoute       `json:"model_route"`
	Capacity      int                      `json:"capacity"`
	Capabilities  []string                 `json:"capabilities"`
	ReadyModelIDs []string                 `json:"ready_model_ids"`
	Tools         []runtime.ToolDefinition `json:"tools"`
	Projects      []project                `json:"projects"`
}

type project struct {
	runtime.ProjectKey
	ResultURL string                               `json:"result_url"`
	ToolURLs  map[string]string                    `json:"tool_urls"`
	TokenEnv  string                               `json:"token_env"`
	MCP       *mcpConfig                           `json:"mcp"`
	Models    map[string]runtime.DirectModelConfig `json:"models"`
}

type mcpConfig struct {
	Endpoint      string                            `json:"endpoint"`
	ProjectKeyEnv string                            `json:"project_key_env"`
	TokenEnv      string                            `json:"token_env"`
	Tools         map[string]runtime.MCPToolBinding `json:"tools"`
}

func main() {
	path := flag.String("config", "node.json", "path to deployment-owned node configuration")
	kind := flag.String("kind", "", "require the configured node kind (manager or worker)")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *path, *kind); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, path, expectedKind string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var cfg config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return fmt.Errorf("decode node configuration: %w", err)
	}
	if expectedKind != "" && cfg.Kind != expectedKind {
		return errors.New("configured node kind does not match the launch role")
	}
	directProjects := make(map[runtime.ProjectKey]map[string]runtime.DirectModelConfig)
	mcpProjects := make(map[runtime.ProjectKey]runtime.MCPConfig)
	callbacks := make(map[runtime.ProjectKey]project, len(cfg.Projects))
	gatewayToolsOnly := true
	for _, p := range cfg.Projects {
		id := p.ProjectID
		if p.WorkspaceID == "" || p.ProjectID == "" {
			return errors.New("each project requires workspace_id and project_id")
		}
		if _, dup := callbacks[p.ProjectKey]; dup {
			return fmt.Errorf("duplicate project %q", id)
		}
		callbacks[p.ProjectKey] = p
		if len(p.Models) != 0 {
			if cfg.ModelRoute != runtime.ModelRouteNodeDirect {
				return errors.New("local model bindings require node_direct")
			}
			directProjects[p.ProjectKey] = p.Models
		}
		if !callbackURL(p.ResultURL) {
			return fmt.Errorf("invalid result callback for project %q", id)
		}
		for _, endpoint := range p.ToolURLs {
			gatewayToolsOnly = false
			if !callbackURL(endpoint) {
				return fmt.Errorf("invalid tool callback for project %q", id)
			}
		}
		if p.MCP == nil {
			continue
		}
		for toolID := range p.MCP.Tools {
			if _, exists := p.ToolURLs[toolID]; exists {
				return fmt.Errorf("tool %q has both callback and MCP bindings for project %q", toolID, id)
			}
		}
		projectKey := os.Getenv(p.MCP.ProjectKeyEnv)
		token := os.Getenv(p.MCP.TokenEnv)
		if projectKey == "" || p.MCP.TokenEnv != "" && token == "" {
			return fmt.Errorf("MCP credential is missing for project %q", id)
		}
		mcpProjects[p.ProjectKey] = runtime.MCPConfig{
			Endpoint: p.MCP.Endpoint, ProjectKey: projectKey, Token: token, Tools: p.MCP.Tools,
		}
	}
	node, err := runtime.NewDeploymentNodeClient(cfg.GatewayURL, cfg.NodeID, os.Getenv("GATEWAY_NODE_TOKEN"), cfg.GatewayCAFile)
	if err != nil {
		return err
	}
	domain := domainCallbacks{projects: callbacks, client: http.Client{
		Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	var worker runtime.Worker
	var readyModels []runtime.ProjectReadyModels
	if cfg.ModelRoute == runtime.ModelRouteNodeDirect {
		models, bindingErr := runtime.NewConfiguredDirectModels(directProjects)
		if bindingErr != nil {
			return bindingErr
		}
		readyModels = models.ReadyModels()
		worker, err = runtime.NewDirectChatWorker(node, cfg.Tools, domain.execute, domain.store, mcpProjects, models)
	} else {
		worker, err = runtime.NewMCPChatWorker(node, cfg.Tools, domain.execute, domain.store, mcpProjects)
	}
	if err != nil {
		return err
	}
	runtimeCapabilities := []string{agentresources.LayeredLoad, agentresources.GatewayVerifiedFinish}
	if gatewayToolsOnly {
		// The built-in MCP executor consumes Gateway grants before dispatch.
		runtimeCapabilities = append(runtimeCapabilities, agentresources.GatewayToolsOnly)
	}
	manager, err := runtime.NewManager(node, worker, runtime.ManagerConfig{
		Capacity: cfg.Capacity, Capabilities: cfg.Capabilities, Kind: cfg.Kind, ModelRoute: cfg.ModelRoute,
		ReadyModelIDs: cfg.ReadyModelIDs, ReadyModels: readyModels, RuntimeCapabilities: runtimeCapabilities,
		OnRegistered: func() {
			route := cfg.ModelRoute
			if route == "" {
				route = runtime.ModelRouteGateway
			}
			log.Printf("node registered (node_id=%s model_route=%s)", cfg.NodeID, route)
		},
		OnControlError: func(err error) { log.Print(err) },
	})
	if err != nil {
		return err
	}
	if err := manager.Run(ctx); err != nil {
		return err
	}
	log.Printf("node stopped (node_id=%s)", cfg.NodeID)
	return nil
}

func callbackURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil && u.Fragment == ""
}

type domainCallbacks struct {
	client   http.Client
	projects map[runtime.ProjectKey]project
}

func (d *domainCallbacks) execute(ctx context.Context, grant runtime.ToolGrant, arguments json.RawMessage) (json.RawMessage, error) {
	p := d.projects[runtime.ProjectKey{WorkspaceID: grant.WorkspaceID, ProjectID: grant.ProjectID}]
	return d.post(ctx, p.ToolURLs[grant.ToolID], p.TokenEnv, struct {
		Grant     runtime.ToolGrant `json:"grant"`
		Arguments json.RawMessage   `json:"arguments"`
	}{grant, arguments})
}

func (d *domainCallbacks) store(ctx context.Context, a runtime.Assignment, text string) (string, error) {
	p := d.projects[runtime.ProjectKey{WorkspaceID: a.WorkspaceID, ProjectID: a.ProjectID}]
	data, err := d.post(ctx, p.ResultURL, p.TokenEnv, map[string]string{
		"project_id": a.ProjectID, "workspace_id": a.WorkspaceID, "user_id": a.UserID,
		"task_id": a.TaskID, "attempt_id": a.AttemptID, "output": text,
	})
	if err != nil {
		return "", err
	}
	var output struct {
		ResultRef string `json:"result_ref"`
	}
	if json.Unmarshal(data, &output) != nil || output.ResultRef == "" {
		return "", errors.New("invalid result callback response")
	}
	return output.ResultRef, nil
}

func (d *domainCallbacks) post(ctx context.Context, endpoint, tokenEnv string, payload any) (json.RawMessage, error) {
	if endpoint == "" {
		return nil, errors.New("domain callback is not configured")
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("could not prepare domain callback")
	}
	req.Header.Set("Content-Type", "application/json")
	if tokenEnv != "" {
		token := os.Getenv(tokenEnv)
		if token == "" {
			return nil, errors.New("domain callback credential is missing")
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return nil, errors.New("domain callback failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("domain callback returned HTTP %d", resp.StatusCode)
	}
	const maxSize = 1 << 20
	output, err := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
	if err != nil || len(output) > maxSize || !json.Valid(output) {
		return nil, errors.New("invalid domain callback response")
	}
	return output, nil
}
