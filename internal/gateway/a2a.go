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
	"slices"
)

const (
	A2APath          = "/a2a"
	A2AAgentCardPath = "/.well-known/agent-card.json"
	a2aVersion       = "1.0"
)

// A2AConfig exposes one company agent assigned to a specific workspace.
type A2AConfig struct {
	PublicURL   string `json:"public_url"`
	ProjectID   string `json:"project_id"`
	WorkspaceID string `json:"workspace_id"`
	AgentID     string `json:"agent_id"`
	Description string `json:"description"`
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
	if !validID(cfg.ProjectID) || !validID(cfg.WorkspaceID) || !validID(cfg.AgentID) || !validLabel(cfg.Description, 4096) {
		return nil, fmt.Errorf("configure a valid A2A project, workspace, agent ID and description")
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("corgi/a2a/page-token/v1"))
	return &a2aAgent{A2AConfig: *cfg, pageKey: mac.Sum(nil)}, nil
}

func a2aAgentCard(op *operation) (reply, error) {
	p, err := op.a2aProject()
	if err != nil {
		return reply{}, err
	}
	a := op.gateway.a2a
	agents, err := op.listCompanyAgents(p, a.WorkspaceID)
	if err != nil {
		return reply{}, err
	}
	i := slices.IndexFunc(agents, func(summary CompanyAgentSummary) bool { return summary.ID == a.AgentID })
	if i < 0 {
		return reply{}, errNotFound
	}
	name := agents[i].Name
	return respond(http.StatusOK, map[string]any{
		"name": name, "description": a.Description, "version": "1.0.0",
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
			"id": a.AgentID, "name": name, "description": a.Description, "tags": []string{a.AgentID},
		}},
	}), nil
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
	decoder := json.NewDecoder(bytes.NewReader(input))
	decoder.DisallowUnknownFields()
	if input[0] != '{' || decoder.Decode(&call) != nil || call.JSONRPC != "2.0" ||
		call.Method == "" || !validA2ARPCID(call.ID) {
		response.Error = &a2aRPCError{-32600, "Invalid JSON-RPC request"}
		writeReply(w, respond(http.StatusOK, response))
		return
	}
	query, queryErr := url.ParseQuery(r.URL.RawQuery)
	versions := query["A2A-Version"]
	version := r.Header.Get("A2A-Version")
	if version == "" {
		version = query.Get("A2A-Version")
	}
	status := http.StatusOK
	switch {
	case queryErr != nil || len(versions) > 1 || len(query) > 0 && (len(query) != 1 || len(versions) != 1):
		response.Error = &a2aRPCError{-32602, "Only one A2A-Version query parameter is supported"}
	case !a2aVersionPattern.MatchString(version):
		response.Error = &a2aRPCError{-32009, "Supported A2A version is 1.0"}
	default:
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
	switch {
	case fault.status == http.StatusUnauthorized || fault.status == http.StatusForbidden:
		code, status = -32000, fault.status
	case fault == errNotFound:
		code, message = -32001, "Task not found"
	case fault == errState:
		code, message = -32004, "Task does not accept input in its current state"
		if method == "CancelTask" {
			code, message = -32002, "Task is not cancelable"
		}
	case fault == errConflict:
		message = "messageId is already in use with different input"
	case fault == errResourcePolicyEmergencyDisabled || fault == errResourceRevoked:
		code, message = -32004, fault.Code
	case fault == errA2APush:
		code = -32003
	case fault == errA2AUnsupported:
		code = -32004
	case fault == errA2AContent:
		code = -32005
	case fault == errA2AMethod:
		code = -32601
	case fault == errA2ATimeout:
		code, status = -32603, fault.status
	}
	return status, &a2aRPCError{code, message}
}
