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
	"time"
)

const (
	mcpProtocolVersion = "2025-11-25"
	mcpResponseLimit   = 1 << 20
)

// A session belongs to one attempt and is used serially by its chat loop.
type mcpSession struct {
	server    *mcpServer
	protocol  string
	sessionID string
	requestID int
}

type mcpRequest struct {
	Version string `json:"jsonrpc"`
	ID      int    `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

func (s *mcpSession) initialize(ctx context.Context) error {
	params := map[string]any{
		"protocolVersion": mcpProtocolVersion,
		"capabilities":    struct{}{},
		"clientInfo":      map[string]string{"name": "corgi-runtime", "version": "1"},
	}
	var result struct {
		ProtocolVersion string `json:"protocolVersion"`
		Capabilities    struct {
			Tools json.RawMessage `json:"tools"`
		} `json:"capabilities"`
	}
	if err := s.rpc(ctx, "initialize", params, &result); err != nil {
		return err
	}
	switch result.ProtocolVersion {
	case mcpProtocolVersion, "2025-06-18", "2025-03-26":
		s.protocol = result.ProtocolVersion
	default:
		return errors.New("unsupported MCP protocol version")
	}
	if !jsonObject(result.Capabilities.Tools) {
		return errors.New("MCP server did not advertise tools")
	}
	return s.notify(ctx, "notifications/initialized", nil)
}

func (s *mcpSession) rpc(ctx context.Context, method string, params, result any) error {
	s.requestID++
	resp, err := s.send(ctx, http.MethodPost, &mcpRequest{"2.0", s.requestID, method, params})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("MCP endpoint returned HTTP %d", resp.StatusCode)
	}
	if method == "initialize" {
		sessionID := resp.Header.Get("MCP-Session-Id")
		for _, ch := range sessionID {
			if ch < 0x21 || ch > 0x7e {
				return errors.New("invalid MCP session ID")
			}
		}
		s.sessionID = sessionID
	}
	data, err := readMCPResponse(resp, s.requestID)
	if err != nil {
		return err
	}
	if !jsonObject(data) || json.Unmarshal(data, result) != nil {
		return errors.New("invalid MCP response result")
	}
	return nil
}

func (s *mcpSession) notify(ctx context.Context, method string, params any) error {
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

func (s *mcpSession) cancelCall(ctx context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	_ = s.notify(ctx, "notifications/cancelled", map[string]int{"requestId": s.requestID})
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
	req, err := http.NewRequestWithContext(ctx, method, s.server.endpoint, body)
	if err != nil {
		return nil, errors.New("could not prepare MCP request")
	}
	if message != nil {
		req.Header.Set("Content-Type", "application/json")
		// Even transport-level retries must not resend an authorized tool call.
		if message.Method == "tools/call" {
			req.GetBody = nil
		}
	}
	req.Header.Set("Accept", "application/json, text/event-stream")
	if s.server.token != "" {
		req.Header.Set("Authorization", "Bearer "+s.server.token)
	}
	if s.protocol != "" {
		req.Header.Set("MCP-Protocol-Version", s.protocol)
	}
	if s.sessionID != "" {
		req.Header.Set("MCP-Session-Id", s.sessionID)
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
		return decodeMCPResponse(data, id)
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
			result, err := decodeMCPResponse(data.Bytes(), id)
			if err != nil || result != nil {
				return result, err
			}
		}
		data.Reset()
	}
	return nil, errors.New("MCP event stream ended without a response")
}

func decodeMCPResponse(data []byte, id int) (json.RawMessage, error) {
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
	var responseID int
	if fields["method"] != nil || json.Unmarshal(fields["id"], &responseID) != nil || responseID != id {
		return nil, errors.New("MCP response does not match its request")
	}
	result, fault := fields["result"], fields["error"]
	if fault != nil && result == nil {
		var rpcError struct {
			Code *int `json:"code"`
		}
		if json.Unmarshal(fault, &rpcError) == nil && rpcError.Code != nil {
			return nil, fmt.Errorf("MCP JSON-RPC error %d", *rpcError.Code)
		}
	}
	if result == nil || fault != nil {
		return nil, errors.New("invalid MCP JSON-RPC response")
	}
	return result, nil
}
