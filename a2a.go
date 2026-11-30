package gateway

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"regexp"
)

const (
	A2APath          = "/a2a"
	A2AAgentCardPath = "/.well-known/agent-card.json"
	a2aVersion       = "1.0"
)

// A2AConfig exposes one logical capability through the Gateway's existing task policy.
type A2AConfig struct {
	PublicURL     string   `json:"public_url"`
	ProjectID     string   `json:"project_id"`
	WorkspaceID   string   `json:"workspace_id"`
	Capability    string   `json:"capability"`
	Name          string   `json:"name"`
	Description   string   `json:"description"`
	Tools         []string `json:"tools"`
	ModelID       string   `json:"model_id"`
	ModelRequests int64    `json:"model_requests"`
}

type a2aAgent struct {
	A2AConfig
	pageKey []byte
}

func newA2AAgent(cfg *A2AConfig, key []byte) (*a2aAgent, error) {
	if cfg == nil {
		return nil, nil
	}
	u, err := url.Parse(cfg.PublicURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, fmt.Errorf("configure an absolute A2A public URL without credentials, query or fragment")
	}
	if !validID(cfg.ProjectID) || !validID(cfg.WorkspaceID) || !validID(cfg.Capability) ||
		!validLabel(cfg.Name, 256) || !validLabel(cfg.Description, 4096) {
		return nil, fmt.Errorf("configure a valid A2A project, workspace, capability, name and description")
	}
	tools, err := ids(cfg.Tools)
	if err != nil || cfg.ModelRequests < 0 || (cfg.ModelID == "") != (cfg.ModelRequests == 0) ||
		(cfg.ModelID != "" && !validID(cfg.ModelID)) {
		return nil, fmt.Errorf("configure valid A2A tools or a model ID with a positive request limit")
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("corgi/a2a/page-token/v1"))
	agent := &a2aAgent{A2AConfig: *cfg, pageKey: mac.Sum(nil)}
	agent.Tools = tools
	return agent, nil
}

func (a *a2aAgent) agentCard(w http.ResponseWriter, _ *http.Request) {
	writeReply(w, respond(http.StatusOK, map[string]any{
		"name": a.Name, "description": a.Description, "version": "1.0.0",
		"supportedInterfaces": []map[string]string{{
			"url": a.PublicURL, "protocolBinding": "JSONRPC", "protocolVersion": a2aVersion,
		}},
		"capabilities": map[string]bool{"streaming": false, "pushNotifications": false, "extendedAgentCard": false},
		"securitySchemes": map[string]any{
			"projectBearer": map[string]any{"httpAuthSecurityScheme": map[string]string{
				"scheme": "Bearer", "description": "Corgi Project key with a trusted X-Gateway-User-ID header",
			}},
		},
		"securityRequirements": []map[string]any{{"schemes": map[string]any{"projectBearer": map[string]any{"list": []string{}}}}},
		"defaultInputModes":    []string{"text/plain", "application/json"},
		"defaultOutputModes":   []string{"application/json"},
		"skills": []map[string]any{{
			"id": a.Capability, "name": a.Name, "description": a.Description, "tags": []string{a.Capability},
		}},
	}))
}

type a2aRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type a2aRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type a2aRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *a2aRPCError    `json:"error,omitempty"`
}

var (
	a2aVersionPattern = regexp.MustCompile(`^1\.0(\.[0-9]+)?$`)
	errA2AUnsupported = &apiError{400, "a2a_unsupported", "Operation not supported"}
	errA2AContent     = &apiError{400, "a2a_content", "Content type not supported"}
	errA2APush        = &apiError{400, "a2a_push", "Push notifications not supported"}
	errA2AMethod      = &apiError{400, "a2a_method", "Method not found"}
	errA2ATimeout     = &apiError{504, "a2a_timeout", "Timed out waiting for task state"}
)

func (g *Gateway) handleA2A(w http.ResponseWriter, r *http.Request) {
	response := a2aRPCResponse{JSONRPC: "2.0", ID: json.RawMessage("null")}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		response.Error = &a2aRPCError{-32600, "Expected Content-Type application/json"}
		writeReply(w, respond(http.StatusUnsupportedMediaType, response))
		return
	}
	var body []byte
	if r.Body != nil {
		limited := http.MaxBytesReader(w, r.Body, requestLimit)
		defer limited.Close()
		body, err = io.ReadAll(limited)
		if err != nil {
			response.Error = &a2aRPCError{-32700, "Could not read JSON body or body exceeds 1 MiB"}
			status := http.StatusBadRequest
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				status = http.StatusRequestEntityTooLarge
			}
			writeReply(w, respond(status, response))
			return
		}
	}
	input := bytes.TrimSpace(body)
	if !json.Valid(input) {
		response.Error = &a2aRPCError{-32700, "Invalid JSON payload"}
		writeReply(w, respond(http.StatusOK, response))
		return
	}
	var call a2aRPCRequest
	if input[0] != '{' || json.Unmarshal(input, &call) != nil || call.JSONRPC != "2.0" ||
		call.Method == "" || !validA2ARPCID(call.ID) {
		response.Error = &a2aRPCError{-32600, "Invalid JSON-RPC request"}
		writeReply(w, respond(http.StatusOK, response))
		return
	}
	version := r.Header.Get("A2A-Version")
	if version == "" {
		version = r.URL.Query().Get("A2A-Version")
	}
	status := http.StatusOK
	if !a2aVersionPattern.MatchString(version) {
		response.Error = &a2aRPCError{-32009, "Supported A2A version is 1.0"}
	} else {
		r.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }
		r.Body, _ = r.GetBody()
		result, err := g.a2aCall(r, call)
		if err == nil {
			response.Result = result
		} else {
			status, response.Error = a2aCallError(call.Method, err)
			if status == http.StatusUnauthorized {
				w.Header().Set("WWW-Authenticate", "Bearer")
			}
		}
	}
	if len(call.ID) == 0 {
		if status == http.StatusOK {
			status = http.StatusNoContent
		}
		writeReply(w, respond(status, nil))
		return
	}
	response.ID = call.ID
	writeReply(w, respond(status, response))
}

func validA2ARPCID(id json.RawMessage) bool {
	return len(id) == 0 || id[0] == '"' || id[0] == '-' || (id[0] >= '0' && id[0] <= '9') || bytes.Equal(id, []byte("null"))
}

func a2aCallError(method string, err error) (int, *a2aRPCError) {
	var fault *apiError
	if !errors.As(err, &fault) {
		log.Printf("gateway: A2A %s failed (%T)", method, err)
		return http.StatusOK, &a2aRPCError{-32603, "Internal error"}
	}
	code, status, message := -32602, http.StatusOK, fault.Message
	switch fault {
	case errUnauthenticated, errForbidden, errPolicy:
		code, status = -32000, fault.status
	case errNotFound:
		code, message = -32001, "Task not found"
	case errState:
		code, message = -32004, "Task does not accept input in its current state"
		if method == "CancelTask" {
			code, message = -32002, "Task is not cancelable"
		}
	case errConflict:
		message = "messageId is already in use with different input"
	case errA2APush:
		code = -32003
	case errA2AUnsupported:
		code = -32004
	case errA2AContent:
		code = -32005
	case errA2AMethod:
		code = -32601
	case errA2ATimeout:
		code, status = -32603, fault.status
	}
	return status, &a2aRPCError{code, message}
}

func decodeA2AParams(raw json.RawMessage, dst any) error {
	if len(raw) == 0 {
		return nil
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if raw[0] != '{' || d.Decode(dst) != nil {
		return invalid("Expected a valid params object")
	}
	return nil
}
