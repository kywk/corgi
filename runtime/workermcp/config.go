package workermcp

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/runtime"
)

var (
	identifier      = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,127}$`)
	resultReference = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:/-]{0,511}$`)
	functionName    = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
)

const maxHTTPBody = 2 << 20

type config struct {
	GatewayURL           string                   `json:"gateway_url"`
	GatewayCA            string                   `json:"gateway_ca_file"`
	NodeID               string                   `json:"node_id"`
	Kind                 string                   `json:"kind"`
	ModelRoute           string                   `json:"model_route"`
	Capacity             int                      `json:"capacity"`
	Capabilities         []string                 `json:"capabilities"`
	StateDir             string                   `json:"state_dir"`
	Tools                []runtime.ToolDefinition `json:"tools"`
	Projects             []projectConfig          `json:"projects"`
	PackageInstallations []packageInstallation    `json:"package_installations"`
	WorkerPools          []poolConfig             `json:"worker_pools"`
	ModelProvider        *modelProviderConfig     `json:"model_provider,omitempty"`

	nodeToken   string
	gatewayHTTP *http.Client
	domainHTTP  *http.Client
	staticTools map[string]toolSpec
}

type modelProviderConfig struct {
	ProviderID string `json:"provider_id"`
	TokenEnv   string `json:"token_env"`
	credential string
	models     []string
	capacity   int
}

// poolConfig is one group of identical worker slots. Worker mode runs a single
// group with one slot; the Manager mode builds on the same structure.
type poolConfig struct {
	PoolID     string     `json:"pool_id"`
	ProviderID string     `json:"provider_id"`
	Model      string     `json:"model"`
	Capacity   int        `json:"capacity"`
	Host       hostConfig `json:"host"`
}

type hostConfig struct {
	Type              string          `json:"type"`
	Command           []string        `json:"command"`
	WorkingDir        string          `json:"working_dir"`
	EnvAllowlist      []string        `json:"env_allowlist"`
	MaxRuntimeSeconds int             `json:"max_runtime_seconds"`
	StopGraceSeconds  int             `json:"stop_grace_seconds"`
	ResourceOffer     json.RawMessage `json:"agent_resource_capabilities"`
	offer             *agentresources.Capabilities
}

type projectConfig struct {
	runtime.ProjectKey
	ResultURL     string            `json:"result_url"`
	TokenEnv      string            `json:"token_env"`
	ToolURLs      map[string]string `json:"tool_urls"`
	MCP           *mcpConfig        `json:"mcp"`
	callbackToken string
}

type mcpConfig struct {
	Endpoint      string                            `json:"endpoint"`
	ProjectKeyEnv string                            `json:"project_key_env"`
	TokenEnv      string                            `json:"token_env"`
	Tools         map[string]runtime.MCPToolBinding `json:"tools"`
	projectKey    string
	token         string
}

func loadConfig(path string, getenv func(string) string) (config, bool) {
	var cfg config
	body, err := os.ReadFile(path)
	if err != nil {
		return cfg, false
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&cfg) != nil || decoder.Decode(new(any)) != io.EOF || !cfg.prepare(getenv) {
		return config{}, false
	}
	return cfg, true
}

func (cfg *config) prepare(getenv func(string) string) bool {
	cfg.GatewayURL = strings.TrimRight(cfg.GatewayURL, "/")
	cfg.nodeToken = getenv("GATEWAY_NODE_TOKEN")
	if !endpointOK(cfg.GatewayURL, false) || !validToken(cfg.nodeToken) || !identifier.MatchString(cfg.NodeID) ||
		!cfg.validShape() || cfg.ModelRoute != "external" || cfg.StateDir == "" ||
		len(cfg.Projects) != 1 || !cfg.validPackageInstallations() {
		return false
	}
	for _, capability := range cfg.Capabilities {
		if !identifier.MatchString(capability) {
			return false
		}
	}
	cfg.staticTools = make(map[string]toolSpec, len(cfg.Tools))
	for _, tool := range cfg.Tools {
		if !identifier.MatchString(tool.ID) || !functionName.MatchString(tool.Name) || !isObject(tool.Parameters) {
			return false
		}
		if _, exists := cfg.staticTools[tool.ID]; exists {
			return false
		}
		cfg.staticTools[tool.ID] = toolSpec{tool.ID, tool.Description, tool.Parameters}
	}
	project := &cfg.Projects[0]
	project.callbackToken = getenv(project.TokenEnv)
	if !identifier.MatchString(project.WorkspaceID) || !identifier.MatchString(project.ProjectID) ||
		!endpointOK(project.ResultURL, true) || project.TokenEnv != "" && !validToken(project.callbackToken) ||
		!project.prepareTools(cfg.staticTools, getenv) {
		return false
	}
	cfg.gatewayHTTP = httpClient(5 * time.Second)
	if cfg.GatewayCA != "" {
		pem, err := os.ReadFile(cfg.GatewayCA)
		if err != nil {
			return false
		}
		roots, err := x509.SystemCertPool()
		if err != nil || !roots.AppendCertsFromPEM(pem) {
			return false
		}
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
		cfg.gatewayHTTP.Transport = transport
	}
	cfg.domainHTTP = httpClient(30 * time.Second)
	return cfg.preparePools() && cfg.prepareModelProvider(getenv)
}

