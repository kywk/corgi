package main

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
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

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
	Projects             map[string]projectConfig `json:"projects"`
	PackageInstallations []packageInstallation    `json:"package_installations"`

	nodeToken   string
	gatewayHTTP *http.Client
	domainHTTP  *http.Client
	staticTools map[string]toolSpec
}

type projectConfig struct {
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
		cfg.Kind != "worker" || cfg.ModelRoute != "external" || cfg.Capacity != 1 || cfg.StateDir == "" ||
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
	for id, project := range cfg.Projects {
		project.callbackToken = getenv(project.TokenEnv)
		if !identifier.MatchString(id) || !endpointOK(project.ResultURL, true) ||
			project.TokenEnv != "" && !validToken(project.callbackToken) || !project.prepareTools(cfg.staticTools, getenv) {
			return false
		}
		cfg.Projects[id] = project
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
	return true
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
		if !identifier.MatchString(id) || p.ToolURLs[id] != "" || binding.Name == "" ||
			!utf8.ValidString(binding.Name) || utf8.RuneCountInString(binding.Name) > 128 ||
			!functionName.MatchString(alias) || aliases[alias] {
			return false
		}
		aliases[alias] = true
	}
	return true
}

func (cfg config) journalScope() string {
	for id, project := range cfg.Projects {
		// Bind in-flight result writes to their original deployment, without storing credentials.
		return digest([]byte(strings.Join([]string{cfg.GatewayURL, cfg.NodeID, id, project.ResultURL}, "\x00")))
	}
	return ""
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
