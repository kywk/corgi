package workermcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"regexp"
	"slices"
	"sync"
	"unicode/utf8"

	"github.com/whippet/corgi/internal/agentresources"
)

const mcpLegacyVersion = "2025-11-25"

var mcpLegacyVersions = []string{mcpLegacyVersion, "2025-06-18", "2025-03-26"}

const (
	checkInName         = "corgi_worker_check_in"
	claimName           = "corgi_worker_claim"
	statusName          = "corgi_worker_status"
	callToolName        = "corgi_worker_call_tool"
	finishName          = "corgi_worker_finish"
	resourcesLoadedName = "corgi_worker_resources_loaded"
)

type toolDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

var definitions = []toolDefinition{
	{checkInName, "Check in the local worker and reconcile its earlier lease. Offer resource capabilities supported by the host.", inputSchema(map[string]any{
		"agent_resource_capabilities": inputSchema(map[string]any{
			"manifest_versions":       map[string]any{"const": []int{agentresources.PolicyVersion}},
			"content_formats":         map[string]any{"const": []string{agentresources.TextFormat}},
			"max_resolved_text_bytes": map[string]any{"type": "integer", "minimum": 1, "maximum": agentresources.MaxResolveBytes},
			"package_hosts":           map[string]any{"type": "array", "items": idSchema(), "maxItems": 32, "uniqueItems": true},
			"runtime_capabilities": map[string]any{
				"type": "array", "items": map[string]any{"enum": runtimeCapabilityIDs}, "uniqueItems": true,
			},
		}, "manifest_versions", "content_formats", "max_resolved_text_bytes"),
	})},
	{claimName, "Claim at most one task for this session and list its authorized domain tools.", inputSchema(nil)},
	{statusName, "Check the assigned attempt for cancellation, lease expiry or completion.", inputSchema(attemptSchema(), "attempt_id")},
	{callToolName, "Call one authorized domain tool. Retry with the same call ID and arguments.", inputSchema(map[string]any{
		"attempt_id": idSchema(), "call_id": idSchema(), "tool_id": idSchema(), "arguments": map[string]string{"type": "object"},
	}, "attempt_id", "call_id", "tool_id", "arguments")},
	{finishName, "Acknowledge that work has stopped. Send output only for succeeded. When assignment.output_required is true, output must be a string containing one JSON value.", inputSchema(map[string]any{
		"attempt_id": idSchema(), "status": map[string]any{"type": "string", "enum": []string{"succeeded", "failed", "cancelled"}},
		"output": map[string]string{"type": "string"},
	}, "attempt_id", "status")},
	{resourcesLoadedName, "Acknowledge the assigned resource manifest and its policy snapshot before execution.", loadedEventSchema()},
}

func loadedEventSchema() map[string]any {
	schema := inputSchema(map[string]any{
		"attempt_id": idSchema(), "event_id": idSchema(),
		"manifest_sha256":        map[string]string{"type": "string", "pattern": sha256Digest.String()},
		"policy_snapshot_digest": map[string]string{"type": "string", "pattern": sha256Digest.String()},
		"status":                 map[string]any{"type": "string", "enum": []string{"loaded", "failed"}},
		"error_code":             map[string]any{"type": "string", "enum": loadErrorCodes},
	}, "attempt_id", "event_id", "manifest_sha256", "policy_snapshot_digest", "status")
	schema["if"] = map[string]any{"properties": map[string]any{"status": map[string]string{"const": "failed"}}}
	schema["then"] = map[string]any{"required": []string{"error_code"}}
	schema["else"] = map[string]any{"not": map[string]any{"required": []string{"error_code"}}}
	return schema
}

func idSchema() map[string]string {
	return map[string]string{"type": "string", "pattern": identifier.String()}
}

func attemptSchema() map[string]any {
	return map[string]any{"attempt_id": idSchema()}
}

func inputSchema(properties map[string]any, required ...string) map[string]any {
	schema := map[string]any{"type": "object", "additionalProperties": false}
	if len(properties) > 0 {
		schema["properties"] = properties
	}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

type rpcReply struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcFault       `json:"error,omitempty"`
}

type rpcFault struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

