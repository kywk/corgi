package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/whippet/corgi/internal/scheduler/outbound"
)

const (
	defaultHeartbeatInterval = 10 * time.Second
	initialBackoff           = 200 * time.Millisecond
	maxBackoff               = 10 * time.Second
	wsWriteTimeout           = 10 * time.Second
	requestTimeout           = 15 * time.Second
	longPollRequestTimeout   = 35 * time.Second
)

type TransportConfig struct {
	Supervised        bool
	GatewayURL        string
	Token             string
	AgentCard         json.RawMessage
	RuntimeMeta       outbound.RuntimeMeta
	HTTPClient        *http.Client
	HeartbeatInterval time.Duration
	Logger            *slog.Logger
	OnRequest         func(context.Context, outbound.A2ARequestPayload)
}

type pendingRequest struct {
	reply chan outbound.Frame
	event bool
}

type Transport struct {
	supervised  bool
	token       string
	wsURL       string
	pollURL     string
	sendURL     string
	agentCard   json.RawMessage
	runtimeMeta outbound.RuntimeMeta
	httpClient  *http.Client
	logger      *slog.Logger
	hbNanos     atomic.Int64

	reqMu         sync.RWMutex
	inlineRequest bool
	onRequest     func(context.Context, outbound.A2ARequestPayload)

	slotMu      sync.Mutex
	activeTasks map[string]struct{}

	pendingMu sync.Mutex
	pending   map[string]pendingRequest

	wsMu  sync.Mutex
	wsOut chan outbound.Frame

	longPollMode atomic.Bool
	hbTrigger    chan struct{}
	readyOnce    sync.Once
	readyCh      chan struct{}
}

func NewTransport(cfg TransportConfig) (*Transport, error) {
	if strings.TrimSpace(cfg.Token) == "" {
		return nil, errors.New("outbound transport: token is required")
	}
	wsURL, pollURL, sendURL, err := buildEndpoints(cfg.GatewayURL)
	if err != nil {
		return nil, err
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{}
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	hb := cfg.HeartbeatInterval
	if hb <= 0 {
		hb = defaultHeartbeatInterval
	}
	t := &Transport{
		supervised:  cfg.Supervised,
		token:       cfg.Token,
		wsURL:       wsURL,
		pollURL:     pollURL,
		sendURL:     sendURL,
		agentCard:   cfg.AgentCard,
		runtimeMeta: cfg.RuntimeMeta,
		httpClient:  hc,
		logger:      logger,
		onRequest:   cfg.OnRequest,
		activeTasks: map[string]struct{}{},
		pending:     map[string]pendingRequest{},
		hbTrigger:   make(chan struct{}, 1),
		readyCh:     make(chan struct{}),
	}
	t.hbNanos.Store(int64(hb))
	return t, nil
}

func buildEndpoints(rawBase string) (wsURL, pollURL, sendURL string, err error) {
	u, err := url.Parse(strings.TrimSpace(rawBase))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "ws" && u.Scheme != "wss") || u.Host == "" {
		return "", "", "", errors.New("invalid --gateway-url")
	}
	u.RawQuery = ""
	u.Fragment = ""
	basePath := strings.TrimRight(u.Path, "/")
	httpScheme := u.Scheme
	if httpScheme == "ws" {
		httpScheme = "http"
	} else if httpScheme == "wss" {
		httpScheme = "https"
	}
	wsScheme := "ws"
	if httpScheme == "https" {
		wsScheme = "wss"
	}
	w := *u
	w.Scheme = wsScheme
	w.Path = basePath + "/v1/upstream/outbound/connect"
	p := *u
	p.Scheme = httpScheme
	p.Path = basePath + "/v1/upstream/outbound/poll"
	s := *u
	s.Scheme = httpScheme
	s.Path = basePath + "/v1/upstream/outbound/send"
	return w.String(), p.String(), s.String(), nil
}

func (t *Transport) SetRequestHandler(fn func(context.Context, outbound.A2ARequestPayload)) {
	t.setRequestHandler(fn, false)
}

func (t *Transport) setRequestHandler(fn func(context.Context, outbound.A2ARequestPayload), inline bool) {
	t.reqMu.Lock()
	t.inlineRequest = inline
	t.onRequest = fn
	t.reqMu.Unlock()
}

func (t *Transport) Redact(s string) string {
	if t.token == "" || s == "" {
		return s
	}
	return strings.ReplaceAll(s, t.token, "[REDACTED]")
}

func (t *Transport) SafeErr(err error) error {
	if err == nil {
		return nil
	}
	return errors.New(t.Redact(err.Error()))
}

func (t *Transport) AcquireSlot(taskID string) {
	if taskID == "" {
		return
	}
	t.slotMu.Lock()
	t.activeTasks[taskID] = struct{}{}
	t.slotMu.Unlock()
	t.triggerHeartbeat()
}

func (t *Transport) ReleaseSlot(taskID string) {
	if taskID == "" {
		return
	}
	t.slotMu.Lock()
	delete(t.activeTasks, taskID)
	t.slotMu.Unlock()
	t.triggerHeartbeat()
}