// validShape: a Worker node is one seat, a Manager node up to 64 seats in host groups.
func (cfg config) validShape() bool {
	switch cfg.Kind {
	case "worker":
		return cfg.Capacity == 1
	case "manager":
		return cfg.Capacity >= 1 && cfg.Capacity <= 64 && len(cfg.WorkerPools) > 0
	}
	return false
}

const maxWorkerPools = 16

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

const (
	defaultMaxRuntime = 3600
	defaultStopGrace  = 30
)

// preparePools validates the host groups for serve. Worker mode has one slot.
func (cfg *config) preparePools() bool {
	if len(cfg.WorkerPools) == 0 {
		return true
	}
	if cfg.Kind == "worker" && (len(cfg.WorkerPools) != 1 || cfg.WorkerPools[0].Capacity != 1) ||
		len(cfg.WorkerPools) > maxWorkerPools {
		return false
	}
	seats := 0
	for _, pool := range cfg.WorkerPools {
		seats += pool.Capacity
	}
	if seats > cfg.Capacity {
		return false
	}
	secret := map[string]bool{"GATEWAY_NODE_TOKEN": true, attachEnv: true}
	if cfg.ModelProvider != nil {
		secret[cfg.ModelProvider.TokenEnv] = true
	}
	for _, project := range cfg.Projects {
		secret[project.TokenEnv] = true
		if project.MCP != nil {
			secret[project.MCP.TokenEnv], secret[project.MCP.ProjectKeyEnv] = true, true
		}
	}
	seen := make(map[string]bool)
	for i := range cfg.WorkerPools {
		pool := &cfg.WorkerPools[i]
		host := &pool.Host
		if !identifier.MatchString(pool.PoolID) || seen[pool.PoolID] || pool.Capacity < 1 || pool.Capacity > 64 ||
			(pool.Model == "") != (pool.ProviderID == "") ||
			pool.Model != "" && (!identifier.MatchString(pool.Model) || !identifier.MatchString(pool.ProviderID)) ||
			host.Type != "" && !identifier.MatchString(host.Type) ||
			len(host.Command) == 0 || host.Command[0] == "" || !filepath.IsAbs(host.WorkingDir) {
			return false
		}
		seen[pool.PoolID] = true
		for _, arg := range host.Command {
			if !utf8.ValidString(arg) || strings.ContainsRune(arg, 0) {
				return false
			}
		}
		for _, name := range host.EnvAllowlist {
			if !envName.MatchString(name) || secret[name] {
				return false
			}
		}
		if host.MaxRuntimeSeconds == 0 {
			host.MaxRuntimeSeconds = defaultMaxRuntime
		}
		if host.StopGraceSeconds == 0 {
			host.StopGraceSeconds = defaultStopGrace
		}
		if host.MaxRuntimeSeconds < 1 || host.MaxRuntimeSeconds > 86400 || host.StopGraceSeconds < 1 || host.StopGraceSeconds > 600 {
			return false
		}
		if len(host.ResourceOffer) != 0 {
			offer, ok := parseResourceOffer(host.ResourceOffer)
			if !ok {
				return false
			}
			host.offer = offer
		}
	}
	return true
}

