package modelmeter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptrace"
	"sync/atomic"
)

const (
	FallbackHeader   = "X-Gateway-Model-Fallback"
	PrimaryRoute     = "primary"
	Chat             = "chat"
	ChatTools        = "chat_tools"
	MaxRouteAttempts = 3

	ProviderConnectFailed  = "provider_connect_failed"
	ProviderTransportError = "provider_transport_error"
	ProviderRequestInvalid = "provider_request_invalid"
	ModelDispatchExpired   = "model_dispatch_expired"
	RouteCoolingDown       = "model_route_cooldown"
)

// FallbackProfile limits backup dispatch to the non-streaming text and
// function-call formats covered by the model route contract.
func FallbackProfile(payload map[string]json.RawMessage) string {
	if _, ok := BoundedChat(payload); !ok {
		return ""
	}
	for field := range payload {
		switch field {
		case "model", "messages", "tools", "stream", "store", "n", "max_tokens", "max_completion_tokens":
		default:
			return ""
		}
	}
	if payload["tools"] != nil {
		return ChatTools
	}
	var messages []struct {
		Role      string          `json:"role"`
		ToolCalls json.RawMessage `json:"tool_calls"`
	}
	_ = json.Unmarshal(payload["messages"], &messages)
	for _, message := range messages {
		if message.Role == "tool" || message.ToolCalls != nil {
			return ChatTools
		}
	}
	return Chat
}

func SupportsProfile(approved, required string) bool {
	return required == Chat && (approved == Chat || approved == ChatTools) ||
		required == ChatTools && approved == ChatTools
}

func BeforeSend(code string) bool {
	return code == ProviderConnectFailed || code == ProviderRequestInvalid || code == ModelDispatchExpired
}

// PostProvider sends one authorized POST. With the standard transport a
// DNS/dial error before acquiring a connection proves no provider POST was
// written. Errors after acquiring any connection, including incomplete writes,
// are ambiguous. A custom RoundTripper supplies no such evidence.
func PostProvider(ctx context.Context, client *http.Client, endpoint, credential string, body []byte) (*http.Response, string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, ProviderRequestInvalid
	}
	if ctx.Err() != nil {
		return nil, ModelDispatchExpired
	}
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+credential)

	transport := client.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	var acquiring, acquired atomic.Bool
	if _, ok := transport.(*http.Transport); ok {
		trace := &httptrace.ClientTrace{
			GetConn:      func(string) { acquiring.Store(true) },
			GotConn:      func(httptrace.GotConnInfo) { acquired.Store(true) },
			WroteHeaders: func() { acquired.Store(true) },
			WroteRequest: func(httptrace.WroteRequestInfo) { acquired.Store(true) },
		}
		req = req.WithContext(httptrace.WithClientTrace(ctx, trace))
	}
	noRedirect := *client
	noRedirect.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := noRedirect.Do(req)
	if err == nil {
		return resp, ""
	}
	var dial *net.OpError
	var dns *net.DNSError
	if acquiring.Load() && !acquired.Load() &&
		(errors.As(err, &dial) && dial.Op == "dial" || errors.As(err, &dns)) {
		return nil, ProviderConnectFailed
	}
	return nil, ProviderTransportError
}
