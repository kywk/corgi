package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/whippet/corgi/runtime"
)

const (
	mcpCurrentVersion = "2026-07-28"
	mcpLegacyVersion  = "2025-11-25"
	mcpResponseLimit  = 1 << 20
)

var mcpLegacyVersions = []string{mcpLegacyVersion, "2025-06-18", "2025-03-26"}

// Discovery sets the protocol and session ID before tool calls can run concurrently.
type mcpSession struct {
	endpoint    string
	token       string
	client      *http.Client
	protocol    string
	sessionID   string
	requestID   atomic.Int64
	toolHeaders map[string]mcpHeaderBindings
}

type mcpRequest struct {
	Version string         `json:"jsonrpc"`
	ID      int            `json:"id,omitempty"`
	Method  string         `json:"method"`
	Params  map[string]any `json:"params,omitempty"`
	headers http.Header
}

type mcpCapabilities struct {
	Tools json.RawMessage `json:"tools"`
}

func (s *mcpSession) connect(ctx context.Context) error {
	s.protocol = mcpCurrentVersion
	var result struct {
		Supported    []string        `json:"supportedVersions"`
		Capabilities mcpCapabilities `json:"capabilities"`
	}
	err := s.rpc(ctx, mcpRequest{Method: "server/discover"}, &result)
	if err == nil {
		if !slices.Contains(result.Supported, s.protocol) || !isObject(result.Capabilities.Tools) {
			return errors.New("MCP discovery did not advertise the current protocol and tools")
		}
		return nil
	}
	offer := mcpLegacyOffer(err)
	if offer == "" {
		return err
	}
	s.protocol = ""
	return s.initialize(ctx, offer)
}

func mcpLegacyOffer(err error) string {
	var status *mcpHTTPError
	var fault *mcpRPCError
	_ = errors.As(err, &status)
	if errors.As(err, &fault) {
		switch fault.code {
		case -32020, -32021: // Header mismatch or a required client capability.
			return ""
		case -32022: // The server may explicitly advertise legacy revisions only.
			var data struct {
				Supported []string `json:"supported"`
			}
			if json.Unmarshal(fault.data, &data) == nil {
				for _, version := range mcpLegacyVersions {
					if slices.Contains(data.Supported, version) {
						return version
					}
				}
			}
			return ""
		case -32600, -32601:
			if status == nil { // Older servers can reject the probe with a JSON-RPC error over HTTP 200.
				return mcpLegacyVersion
			}
		}
	}
	if status != nil && (status.status == http.StatusBadRequest ||
		fault == nil && (status.status == http.StatusNotFound || status.status == http.StatusMethodNotAllowed)) {
		return mcpLegacyVersion
	}
	return ""
}

func (s *mcpSession) initialize(ctx context.Context, offer string) error {
	params := map[string]any{
		"protocolVersion": offer,
		"capabilities":    struct{}{},
		"clientInfo":      map[string]string{"name": "corgi-worker-mcp", "version": "1"},
	}
	var result struct {
		ProtocolVersion string          `json:"protocolVersion"`
		Capabilities    mcpCapabilities `json:"capabilities"`
	}
	if err := s.rpc(ctx, mcpRequest{Method: "initialize", Params: params}, &result); err != nil {
		return err
	}
	if !slices.Contains(mcpLegacyVersions, result.ProtocolVersion) {
		return errors.New("unsupported MCP protocol version")
	}
	s.protocol = result.ProtocolVersion
	if !isObject(result.Capabilities.Tools) {
		return errors.New("MCP server did not advertise tools")
	}
	return s.notify(ctx, "notifications/initialized", nil)
}

func (s *mcpSession) rpc(ctx context.Context, request mcpRequest, result any) error {
	return s.rpcWithID(ctx, int(s.requestID.Add(1)), request, result)
}

