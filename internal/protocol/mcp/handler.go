// Package mcp exposes the caller's publications through stateless Streamable HTTP.
package mcp

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/whippet/corgi/internal/artifact"
	"github.com/whippet/corgi/internal/protocol"
)

const version = "2026-07-28"

type adapter struct{ protocol.TargetService }

// Handler is scoped to the authenticated Service supplied by the gateway.
func Handler(s protocol.TargetService) http.Handler {
	caps := &sdk.ServerCapabilities{Tools: &sdk.ToolCapabilities{}}
	caps.AddExtension(tasksExtension, nil)
	server := sdk.NewServer(&sdk.Implementation{Name: "Corgi", Version: "1.0.0-rc.1"}, &sdk.ServerOptions{
		Capabilities: caps, SupportedProtocolVersions: []string{version},
	})
	a := adapter{s}
	server.AddReceivingMiddleware(a.tools)
	for _, method := range []string{"tasks/get", "tasks/update", "tasks/cancel"} {
		err := sdk.AddReceivingCustomMethod(server, method, func(ctx context.Context, _ *sdk.ServerSession, p *taskParams) (*taskResult, error) {
			return a.task(ctx, method, p)
		})
		if err != nil {
			panic(err) // A collision with a built-in method is a programming error.
		}
	}
	return sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return server }, &sdk.StreamableHTTPOptions{Stateless: true})
}

// Resolve individual calls separately from discovery. SDK ToolHandler only returns CallToolResult,
// so use receiving middleware for the polymorphic CreateTaskResult as well.
func (a adapter) tools(next sdk.MethodHandler) sdk.MethodHandler {
	return func(ctx context.Context, method string, r sdk.Request) (sdk.Result, error) {
		if method != "tools/list" && method != "tools/call" {
			return next(ctx, method, r)
		}
		if !sdk.HasParams(r) || r.GetParams().GetMeta()[sdk.MetaKeyProtocolVersion] != version {
			return nil, rpcError(protocol.ErrInvalid)
		}
		tasks := negotiated(r.GetParams())
		if method == "tools/call" {
			return a.callTool(ctx, r.(*sdk.CallToolRequest), tasks)
		}
		return a.listTools(ctx, r.(*sdk.ListToolsRequest), tasks)
	}
}

func (a adapter) callTool(ctx context.Context, req *sdk.CallToolRequest, tasks bool) (sdk.Result, error) {
	name := req.Params.Name
	if name == "" {
		return nil, rpcError(protocol.ErrMissing)
	}
	pub, err := a.Resolve(ctx, protocol.Target{Tool: name, Action: "invoke"})
	if err != nil {
		return nil, rpcError(err)
	}
	if pub.ToolName != name || pub.InputRequired && !tasks {
		return nil, rpcError(protocol.ErrMissing)
	}
	return a.call(ctx, req, pub, tasks)
}

func (a adapter) listTools(ctx context.Context, req *sdk.ListToolsRequest, tasks bool) (sdk.Result, error) {
	if req.Params.Cursor != "" {
		return nil, rpcError(protocol.ErrInvalid)
	}
	pubs, err := a.Discover(ctx, "")
	if err != nil {
		return nil, rpcError(err)
	}
	list := &sdk.ListToolsResult{Tools: []*sdk.Tool{}}
	for _, p := range pubs {
		if p.ToolName == "" || p.InputRequired && !tasks {
			continue
		}
		list.Tools = append(list.Tools, &sdk.Tool{Name: p.ToolName, Description: p.Capability, InputSchema: p.Input, OutputSchema: p.Output})
	}
	return list, nil
}

func rpcError(err error) error {
	switch {
	case errors.Is(err, protocol.ErrMissing), errors.Is(err, protocol.ErrDenied), errors.Is(err, protocol.ErrAuth):
		return &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "Not found"}
	case errors.Is(err, protocol.ErrInvalid), errors.Is(err, protocol.ErrState):
		return &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "Invalid parameters"}
	default:
		return &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: "Operation failed"}
	}
}

func validInput(raw, input json.RawMessage) bool {
	var schema jsonschema.Schema
	if json.Unmarshal(raw, &schema) != nil || schema.Type != "object" {
		return false
	}
	resolved, err := schema.Resolve(nil)
	return err == nil && artifact.ValidateJSON(resolved, input) == nil
}

func (a adapter) call(ctx context.Context, req *sdk.CallToolRequest, p protocol.Publication, tasks bool) (sdk.Result, error) {
	input := req.Params.Arguments
	if len(input) == 0 {
		input = json.RawMessage("{}")
	}
	if !validInput(p.Input, input) {
		return toolError("Invalid tool arguments"), nil
	}
	t, err := a.Send(ctx, protocol.Message{Resolution: p.Resolution, Resolved: p.Resolved, Alias: p.Alias, MessageID: rand.Text(), Input: input})
	if err != nil {
		return nil, rpcError(err)
	}
	var progress float64
	notify := func(t protocol.Task) error {
		token := req.Params.GetProgressToken()
		if token == nil {
			return nil
		}
		progress++
		return req.Session.NotifyProgress(ctx, &sdk.ProgressNotificationParams{ProgressToken: token, Progress: progress, Message: t.Status})
	}
	if tasks {
		// Progress is advisory. A missed notification must not hide a durable task ID.
		_ = notify(t)
		return snapshot(t, "task"), nil
	}
	// Send only returns metadata, even if execution has already completed.
	if t.Terminal() {
		if t.Status == "succeeded" {
			t, err = a.Get(ctx, p.Alias, t.ID, true)
		}
	} else {
		err = a.Watch(ctx, p.Alias, t.ID, func(update protocol.Task) error {
			t = update
			return notify(update)
		})
	}
	if err != nil {
		return nil, rpcError(err)
	}
	return output(t), nil
}

func toolError(message string) *sdk.CallToolResult {
	return &sdk.CallToolResult{IsError: true, Content: []sdk.Content{&sdk.TextContent{Text: message}}}
}

func content(p artifact.Output) sdk.Content {
	switch {
	case p.Kind == "data" || p.Kind == "text":
		return &sdk.TextContent{Text: string(p.Body)}
	case p.Kind == "file" && p.URL != "":
		return &sdk.ResourceLink{URI: p.URL, Name: "artifact", MIMEType: p.MediaType, Size: &p.Size}
	case p.Kind == "file":
		return &sdk.EmbeddedResource{Resource: &sdk.ResourceContents{URI: "urn:sha256:" + p.SHA256, MIMEType: p.MediaType, Blob: p.Body}}
	}
	return nil
}

func output(t protocol.Task) *sdk.CallToolResult {
	if t.Status != "succeeded" {
		return toolError("Tool execution did not complete")
	}
	result := &sdk.CallToolResult{}
	for _, a := range t.Artifacts {
		for _, p := range a.Parts {
			if p.Kind == "data" && result.StructuredContent == nil {
				result.StructuredContent = json.RawMessage(p.Body)
			}
			if c := content(p); c != nil {
				result.Content = append(result.Content, c)
			}
		}
	}
	if len(result.Content) == 0 {
		return toolError("Result unavailable")
	}
	return result
}
