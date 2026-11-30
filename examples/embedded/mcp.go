package main

import (
	"crypto/subtle"
	"encoding/json"
	"io"
	"mime"
	"net"
	"net/http"
	"time"

	"github.com/whippet/corgi/runtime"
)

const notesMCPVersion = "2025-11-25"

func startNotesMCP(projectKey string) (runtime.MCPConfig, func(), error) {
	token, err := randomSuffix()
	if err != nil {
		return runtime.MCPConfig{}, nil, err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return runtime.MCPConfig{}, nil, err
	}
	addr := listener.Addr().String()
	server := &http.Server{ReadTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mcp" {
			http.NotFound(w, r)
			return
		}
		if r.Host != addr || r.Header.Get("Origin") != "" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		serveNotesMCP(w, r)
	})}
	go server.Serve(listener)
	return runtime.MCPConfig{
		Endpoint: "http://" + addr + "/mcp", Token: token, ProjectKey: projectKey,
		Tools: map[string]runtime.MCPToolBinding{toolID: {Name: noteName}},
	}, func() { _ = server.Close() }, nil
}

func serveNotesMCP(w http.ResponseWriter, r *http.Request) {
	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || contentType != "application/json" {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return
	}
	var request struct {
		Version string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
		Params  struct {
			Name      string                     `json:"name"`
			Arguments json.RawMessage            `json:"arguments"`
			Meta      map[string]json.RawMessage `json:"_meta"`
		} `json:"params"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if decoder.Decode(&request) != nil || decoder.Decode(new(any)) != io.EOF || request.Version != "2.0" ||
		(request.Method != "initialize" && r.Header.Get("MCP-Protocol-Version") != notesMCPVersion) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if request.ID == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	response := map[string]any{"jsonrpc": "2.0", "id": request.ID}
	switch request.Method {
	case "initialize":
		response["result"] = map[string]any{
			"protocolVersion": notesMCPVersion, "capabilities": map[string]any{"tools": struct{}{}},
			"serverInfo": map[string]string{"name": "embedded-notes", "version": "1"},
		}
	case "tools/list":
		response["result"] = map[string]any{"tools": []map[string]any{{
			"name": notesTool.Name, "description": notesTool.Description, "inputSchema": notesTool.Parameters,
		}}}
	case "tools/call":
		var grant runtime.ToolGrant
		args := request.Params.Arguments
		if request.Params.Name != noteName || json.Unmarshal(request.Params.Meta[runtime.MCPGrantMetaKey], &grant) != nil ||
			grant.ID == "" || grant.TaskID == "" || grant.AttemptID == "" || !grant.ExpiresAt.After(time.Now()) || !noteAccess(grant, args) {
			response["result"] = map[string]any{
				"isError": true, "content": []map[string]string{{"type": "text", "text": "note access denied"}},
			}
			break
		}
		note := welcomeNote()
		text, _ := json.Marshal(note)
		response["result"] = map[string]any{
			"content": []map[string]string{{"type": "text", "text": string(text)}}, "structuredContent": note,
		}
	case "ping":
		response["result"] = struct{}{}
	default:
		response["error"] = map[string]any{"code": -32601, "message": "Method not found"}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(response)
}