func (s *mcpSession) rpcWithID(ctx context.Context, id int, request mcpRequest, result any) error {
	request.Version, request.ID = "2.0", id
	if s.protocol == mcpCurrentVersion {
		if request.Params == nil {
			request.Params = make(map[string]any)
		}
		meta, _ := request.Params["_meta"].(map[string]any)
		if meta == nil {
			meta = make(map[string]any)
		}
		meta["io.modelcontextprotocol/protocolVersion"] = s.protocol
		meta["io.modelcontextprotocol/clientInfo"] = map[string]string{"name": "corgi-worker-mcp", "version": "1"}
		meta["io.modelcontextprotocol/clientCapabilities"] = struct{}{}
		request.Params["_meta"] = meta
	}
	resp, err := s.send(ctx, http.MethodPost, &request)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		status := &mcpHTTPError{status: resp.StatusCode}
		if s.protocol == mcpCurrentVersion && (resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusNotFound) {
			_, fault := readMCPResponse(resp, id)
			_ = errors.As(fault, &status.fault)
		}
		return status
	}
	if request.Method == "initialize" {
		sessionID := resp.Header.Get("MCP-Session-Id")
		for _, ch := range sessionID {
			if ch < 0x21 || ch > 0x7e {
				return errors.New("invalid MCP session ID")
			}
		}
		s.sessionID = sessionID
	}
	data, err := readMCPResponse(resp, id)
	if err != nil {
		return err
	}
	if !isObject(data) || json.Unmarshal(data, result) != nil {
		return errors.New("invalid MCP response result")
	}
	if s.protocol == mcpCurrentVersion {
		var kind struct {
			Type string `json:"resultType"`
		}
		if json.Unmarshal(data, &kind) != nil || kind.Type != "complete" {
			return errors.New("MCP request did not return a complete result")
		}
	}
	return nil
}

func (s *mcpSession) notify(ctx context.Context, method string, params map[string]any) error {
	resp, err := s.send(ctx, http.MethodPost, &mcpRequest{Version: "2.0", Method: method, Params: params})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		return fmt.Errorf("MCP notification returned HTTP %d", resp.StatusCode)
	}
	return nil
}

func (s *mcpSession) cancelCall(ctx context.Context, id int) {
	if s.protocol == mcpCurrentVersion {
		return // Cancellation closes the request stream in the current HTTP transport.
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	_ = s.notify(ctx, "notifications/cancelled", map[string]any{"requestId": id})
}

func (s *mcpSession) close(ctx context.Context) {
	if s.sessionID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	if resp, err := s.send(ctx, http.MethodDelete, nil); err == nil {
		resp.Body.Close()
	}
}

func (s *mcpSession) send(ctx context.Context, method string, message *mcpRequest) (*http.Response, error) {
	var body io.Reader
	if message != nil {
		data, err := json.Marshal(message)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.endpoint, body)
	if err != nil {
		return nil, errors.New("could not prepare MCP request")
	}
	if message != nil {
		req.Header.Set("Content-Type", "application/json")
		if s.protocol == mcpCurrentVersion {
			req.Header.Set("Mcp-Method", message.Method)
			if name, ok := message.Params["name"].(string); message.Method == "tools/call" && ok {
				req.Header.Set("Mcp-Name", encodeMCPHeader(name))
			}
			for key, values := range message.headers {
				req.Header[key] = values
			}
		}
		// Even transport-level retries must not resend an authorized tool call.
		if message.Method == "tools/call" {
			req.GetBody = nil
		}
	}
	req.Header.Set("Accept", "application/json, text/event-stream")
	if s.token != "" {
		req.Header.Set("Authorization", "Bearer "+s.token)
	}
	if s.protocol != "" {
		req.Header.Set("MCP-Protocol-Version", s.protocol)
	}
	if s.sessionID != "" {
		req.Header.Set("MCP-Session-Id", s.sessionID)
	}
	resp, err := s.client.Do(req)
	if ctx.Err() != nil && err != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, errors.New("MCP HTTP request failed")
	}
	return resp, nil
}