func (cfg config) prepareModelProvider(getenv func(string) string) bool {
	provider := cfg.ModelProvider
	if provider == nil {
		return true
	}
	if cfg.Kind != "manager" || cfg.ModelRoute != "external" || !identifier.MatchString(provider.ProviderID) ||
		!envName.MatchString(provider.TokenEnv) || provider.TokenEnv == "GATEWAY_NODE_TOKEN" || provider.TokenEnv == attachEnv {
		return false
	}
	project := cfg.Projects[0]
	if provider.TokenEnv == project.TokenEnv || project.MCP != nil &&
		(provider.TokenEnv == project.MCP.TokenEnv || provider.TokenEnv == project.MCP.ProjectKeyEnv) {
		return false
	}
	credential := getenv(provider.TokenEnv)
	if !validToken(credential) || credential == cfg.nodeToken {
		return false
	}
	var models []string
	var capacity int
	for _, pool := range cfg.WorkerPools {
		switch pool.ProviderID {
		case "":
		case provider.ProviderID:
			models = append(models, pool.Model)
			capacity += pool.Capacity
		default:
			return false
		}
	}
	slices.Sort(models)
	provider.models, provider.capacity, provider.credential = slices.Compact(models), capacity, credential
	return capacity > 0
}

func (p projectConfig) prepareTools(static map[string]toolSpec, getenv func(string) string) bool {
	for id, endpoint := range p.ToolURLs {
		if _, exists := static[id]; !exists || !endpointOK(endpoint, true) {
			return false
		}
	}
	if p.MCP == nil {
		return true
	}
	mcp := p.MCP
	mcp.projectKey, mcp.token = getenv(mcp.ProjectKeyEnv), getenv(mcp.TokenEnv)
	if !endpointOK(mcp.Endpoint, false) || !validToken(mcp.projectKey) ||
		mcp.TokenEnv != "" && !validToken(mcp.token) || len(mcp.Tools) == 0 {
		return false
	}
	aliases := make(map[string]bool)
	for id, binding := range mcp.Tools {
		alias := binding.FunctionName
		if alias == "" {
			alias = binding.Name
		}
		if !sha256Digest.MatchString(binding.SHA256) || !identifier.MatchString(id) || p.ToolURLs[id] != "" || binding.Name == "" ||
			!utf8.ValidString(binding.Name) || utf8.RuneCountInString(binding.Name) > 128 ||
			!functionName.MatchString(alias) || aliases[alias] {
			return false
		}
		aliases[alias] = true
	}
	return true
}

// resultClient reuses the Gateway CA only for a callback on its HTTPS origin.
func (cfg config) resultClient(endpoint string) *http.Client {
	if cfg.GatewayCA == "" {
		return cfg.domainHTTP
	}
	gateway, gatewayErr := url.Parse(cfg.GatewayURL)
	target, targetErr := url.Parse(endpoint)
	if gatewayErr != nil || targetErr != nil || gateway.Scheme != "https" || target.Scheme != "https" {
		return cfg.domainHTTP
	}
	gatewayHost := strings.TrimSuffix(gateway.Host, ":443")
	targetHost := strings.TrimSuffix(target.Host, ":443")
	if !strings.EqualFold(targetHost, gatewayHost) {
		return cfg.domainHTTP
	}
	client := *cfg.domainHTTP
	client.Transport = cfg.gatewayHTTP.Transport
	return &client
}

func (cfg config) project(workspaceID, projectID string) (projectConfig, bool) {
	p := cfg.Projects[0]
	if p.WorkspaceID != workspaceID || p.ProjectID != projectID {
		return projectConfig{}, false
	}
	return p, true
}

func (cfg config) journalScope() string {
	project := cfg.Projects[0]
	// Bind in-flight result writes to their original deployment, without storing credentials.
	return digest([]byte(strings.Join([]string{cfg.GatewayURL, cfg.NodeID, project.WorkspaceID, project.ProjectID, project.ResultURL}, "\x00")))
}

func endpointOK(raw string, allowQuery bool) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || strings.Contains(raw, "#") ||
		!allowQuery && (u.ForceQuery || u.RawQuery != "") {
		return false
	}
	return u.Scheme == "https" || u.Scheme == "http" &&
		(strings.EqualFold(u.Hostname(), "localhost") || net.ParseIP(u.Hostname()).IsLoopback())
}

func validToken(token string) bool {
	return token != "" && !strings.ContainsAny(token, " \t\r\n\x00")
}

func httpClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
}

func isObject(value json.RawMessage) bool {
	value = bytes.TrimSpace(value)
	return len(value) > 0 && value[0] == '{' && json.Valid(value)
}

func digest(data []byte) string {
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}