var (
	parseError     = &rpcFault{-32700, "Parse error"}
	invalidRPC     = &rpcFault{-32600, "Invalid Request"}
	methodNotFound = &rpcFault{-32601, "Method not found"}
	invalidParams  = &rpcFault{-32602, "Invalid params"}
	internalRPC    = &rpcFault{-32603, "Internal error"}
	notInitialized = &rpcFault{-32002, "Server not initialized"}
	integerID      = regexp.MustCompile(`^-?(0|[1-9][0-9]*)$`)
)

// toolHost answers the MCP tool calls: the bridge itself, or the daemon's view of one attempt.
type toolHost interface {
	invoke(ctx context.Context, name string, raw json.RawMessage) (any, fault)
}

type stdioServer struct {
	bridge toolHost
	ctx    context.Context
	cancel context.CancelFunc
	output *json.Encoder

	requestedInit bool
	initialized   bool
	running       sync.WaitGroup
	mu            sync.Mutex // serializes response writes and the live MCP request IDs
	pending       map[string]context.CancelFunc
	writeFailed   bool
}

func serveStdio(parent context.Context, input io.ReadCloser, output io.Writer, b toolHost) fault {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { input.Close() })
	defer stop()
	s := &stdioServer{bridge: b, ctx: ctx, cancel: cancel, output: json.NewEncoder(output), pending: make(map[string]context.CancelFunc)}
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 4096), maxHTTPBody)
	// A blocked read on a process's stdin is not interrupted by closing it, so the
	// reader runs on its own goroutine and cancellation does not wait for it.
	scanned := make(chan bool, 1)
	go func() {
		for ctx.Err() == nil && scanner.Scan() {
			s.receive(scanner.Bytes())
		}
		scanned <- scanner.Err() != nil && ctx.Err() == nil
	}()
	var readFailed bool
	select {
	case readFailed = <-scanned:
	case <-ctx.Done():
	}
	cancel()
	s.running.Wait()
	if readFailed || s.writeFailed {
		return "stdio_error"
	}
	return ""
}

func (s *stdioServer) receive(line []byte) {
	if !utf8.Valid(line) || !json.Valid(line) {
		s.reply(nil, nil, parseError)
		return
	}
	fields, ok := objectFields(line)
	id := fields["id"]
	method, methodOK := stringField(fields["method"])
	key, validID := requestKey(id)
	if !ok || !methodOK || method == "" || !validID && id != nil || string(fields["jsonrpc"]) != `"2.0"` {
		s.reply(nil, nil, invalidRPC)
		return
	}
	params := fields["params"]
	if id == nil {
		s.notify(method, params)
		return
	}
	switch method {
	case "initialize":
		s.initialize(id, params)
	case "ping":
		s.reply(id, struct{}{}, nil)
	case "tools/list", "tools/call":
		if !s.initialized {
			s.reply(id, nil, notInitialized)
			return
		}
		if method == "tools/list" {
			if params != nil && !isObject(params) {
				s.reply(id, nil, invalidParams)
				return
			}
			s.reply(id, map[string]any{"tools": definitions}, nil)
			return
		}
		s.startCall(id, key, params)
	default:
		s.reply(id, nil, methodNotFound)
	}
}

func (s *stdioServer) initialize(id, params json.RawMessage) {
	if s.requestedInit {
		s.reply(id, nil, invalidRPC)
		return
	}
	fields, ok := objectFields(params)
	version, valid := stringField(fields["protocolVersion"])
	if !ok || !valid || version == "" || !isObject(fields["capabilities"]) || !isObject(fields["clientInfo"]) {
		s.reply(id, nil, invalidParams)
		return
	}
	if !slices.Contains(mcpLegacyVersions, version) {
		version = mcpLegacyVersion
	}
	s.requestedInit = true
	s.reply(id, map[string]any{
		"protocolVersion": version,
		"capabilities":    map[string]any{"tools": struct{}{}},
		"serverInfo":      map[string]string{"name": "corgi-worker-mcp", "version": "1"},
	}, nil)
}

func (s *stdioServer) notify(method string, params json.RawMessage) {
	switch method {
	case "notifications/initialized":
		if s.requestedInit {
			s.initialized = true
		}
	case "notifications/cancelled":
		fields, _ := objectFields(params)
		if key, ok := requestKey(fields["requestId"]); ok {
			s.mu.Lock()
			if cancel := s.pending[key]; cancel != nil {
				cancel()
			}
			s.mu.Unlock()
		}
	}
}

