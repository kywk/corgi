// Package a2a calls one approved A2A interface without rediscovery or retries.
package a2a

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2aclient"
	"github.com/whippet/corgi/internal/platform/httpkit"
	"github.com/whippet/corgi/internal/registry"
)

// Preserve cancellation and deadlines but never inherit SDK service headers,
// session credentials or query parameters from the invoking client.
type outboundContext struct{ context.Context }

func (outboundContext) Value(any) any { return nil }

var errUnknown = errors.New("a2a: unconfirmed upstream response")

type Request struct {
	Operation, DispatchID, MessageID string
	TaskID, ContextID                string
	Input                            json.RawMessage
	Parts                            a2a.ContentParts
	Metadata                         map[string]any
	AgentID                          string
	Auth                             AuthConfig
	Allowlist                        httpkit.UpstreamAllowlist
	TokenCache                       *TokenCache
}

func safeSegment(s string) bool {
	return s != "." && s != ".." && !strings.ContainsAny(s, "/\\\x00")
}

func newClient(ctx context.Context, route registry.Interface, client *http.Client, r Request) (context.Context, *a2aclient.Client, error) {
	u, err := url.Parse(route.URL)
	binding := a2a.TransportProtocol(route.Binding)
	if err != nil || !registry.ValidEndpointURL(route.URL, r.Allowlist) ||
		route.ProtocolVersion != string(a2a.Version) || (binding != a2a.TransportProtocolHTTPJSON && binding != a2a.TransportProtocolJSONRPC) ||
		(binding == a2a.TransportProtocolHTTPJSON && (u.RawQuery != "" || !safeSegment(route.Tenant))) || !safeSegment(r.TaskID) {
		return nil, nil, errUnknown
	}
	ctx = outboundContext{ctx}
	hc, err := r.Auth.WrapClient(r.AgentID, client, r.Allowlist, r.TokenCache)
	if err != nil {
		return nil, nil, err
	}
	hc.Transport = responseGuard{base: hc.Transport, rpc: binding == a2a.TransportProtocolJSONRPC}
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	endpoint := a2a.NewAgentInterface(route.URL, binding)
	endpoint.Tenant = route.Tenant
	c, err := a2aclient.NewFromEndpoints(ctx, []*a2a.AgentInterface{endpoint}, a2aclient.WithRESTTransport(hc), a2aclient.WithJSONRPCTransport(hc))
	if err != nil {
		return nil, nil, errUnknown
	}
	return ctx, c, nil
}

func validateTaskInfo(info a2a.TaskInfo, taskID, contextID string) bool {
	return safeSegment(string(info.TaskID)) &&
		!strings.ContainsRune(info.ContextID, 0) &&
		(taskID == "" || info.TaskID == "" || string(info.TaskID) == taskID) &&
		(contextID == "" || info.ContextID == "" || info.ContextID == contextID)
}

func (r Request) buildSendMessage() (*a2a.Message, error) {
	id := a2a.TaskID(r.TaskID)
	if r.Operation == "send" {
		if id != "" || r.ContextID != "" {
			return nil, errUnknown
		}
	} else if id == "" || r.ContextID == "" {
		return nil, errUnknown
	}
	if r.MessageID == "" {
		return nil, errUnknown
	}
	parts, err := r.messageParts()
	if err != nil {
		return nil, err
	}
	return &a2a.Message{ID: r.MessageID, TaskID: id, ContextID: r.ContextID, Role: a2a.MessageRoleUser, Parts: parts, Metadata: r.Metadata}, nil
}

func (r Request) messageParts() (a2a.ContentParts, error) {
	if len(r.Parts) > 0 {
		for _, p := range r.Parts {
			if p == nil {
				return nil, errUnknown
			}
		}
		return r.Parts, nil
	}
	if !json.Valid(r.Input) {
		return nil, errUnknown
	}
	return a2a.ContentParts{a2a.NewDataPart(r.Input)}, nil
}

