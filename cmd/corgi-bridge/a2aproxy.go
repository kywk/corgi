package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2aclient"
	"github.com/whippet/corgi/internal/scheduler/outbound"
)

type remoteTaskRef struct {
	TaskID    string
	ContextID string
}

type A2AProxy struct {
	targetURL  string
	tr         *Transport
	httpClient *http.Client

	mu          sync.Mutex
	remoteTasks map[string]remoteTaskRef
}

func NewA2AProxy(targetURL string, tr *Transport) (*A2AProxy, error) {
	u, err := url.Parse(strings.TrimSpace(targetURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("invalid --target-url (must be http:// or https://)")
	}
	p := &A2AProxy{
		targetURL:   strings.TrimRight(u.String(), "/"),
		tr:          tr,
		httpClient:  &http.Client{Timeout: 0},
		remoteTasks: map[string]remoteTaskRef{},
	}
	tr.SetRequestHandler(p.handleRequest)
	return p, nil
}

func (p *A2AProxy) Run(ctx context.Context) error {
	return p.tr.Run(ctx)
}

func (p *A2AProxy) handleRequest(ctx context.Context, req outbound.A2ARequestPayload) {
	if req.Operation == "cancel" {
		p.handleCancel(ctx, req)
		p.tr.ReleaseSlot(req.TaskID)
		return
	}
	defer p.tr.ReleaseSlot(req.TaskID)

	client, streaming, err := p.openClient(ctx)
	if err != nil {
		p.emitFailure(ctx, req, err)
		return
	}
	defer client.Destroy()

	msg := p.buildMessage(req)
	sendReq := &a2a.SendMessageRequest{Message: msg, Config: req.Config}
	var terminal bool
	if streaming {
		terminal, err = p.forwardStream(ctx, client, req, sendReq)
	}
	if !streaming || (err != nil && !terminal) {
		terminal, err = p.forwardUnary(ctx, client, req, sendReq)
	}
	if err != nil && !terminal {
		p.emitFailure(ctx, req, err)
	}
}

func (p *A2AProxy) handleCancel(ctx context.Context, req outbound.A2ARequestPayload) {
	p.mu.Lock()
	ref, ok := p.remoteTasks[req.TaskID]
	delete(p.remoteTasks, req.TaskID)
	p.mu.Unlock()
	if !ok || ref.TaskID == "" {
		return
	}
	client, _, err := p.openClient(ctx)
	if err != nil {
		return
	}
	defer client.Destroy()
	cCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	_, _ = client.CancelTask(cCtx, &a2a.CancelTaskRequest{ID: a2a.TaskID(ref.TaskID)})
}

func (p *A2AProxy) openClient(ctx context.Context) (*a2aclient.Client, bool, error) {
	opts := []a2aclient.FactoryOption{
		a2aclient.WithRESTTransport(p.httpClient),
		a2aclient.WithJSONRPCTransport(p.httpClient),
	}
	if card, ok := p.fetchAgentCard(ctx); ok && len(card.SupportedInterfaces) > 0 {
		c, err := a2aclient.NewFromCard(ctx, card, opts...)
		if err == nil {
			return c, card.Capabilities.Streaming, nil
		}
	}
	endpoints := []*a2a.AgentInterface{
		a2a.NewAgentInterface(p.targetURL, a2a.TransportProtocolHTTPJSON),
		a2a.NewAgentInterface(p.targetURL, a2a.TransportProtocolJSONRPC),
	}
	c, err := a2aclient.NewFromEndpoints(ctx, endpoints, opts...)
	if err != nil {
		return nil, false, err
	}
	return c, true, nil
}

func (p *A2AProxy) fetchAgentCard(ctx context.Context) (*a2a.AgentCard, bool) {
	candidates := []string{
		p.targetURL + "/.well-known/agent-card.json",
		p.targetURL + "/.well-known/agent.json",
	}
	if strings.HasSuffix(p.targetURL, ".json") {
		candidates = []string{p.targetURL}
	}
	for _, cardURL := range candidates {
		cCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		req, err := http.NewRequestWithContext(cCtx, http.MethodGet, cardURL, nil)
		if err != nil {
			cancel()
			continue
		}
		req.Header.Set("Accept", "application/json")
		resp, err := p.httpClient.Do(req)
		if err != nil {
			cancel()
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		cancel()
		if readErr != nil || resp.StatusCode != http.StatusOK {
			continue
		}
		var card a2a.AgentCard
		if json.Unmarshal(body, &card) == nil && card.Name != "" {
			return &card, true
		}
	}
	return nil, false
}

func (p *A2AProxy) buildMessage(req outbound.A2ARequestPayload) *a2a.Message {
	var parts a2a.ContentParts
	if req.Message != nil && len(req.Message.Parts) > 0 {
		parts = req.Message.Parts
	} else if len(req.Input) > 0 && json.Valid(req.Input) {
		var v any
		if json.Unmarshal(req.Input, &v) == nil {
			parts = a2a.ContentParts{a2a.NewDataPart(v)}
		}
	}
	if len(parts) == 0 {
		parts = a2a.ContentParts{a2a.NewDataPart(map[string]any{})}
	}
	msgID := rand.Text()
	if req.Message != nil && req.Message.ID != "" {
		msgID = req.Message.ID
	}
	msg := &a2a.Message{ID: msgID, Role: a2a.MessageRoleUser, Parts: parts, Metadata: map[string]any{}}
	if req.Message != nil {
		maps.Copy(msg.Metadata, req.Message.Metadata)
	}
	maps.Copy(msg.Metadata, req.Metadata)
	p.mu.Lock()
	ref, hasRef := p.remoteTasks[req.TaskID]
	p.mu.Unlock()
	if req.Operation == "input" || hasRef {
		msg.TaskID = a2a.TaskID(ref.TaskID)
		msg.ContextID = ref.ContextID
	}
	return msg
}

func (p *A2AProxy) forwardStream(ctx context.Context, client *a2aclient.Client, req outbound.A2ARequestPayload, sendReq *a2a.SendMessageRequest) (bool, error) {
	terminal := false
	for ev, err := range client.SendStreamingMessage(ctx, sendReq) {
		if err != nil {
			return terminal, err
		}
		if ev == nil {
			continue
		}
		isTerm := p.emitA2AEvent(ctx, req, ev)
		if isTerm {
			terminal = true
		}
	}
	return terminal, nil
}

func (p *A2AProxy) forwardUnary(ctx context.Context, client *a2aclient.Client, req outbound.A2ARequestPayload, sendReq *a2a.SendMessageRequest) (bool, error) {
	res, err := client.SendMessage(ctx, sendReq)
	if err != nil {
		return false, err
	}
	if res == nil {
		return false, errors.New("empty response from target A2A server")
	}
	if p.emitA2AEvent(ctx, req, res) {
		return true, nil
	}
	task, ok := res.(*a2a.Task)
	if !ok || task.ID == "" {
		return false, nil
	}
	return p.pollUntilDone(ctx, client, req, task.ID)
}

func (p *A2AProxy) pollUntilDone(ctx context.Context, client *a2aclient.Client, req outbound.A2ARequestPayload, remoteID a2a.TaskID) (bool, error) {
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-ticker.C:
		}
		task, err := client.GetTask(ctx, &a2a.GetTaskRequest{ID: remoteID})
		if err != nil {
			return false, err
		}
		if task != nil && isProxyTerminalState(task.Status.State) {
			return p.emitA2AEvent(ctx, req, task), nil
		}
	}
}