func readMCPResponse(resp *http.Response, id int) (json.RawMessage, error) {
	mediaType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil {
		return nil, errors.New("invalid MCP response content type")
	}
	switch mediaType {
	case "application/json":
		data, err := io.ReadAll(io.LimitReader(resp.Body, mcpResponseLimit+1))
		if err != nil || len(data) > mcpResponseLimit {
			return nil, errors.New("could not read MCP JSON response")
		}
		return decodeMCPResponse(data, id, resp.StatusCode != http.StatusOK)
	case "text/event-stream":
		return readMCPEventStream(resp.Body, id)
	default:
		return nil, errors.New("unsupported MCP response content type")
	}
}

func readMCPEventStream(body io.Reader, id int) (json.RawMessage, error) {
	lines := bufio.NewScanner(io.LimitReader(body, mcpResponseLimit))
	lines.Buffer(make([]byte, 4096), mcpResponseLimit)
	var data bytes.Buffer
	for lines.Scan() {
		line := lines.Text()
		if line != "" {
			field, value, _ := strings.Cut(line, ":")
			if field == "data" {
				data.WriteString(strings.TrimPrefix(value, " "))
				data.WriteByte('\n')
			}
			continue
		}
		if len(bytes.TrimSpace(data.Bytes())) > 0 {
			result, err := decodeMCPResponse(data.Bytes(), id, false)
			if err != nil || result != nil {
				return result, err
			}
		}
		data.Reset()
	}
	return nil, errors.New("MCP event stream ended without a response")
}

func decodeMCPResponse(data []byte, id int, allowMissingErrorID bool) (json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil || string(fields["jsonrpc"]) != `"2.0"` {
		return nil, errors.New("invalid MCP JSON-RPC message")
	}
	if fields["id"] == nil && fields["result"] == nil && fields["error"] == nil {
		var method string
		if json.Unmarshal(fields["method"], &method) == nil && method != "" {
			return nil, nil // Notification on a request's SSE stream.
		}
	}
	result, fault := fields["result"], fields["error"]
	var responseID int
	// A non-2xx HTTP response may carry a protocol error with no request ID.
	missingErrorID := allowMissingErrorID && fault != nil && (fields["id"] == nil || string(fields["id"]) == "null")
	if fields["method"] != nil || !missingErrorID && (json.Unmarshal(fields["id"], &responseID) != nil || responseID != id) {
		return nil, errors.New("MCP response does not match its request")
	}
	if fault != nil && result == nil {
		var rpcError struct {
			Code *int            `json:"code"`
			Data json.RawMessage `json:"data"`
		}
		if json.Unmarshal(fault, &rpcError) == nil && rpcError.Code != nil {
			return nil, &mcpRPCError{code: *rpcError.Code, data: rpcError.Data}
		}
	}
	if result == nil || fault != nil {
		return nil, errors.New("invalid MCP JSON-RPC response")
	}
	return result, nil
}

type mcpRPCError struct {
	code int
	data json.RawMessage
}

func (e *mcpRPCError) Error() string { return fmt.Sprintf("MCP JSON-RPC error %d", e.code) }

type mcpHTTPError struct {
	status int
	fault  *mcpRPCError
}

func (e *mcpHTTPError) Error() string {
	if e.fault != nil {
		return fmt.Sprintf("MCP endpoint returned HTTP %d: %s", e.status, e.fault)
	}
	return fmt.Sprintf("MCP endpoint returned HTTP %d", e.status)
}

func (e *mcpHTTPError) Unwrap() error {
	if e.fault == nil {
		return nil
	}
	return e.fault
}

