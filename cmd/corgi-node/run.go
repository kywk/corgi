package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/runtime"
)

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
			HTTPClient: &http.Client{Timeout: 30 * time.Second},
			Endpoint:   p.MCP.Endpoint, ProjectKey: projectKey, Token: token, Tools: p.MCP.Tools,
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
