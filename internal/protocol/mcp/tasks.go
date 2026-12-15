package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/whippet/corgi/internal/protocol"
)

const tasksExtension = "io.modelcontextprotocol/tasks"

func negotiated(p sdk.Params) bool {
	meta := p.GetMeta()
	caps, _ := meta[sdk.MetaKeyClientCapabilities].(map[string]any)
	extensions, _ := caps["extensions"].(map[string]any)
	_, ok := extensions[tasksExtension].(map[string]any)
	return meta[sdk.MetaKeyProtocolVersion] == version && ok
}

type taskParams struct {
	sdk.ParamsBase
	ID        string               `json:"taskId"`
	Responses sdk.InputResponseMap `json:"inputResponses,omitempty"`
}

type taskResult struct {
	sdk.ResultBase
	ResultType string `json:"resultType"`
	*taskFields
}

type taskFields struct {
	ID       string              `json:"taskId"`
	Status   string              `json:"status"`
	Created  time.Time           `json:"createdAt"`
	Updated  time.Time           `json:"lastUpdatedAt"`
	TTL      *int64              `json:"ttlMs"`
	Requests sdk.InputRequestMap `json:"inputRequests,omitempty"`
	Result   *sdk.CallToolResult `json:"result,omitempty"`
	Error    *jsonrpc.Error      `json:"error,omitempty"`
}

func snapshot(t protocol.Task, kind string) *taskResult {
	// The service currently exposes only the snapshot timestamp.
	f := &taskFields{ID: t.ID, Created: t.CreatedAt, Updated: t.UpdatedAt}
	switch t.Status {
	case "queued", "running", "cancelling":
		f.Status = "working"
	case "waiting_input", "waiting_auth":
		f.Status = "input_required"
	case "succeeded":
		f.Status = "completed"
	case "cancelled":
		f.Status = "cancelled"
	default:
		f.Status = "failed"
	}
	return &taskResult{ResultType: kind, taskFields: f}
}

func (a adapter) task(ctx context.Context, method string, p *taskParams) (*taskResult, error) {
	if p == nil || p.ID == "" {
		return nil, rpcError(protocol.ErrInvalid)
	}
	if !negotiated(p) {
		return nil, &jsonrpc.Error{Code: -32021, Message: "Missing required client capability", Data: json.RawMessage(`{"requiredCapabilities":{"extensions":{"io.modelcontextprotocol/tasks":{}}}}`)}
	}
	if method == "tasks/get" {
		t, err := a.Get(ctx, "", p.ID, true)
		if err != nil {
			return nil, rpcError(err)
		}
		return a.detail(ctx, t)
	}
	var err error
	if method == "tasks/cancel" {
		_, err = a.Cancel(ctx, "", p.ID)
	} else {
		err = a.update(ctx, p)
	}
	if err != nil {
		return nil, rpcError(err)
	}
	return &taskResult{ResultType: "complete"}, nil
}

func (a adapter) update(ctx context.Context, p *taskParams) error {
	if len(p.Responses) == 0 {
		return protocol.ErrInvalid
	}
	t, err := a.Get(ctx, "", p.ID, false)
	if err != nil {
		return err
	}
	key := strconv.FormatInt(t.Version, 10)
	// Ignore superseded keys, including retries after a successful update.
	if !t.Interrupted() || p.Responses[key] == nil {
		return nil
	}
	response, ok := p.Responses[key].(*sdk.ElicitResult)
	if !ok || response.Action != "accept" {
		return protocol.ErrInvalid
	}
	var data json.RawMessage
	if t.Status == "waiting_auth" {
		// Only confirm completion. Authorization is rechecked by Service.Send.
		if len(response.Content) != 0 {
			return protocol.ErrInvalid
		}
		data = json.RawMessage("{}")
	} else {
		if response.Content == nil {
			return protocol.ErrInvalid
		}
		data, err = json.Marshal(response.Content)
		if err != nil {
			return protocol.ErrInvalid
		}
	}
	// The outstanding request, not the JSON-RPC ID, identifies this turn.
	id := fmt.Sprintf("%x", sha256.Sum256([]byte(t.ID+"/"+key)))
	_, err = a.Send(ctx, protocol.Message{Alias: t.Alias, TaskID: t.ID, ContextID: t.ContextID, MessageID: id, Input: data})
	return err
}

func (a adapter) detail(ctx context.Context, t protocol.Task) (*taskResult, error) {
	result := snapshot(t, "complete")
	switch result.Status {
	case "completed":
		result.Result = output(t)
	case "failed":
		result.Error = &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: "Tool execution failed"}
	case "input_required":
		key := strconv.FormatInt(t.Version, 10)
		if t.Status == "waiting_auth" {
			result.Requests = sdk.InputRequestMap{key: &sdk.ElicitParams{
				Mode: "form", Message: "Confirm after completing authorization outside this form.",
				RequestedSchema: json.RawMessage(`{"type":"object","properties":{}}`),
			}}
			return result, nil
		}
		pub, err := a.Resolve(ctx, protocol.Target{Alias: t.Alias, TaskID: t.ID, Action: "read"})
		if err != nil {
			return nil, rpcError(err)
		}
		if pub.Alias == t.Alias {
			result.Requests = sdk.InputRequestMap{key: &sdk.ElicitParams{
				Mode: "form", Message: "Provide the required input", RequestedSchema: pub.Input,
			}}
			return result, nil
		}
		return nil, rpcError(protocol.ErrMissing)
	}
	return result, nil
}