func (p *A2AProxy) emitA2AEvent(ctx context.Context, req outbound.A2ARequestPayload, ev a2a.Event) bool {
	payload, terminal := p.translateEvent(req, ev)
	if payload == nil {
		return false
	}
	_ = p.tr.SendEvent(ctx, req.AttemptID, *payload)
	return terminal
}

func (p *A2AProxy) translateEvent(req outbound.A2ARequestPayload, ev a2a.Event) (*outbound.A2AEventPayload, bool) {
	base := outbound.A2AEventPayload{
		TaskID:    req.TaskID,
		ContextID: req.ContextID,
		AttemptID: req.AttemptID,
		Version:   req.Version,
	}
	switch e := ev.(type) {
	case *a2a.Task:
		p.recordRemoteRef(req.TaskID, string(e.ID), e.ContextID)
		term := isProxyTerminalState(e.Status.State)
		base.Status = &outbound.EventStatus{State: string(e.Status.State), Message: e.Status.Message, Timestamp: e.Status.Timestamp}
		base.Metadata = e.Metadata
		base.Final = term
		if len(e.Artifacts) > 0 {
			base.Artifacts = e.Artifacts
		}
		return &base, term
	case *a2a.TaskArtifactUpdateEvent:
		p.recordRemoteRef(req.TaskID, string(e.TaskID), e.ContextID)
		base.Artifact = e.Artifact
		base.Append = e.Append
		base.LastChunk = e.LastChunk
		base.Metadata = e.Metadata
		return &base, false
	case *a2a.TaskStatusUpdateEvent:
		p.recordRemoteRef(req.TaskID, string(e.TaskID), e.ContextID)
		term := isProxyTerminalState(e.Status.State)
		base.Status = &outbound.EventStatus{State: string(e.Status.State), Message: e.Status.Message, Timestamp: e.Status.Timestamp}
		base.Metadata = e.Metadata
		base.Final = term
		return &base, term
	case *a2a.Message:
		base.Status = &outbound.EventStatus{State: "completed", Message: e}
		base.Metadata = e.Metadata
		base.Final = true
		return &base, true
	default:
		return nil, false
	}
}

func (p *A2AProxy) recordRemoteRef(gwTaskID, remoteTaskID, remoteCtxID string) {
	if gwTaskID == "" || remoteTaskID == "" {
		return
	}
	p.mu.Lock()
	p.remoteTasks[gwTaskID] = remoteTaskRef{TaskID: remoteTaskID, ContextID: remoteCtxID}
	p.mu.Unlock()
}

func (p *A2AProxy) emitFailure(ctx context.Context, req outbound.A2ARequestPayload, err error) {
	msg := p.tr.Redact(err.Error())
	_ = p.tr.SendEvent(ctx, req.AttemptID, outbound.A2AEventPayload{
		TaskID:    req.TaskID,
		ContextID: req.ContextID,
		AttemptID: req.AttemptID,
		Version:   req.Version,
		Status: &outbound.EventStatus{
			State:   "failed",
			Message: a2a.NewMessage(a2a.MessageRoleAgent, a2a.NewTextPart(msg)),
		},
		Final: true,
	})
}

func isProxyTerminalState(s a2a.TaskState) bool {
	switch s {
	case a2a.TaskStateCompleted, a2a.TaskStateFailed, a2a.TaskStateCanceled, a2a.TaskStateRejected, a2a.TaskStateInputRequired:
		return true
	default:
		return false
	}
}