func (s *mcpSession) discover(ctx context.Context, bindings map[string]runtime.MCPToolBinding) (map[string]toolSpec, fault) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := s.connect(ctx); err != nil {
		return nil, mcpToolFault(err)
	}
	type declaration struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Schema      json.RawMessage `json:"inputSchema"`
	}
	selected := make(map[string]declaration, len(bindings))
	for _, binding := range bindings {
		selected[binding.Name] = declaration{}
	}
	if s.protocol == mcpCurrentVersion {
		s.toolHeaders = make(map[string]mcpHeaderBindings, len(selected))
	}
	cursors := make(map[string]bool)
	cursor := ""
	for page := 0; ; page++ {
		if page >= 32 || cursors[cursor] {
			return nil, toolFailed
		}
		cursors[cursor] = true
		params := make(map[string]any)
		if cursor != "" {
			params["cursor"] = cursor
		}
		var result struct {
			Tools      []declaration `json:"tools"`
			NextCursor string        `json:"nextCursor"`
		}
		if err := s.rpc(ctx, mcpRequest{Method: "tools/list", Params: params}, &result); err != nil {
			return nil, mcpToolFault(err)
		}
		if result.Tools == nil {
			return nil, toolFailed
		}
		for _, tool := range result.Tools {
			previous, wanted := selected[tool.Name]
			if !wanted {
				continue
			}
			var input struct {
				Type string `json:"type"`
			}
			if previous.Schema != nil || json.Unmarshal(tool.Schema, &input) != nil || input.Type != "object" {
				return nil, toolFailed
			}
			if s.protocol == mcpCurrentVersion {
				headers, err := parseMCPHeaderBindings(tool.Schema)
				if err != nil {
					return nil, toolFailed
				}
				s.toolHeaders[tool.Name] = headers
			}
			selected[tool.Name] = tool
		}
		cursor = result.NextCursor
		if cursor == "" {
			break
		}
	}
	tools := make(map[string]toolSpec, len(bindings))
	for id, binding := range bindings {
		tool := selected[binding.Name]
		if tool.Schema == nil {
			return nil, toolFailed
		}
		tools[id] = toolSpec{id, tool.Description, tool.Schema}
	}
	return tools, ""
}

func (s *mcpSession) execute(ctx context.Context, name string, grant runtime.ToolGrant, args json.RawMessage, headers http.Header) (json.RawMessage, fault) {
	if ctx.Err() != nil {
		return nil, staleLease
	}
	request := mcpRequest{
		Method:  "tools/call",
		Params:  map[string]any{"name": name, "arguments": args, "_meta": map[string]any{runtime.MCPGrantMetaKey: grant}},
		headers: headers,
	}
	var result struct {
		Content           json.RawMessage `json:"content,omitempty"`
		StructuredContent json.RawMessage `json:"structuredContent,omitempty"`
		IsError           bool            `json:"isError,omitempty"`
	}
	id := int(s.requestID.Add(1))
	call, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := s.rpcWithID(call, id, request, &result); err != nil {
		if call.Err() != nil {
			s.cancelCall(ctx, id)
		}
		return nil, mcpToolFault(err)
	}
	if result.IsError {
		return nil, toolFailed
	}
	content := bytes.TrimSpace(result.Content)
	if len(content) != 0 && content[0] != '[' || len(content) == 0 && result.StructuredContent == nil ||
		s.protocol != mcpCurrentVersion && result.StructuredContent != nil && !isObject(result.StructuredContent) {
		return nil, toolOutcomeUnknown
	}
	output, err := json.Marshal(result)
	if err != nil {
		return nil, toolOutcomeUnknown
	}
	return output, ""
}

func mcpToolFault(err error) fault {
	var status *mcpHTTPError
	var rpc *mcpRPCError
	if errors.As(err, &status) {
		if status.status == http.StatusUnauthorized || status.status == http.StatusForbidden {
			return policyDenied
		}
		if definitiveFailure(status.status) {
			return toolFailed
		}
		return toolOutcomeUnknown
	}
	if errors.As(err, &rpc) && rpc.code != -32603 {
		return toolFailed
	}
	return toolOutcomeUnknown
}
