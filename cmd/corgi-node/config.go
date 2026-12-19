package main

import (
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