func (s *stdioServer) startCall(id json.RawMessage, key string, params json.RawMessage) {
	fields, ok := objectFields(params)
	name, valid := stringField(fields["name"])
	if !ok || !valid || !slices.ContainsFunc(definitions, func(tool toolDefinition) bool { return tool.Name == name }) {
		s.reply(id, nil, invalidParams)
		return
	}
	for field := range fields {
		if field != "name" && field != "arguments" && (field != "_meta" || !isObject(fields[field])) {
			s.reply(id, nil, invalidParams)
			return
		}
	}
	s.mu.Lock()
	if s.pending[key] != nil {
		s.mu.Unlock()
		s.reply(id, nil, invalidRPC)
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	s.pending[key] = cancel
	s.mu.Unlock()
	s.running.Add(1)
	go func() {
		defer s.running.Done()
		defer cancel()
		value, code := s.bridge.invoke(ctx, name, fields["arguments"])
		if code != "" {
			value = map[string]any{"code": code, "retryable": code.retryable()}
		}
		body, err := json.Marshal(value)
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.pending, key)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			s.write(id, nil, internalRPC)
			return
		}
		s.write(id, map[string]any{
			"isError": code != "", "structuredContent": json.RawMessage(body),
			"content": []map[string]string{{"type": "text", "text": string(body)}},
		}, nil)
	}()
}

func (s *stdioServer) reply(id json.RawMessage, result any, fault *rpcFault) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.write(id, result, fault)
}

func (s *stdioServer) write(id json.RawMessage, result any, fault *rpcFault) {
	if !s.writeFailed && s.output.Encode(rpcReply{"2.0", id, result, fault}) != nil {
		s.writeFailed = true
		s.cancel()
	}
}

func requestKey(id json.RawMessage) (string, bool) {
	if text, ok := stringField(id); ok {
		return "s:" + text, true
	}
	if integerID.Match(id) {
		return "n:" + string(id), true
	}
	return "", false
}

func stringField(raw json.RawMessage) (string, bool) {
	var value string
	if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, &value) != nil {
		return "", false
	}
	return value, true
}

func objectFields(raw json.RawMessage) (map[string]json.RawMessage, bool) {
	if !isObject(raw) {
		return nil, false
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	_, _ = decoder.Token() // isObject already checked the complete JSON value.
	fields := make(map[string]json.RawMessage)
	for decoder.More() {
		token, err := decoder.Token()
		key, ok := token.(string)
		if err != nil || !ok || fields[key] != nil {
			return nil, false
		}
		var value json.RawMessage
		if decoder.Decode(&value) != nil {
			return nil, false
		}
		fields[key] = value
	}
	return fields, true
}

func (b *bridge) invoke(ctx context.Context, name string, raw json.RawMessage) (any, fault) {
	if raw == nil {
		raw = json.RawMessage(`{}`)
	}
	args, ok := objectFields(raw)
	if !ok {
		return nil, invalidRequest
	}
	if name == checkInName {
		if len(args) == 0 {
			return b.checkIn(ctx, nil)
		}
		if offer, ok := parseResourceOffer(args["agent_resource_capabilities"]); len(args) == 1 && ok {
			return b.checkIn(ctx, offer)
		}
		return nil, invalidRequest
	}
	if name == claimName {
		if len(args) != 0 {
			return nil, invalidRequest
		}
		return b.claim(ctx)
	}
	attempt, _ := stringField(args["attempt_id"])
	if !identifier.MatchString(attempt) {
		return nil, invalidRequest
	}
	switch name {
	case resourcesLoadedName:
		if event, ok := parseLoadEvent(args); ok {
			return b.resourcesLoaded(ctx, attempt, event)
		}
	case statusName:
		if len(args) == 1 {
			return b.status(ctx, attempt)
		}
	case callToolName:
		call, _ := stringField(args["call_id"])
		tool, _ := stringField(args["tool_id"])
		if len(args) == 4 && identifier.MatchString(call) && identifier.MatchString(tool) && isObject(args["arguments"]) {
			return b.callTool(ctx, attempt, call, tool, args["arguments"])
		}
	case finishName:
		status, _ := stringField(args["status"])
		if status == "succeeded" {
			if output, ok := stringField(args["output"]); len(args) == 3 && ok {
				return b.finish(ctx, attempt, status, output)
			}
		} else if len(args) == 2 && (status == "failed" || status == "cancelled") {
			return b.finish(ctx, attempt, status, "")
		}
	}
	return nil, invalidRequest
}
