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

const notesMCPVersion = "2026-07-28"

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
	if decoder.Decode(&request) != nil || decoder.Decode(new(any)) != io.EOF || request.Version != "2.0" || len(request.ID) == 0 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	var version string
	var capabilities map[string]json.RawMessage
	if json.Unmarshal(request.Params.Meta["io.modelcontextprotocol/protocolVersion"], &version) != nil || version == "" ||
		json.Unmarshal(request.Params.Meta["io.modelcontextprotocol/clientCapabilities"], &capabilities) != nil || capabilities == nil {
		writeNotesRPC(w, http.StatusBadRequest, request.ID, "error", map[string]any{"code": -32602, "message": "MCP request metadata is required"})
		return
	}
	if r.Header.Get("MCP-Protocol-Version") != version || r.Header.Get("Mcp-Method") != request.Method ||
		request.Method == "tools/call" && (request.Params.Name == "" || r.Header.Get("Mcp-Name") != request.Params.Name) {
		writeNotesRPC(w, http.StatusBadRequest, request.ID, "error", map[string]any{"code": -32020, "message": "MCP headers do not match the request"})
		return
	}
	if version != notesMCPVersion {
		writeNotesRPC(w, http.StatusBadRequest, request.ID, "error", map[string]any{
			"code": -32022, "message": "Unsupported MCP protocol version",
			"data": map[string]any{"supported": []string{notesMCPVersion}, "requested": version},
		})
		return
	}
	result := map[string]any{
		"resultType": "complete",
		"_meta":      map[string]any{"io.modelcontextprotocol/serverInfo": map[string]string{"name": "embedded-notes", "version": "1"}},
	}
	switch request.Method {
	case "server/discover":
		result["supportedVersions"] = []string{notesMCPVersion}
		result["capabilities"] = map[string]any{"tools": struct{}{}}
	case "tools/list":
		result["tools"] = []map[string]any{{
			"name": notesTool.Name, "description": notesTool.Description, "inputSchema": notesTool.Parameters,
		}}
	case "tools/call":
		var grant runtime.ToolGrant
		args := request.Params.Arguments
		if request.Params.Name != noteName || json.Unmarshal(request.Params.Meta[runtime.MCPGrantMetaKey], &grant) != nil ||
			grant.ID == "" || grant.TaskID == "" || grant.AttemptID == "" || !grant.ExpiresAt.After(time.Now()) || !noteAccess(grant, args) {
			result["isError"] = true
			result["content"] = []map[string]string{{"type": "text", "text": "note access denied"}}
			break
		}
		note := welcomeNote()
		text, _ := json.Marshal(note)
		result["content"] = []map[string]string{{"type": "text", "text": string(text)}}
		result["structuredContent"] = note
	default:
		writeNotesRPC(w, http.StatusNotFound, request.ID, "error", map[string]any{"code": -32601, "message": "Method not found"})
		return
	}
	writeNotesRPC(w, http.StatusOK, request.ID, "result", result)
}

func writeNotesRPC(w http.ResponseWriter, status int, id json.RawMessage, key string, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": id, key: payload})
}
