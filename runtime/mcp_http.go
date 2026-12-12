package runtime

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
	"strings"

	"github.com/whippet/corgi/internal/connector/mcp"
)

const (
	mcpCurrentVersion = "2026-07-28"
	mcpResponseLimit  = 1 << 20
)

// Tool traffic uses the SDK. Only the Manager model extension uses rpc.
type mcpSession struct {
	server     *mcpServer
	tools      *mcp.Session
	protocol   string
	requestID  int
	extensions map[string]any
}

type mcpRequest struct {
	Version string         `json:"jsonrpc"`
	ID      int            `json:"id,omitempty"`
	Method  string         `json:"method"`
	Params  map[string]any `json:"params,omitempty"`
}

func (s *mcpSession) rpc(ctx context.Context, request mcpRequest, result any) error {
	s.requestID++
	request.Version, request.ID = "2.0", s.requestID
	if s.protocol == mcpCurrentVersion {
		if request.Params == nil {
			request.Params = make(map[string]any)
		}
		meta, _ := request.Params["_meta"].(map[string]any)
		if meta == nil {
			meta = make(map[string]any)
		}
		meta["io.modelcontextprotocol/protocolVersion"] = s.protocol
		meta["io.modelcontextprotocol/clientInfo"] = map[string]string{"name": "corgi-runtime", "version": "1"}
		meta["io.modelcontextprotocol/clientCapabilities"] = struct{}{}
		if len(s.extensions) != 0 {
			meta["io.modelcontextprotocol/clientCapabilities"] = map[string]any{"extensions": s.extensions}
		}
		request.Params["_meta"] = meta
	}
	resp, err := s.send(ctx, &request)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		status := &mcpHTTPError{status: resp.StatusCode}
		if s.protocol == mcpCurrentVersion && (resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusNotFound) {
			_, fault := readMCPResponse(resp, s.requestID)
			_ = errors.As(fault, &status.fault)
		}
		return status
	}
	data, err := readMCPResponse(resp, s.requestID)
	if err != nil {
		return err
	}
	if !jsonObject(data) || json.Unmarshal(data, result) != nil {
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

func (s *mcpSession) send(ctx context.Context, message *mcpRequest) (*http.Response, error) {
	data, err := json.Marshal(message)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.server.endpoint, bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("could not prepare MCP request")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Mcp-Method", message.Method)
	req.Header.Set("MCP-Protocol-Version", s.protocol)
	if message.Method == mcpModelChat {
		req.GetBody = nil
	}
	req.Header.Set("Accept", "application/json, text/event-stream")
	if s.server.token != "" {
		req.Header.Set("Authorization", "Bearer "+s.server.token)
	}
	resp, err := s.server.client.Do(req)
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