func Exchange(ctx context.Context, route registry.Interface, client *http.Client, r Request) (a2a.SendMessageResult, error) {
	ctx, c, err := newClient(ctx, route, client, r)
	if err != nil {
		return nil, err
	}
	defer c.Destroy()
	result, err := r.call(ctx, c)
	// SDK errors can include the entire response, including signed file links.
	if err != nil || result == nil {
		return nil, errUnknown
	}
	if !validateTaskInfo(result.TaskInfo(), r.TaskID, r.ContextID) {
		return nil, errUnknown
	}
	return result, nil
}

func (r Request) call(ctx context.Context, c *a2aclient.Client) (a2a.SendMessageResult, error) {
	id := a2a.TaskID(r.TaskID)
	switch r.Operation {
	case "send", "input", "auth":
		msg, err := r.buildSendMessage()
		if err != nil {
			return nil, err
		}
		return c.SendMessage(ctx, &a2a.SendMessageRequest{
			Message: msg,
			Config:  &a2a.SendMessageConfig{ReturnImmediately: true},
		})
	case "cancel":
		if id != "" {
			return c.CancelTask(ctx, &a2a.CancelTaskRequest{ID: id})
		}
	case "reconcile":
		if id == "" {
			return r.lookup(ctx, c)
		}
		return c.GetTask(ctx, &a2a.GetTaskRequest{ID: id})
	}
	return nil, errUnknown
}

// A2A has no lookup by message ID. Only a unique user message from this
// dispatch proves a match. Missing history or an incomplete scan proves nothing.
func (r Request) lookup(ctx context.Context, c *a2aclient.Client) (*a2a.Task, error) {
	if r.DispatchID == "" || !strings.HasPrefix(r.MessageID, r.DispatchID+"-") {
		return nil, errUnknown
	}
	match, err := r.scan(ctx, c)
	if err != nil {
		return nil, err
	}
	task, err := c.GetTask(ctx, &a2a.GetTaskRequest{ID: match.ID})
	if err != nil || task.ID != match.ID || task.ContextID != match.ContextID {
		return nil, errUnknown
	}
	return task, nil
}

// scan reads every page and returns the only task holding the message.
func (r Request) scan(ctx context.Context, c *a2aclient.Client) (*a2a.Task, error) {
	q := &a2a.ListTasksRequest{ContextID: r.ContextID, PageSize: 100, HistoryLength: new(10)}
	var match *a2a.Task
	for range 10 {
		page, err := c.ListTasks(ctx, q)
		if err != nil {
			return nil, errUnknown
		}
		for _, task := range page.Tasks {
			count, ok := r.sentTo(task)
			if !ok || count > 1 || (count == 1 && match != nil) {
				return nil, errUnknown
			}
			if count == 1 {
				match = task
			}
		}
		if page.NextPageToken == "" && match != nil {
			return match, nil
		}
		if page.NextPageToken == "" || page.NextPageToken == q.PageToken {
			break
		}
		q.PageToken = page.NextPageToken
	}
	return nil, errUnknown
}

// sentTo counts this dispatch's message in the task history. It reports false
// when the task is unusable or contradicts the message.
func (r Request) sentTo(task *a2a.Task) (count int, ok bool) {
	if task == nil {
		return 0, false
	}
	for _, m := range task.History {
		if m == nil || m.Role != a2a.MessageRoleUser || m.ID != r.MessageID {
			continue
		}
		if !agrees(string(m.TaskID), string(task.ID)) || !agrees(m.ContextID, task.ContextID) || !agrees(r.ContextID, task.ContextID) {
			return 0, false
		}
		count++
	}
	usable := task.ID != "" && task.ContextID != "" && safeSegment(string(task.ID))
	return count, count == 0 || usable
}

// agrees treats an absent claim as compatible.
func agrees(claim, actual string) bool { return claim == "" || claim == actual }