func (t *Transport) AvailableSlots() int {
	t.slotMu.Lock()
	used := len(t.activeTasks)
	t.slotMu.Unlock()
	avail := t.runtimeMeta.MaxSlots - used
	if avail < 0 {
		return 0
	}
	return avail
}

func (t *Transport) triggerHeartbeat() {
	select {
	case t.hbTrigger <- struct{}{}:
	default:
	}
}

func (t *Transport) Run(ctx context.Context) error {
	backoff := initialBackoff
	for ctx.Err() == nil {
		var err error
		if t.longPollMode.Load() {
			err = t.runLongPoll(ctx)
		} else {
			err = t.runWS(ctx)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if t.longPollMode.Load() && err == nil {
			backoff = initialBackoff
			continue
		}
		if err != nil {
			t.logger.Warn("outbound transport disconnected", "error", t.Redact(err.Error()))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, maxBackoff)
	}
	return ctx.Err()
}

func (t *Transport) handleIncomingFrame(ctx context.Context, frame outbound.Frame) {
	if frame.FrameType == outbound.FrameA2ARequest {
		t.handleRequest(ctx, frame)
	} else if frame.CorrelationID != "" {
		t.deliverReply(frame)
	}
}

func (t *Transport) handleRequest(ctx context.Context, frame outbound.Frame) {
	var req outbound.A2ARequestPayload
	if json.Unmarshal(frame.Payload, &req) != nil {
		return
	}
	ackID := cmp.Or(req.AttemptID, frame.CorrelationID)
	if !t.longPollMode.Load() && ackID != "" {
		_ = t.sendNonBlocking(ctx, outbound.Frame{FrameType: outbound.FrameAck, CorrelationID: ackID})
	}
	t.reqMu.RLock()
	fn, inline := t.onRequest, t.inlineRequest
	t.reqMu.RUnlock()
	// MCP updates attempt and slot ownership in wire order.
	if inline && fn != nil {
		fn(ctx, req)
		return
	}
	if req.Operation != "cancel" {
		t.AcquireSlot(req.TaskID)
	}
	if fn != nil {
		go fn(ctx, req)
	}
}

func (t *Transport) deliverReply(frame outbound.Frame) {
	t.pendingMu.Lock()
	pending := t.pending[frame.CorrelationID]
	t.pendingMu.Unlock()
	// Delivery and event frames share the attempt ID. A delayed delivery
	// ACK must not occupy the event's single reply slot.
	if pending.reply == nil || pending.event && deliveryAck(frame) {
		return
	}
	select {
	case pending.reply <- frame:
	default:
	}
}

func deliveryAck(frame outbound.Frame) bool {
	var ack outbound.AckPayload
	return frame.FrameType == outbound.FrameAck && json.Unmarshal(frame.Payload, &ack) == nil &&
		ack.Status == "ok" && ack.TaskID == "" && ack.AttemptID == ""
}

func (t *Transport) sendNonBlocking(ctx context.Context, frame outbound.Frame) error {
	if t.longPollMode.Load() {
		_, err := t.postSend(ctx, frame)
		return err
	}
	t.wsMu.Lock()
	out := t.wsOut
	t.wsMu.Unlock()
	if out == nil {
		return errors.New("outbound transport not connected")
	}
	select {
	case out <- frame:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (t *Transport) SendAndWait(ctx context.Context, frame outbound.Frame) (outbound.Frame, error) {
	if frame.CorrelationID == "" {
		frame.CorrelationID = rand.Text()
	}
	if t.longPollMode.Load() {
		return t.postSend(ctx, frame)
	}
	t.wsMu.Lock()
	out := t.wsOut
	t.wsMu.Unlock()
	if out == nil {
		return outbound.Frame{}, errors.New("outbound transport not connected")
	}
	ch := make(chan outbound.Frame, 1)
	t.pendingMu.Lock()
	if _, exists := t.pending[frame.CorrelationID]; exists {
		t.pendingMu.Unlock()
		return outbound.Frame{}, errors.New("request already in progress")
	}
	t.pending[frame.CorrelationID] = pendingRequest{reply: ch, event: frame.FrameType == outbound.FrameA2AEvent}
	t.pendingMu.Unlock()
	defer func() {
		t.pendingMu.Lock()
		delete(t.pending, frame.CorrelationID)
		t.pendingMu.Unlock()
	}()

	select {
	case out <- frame:
	case <-ctx.Done():
		return outbound.Frame{}, ctx.Err()
	}
	select {
	case reply := <-ch:
		if reply.FrameType == outbound.FrameError {
			return reply, t.decodeErrorFrame(reply)
		}
		return reply, nil
	case <-ctx.Done():
		return outbound.Frame{}, ctx.Err()
	}
}

func (t *Transport) decodeErrorFrame(f outbound.Frame) error {
	var ep outbound.ErrorPayload
	if json.Unmarshal(f.Payload, &ep) == nil && (ep.Code != "" || ep.Message != "") {
		return fmt.Errorf("gateway %s: %s", ep.Code, t.Redact(ep.Message))
	}
	return errors.New("gateway returned error frame")
}
