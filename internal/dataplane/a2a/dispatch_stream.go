package a2a

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"sync/atomic"
	"time"

	sdk "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/whippet/corgi/internal/catalog"
	remote "github.com/whippet/corgi/internal/connector/a2a"
	"github.com/whippet/corgi/internal/mount"
	"github.com/whippet/corgi/internal/protocol"
	"github.com/whippet/corgi/internal/scheduler"
)

var ErrRateLimited = errors.New("dataplane: rate or concurrency limit exceeded")

type RateLimitError struct {
	Reason     string
	RetryAfter int
}

func (e *RateLimitError) Error() string {
	if e.Reason != "" {
		return e.Reason
	}
	return ErrRateLimited.Error()
}
func (e *RateLimitError) Unwrap() error { return ErrRateLimited }

type RateLimiter interface {
	CheckSendLimit(ctx context.Context, c Caller, isNewTask bool) error
}

type OutboundDispatcher interface {
	Available(ctx context.Context, workspaceID, projectID, agentID string) (bool, error)
	DispatchTask(ctx context.Context, task scheduler.Task) error
}

type TaskEventSubscriber interface {
	SubscribeTaskEvents(ctx context.Context, taskID string) (<-chan struct{}, func(), error)
}

type RemoteAttemptRecorder interface {
	RecordRemoteAttempt(ctx context.Context, p Route, m protocol.Message, result sdk.SendMessageResult) (protocol.Task, string, error)
}

type attachFunc func(context.Context, protocol.Task, *sdk.Task) error

type streamingService interface {
	SendStream(context.Context, protocol.Message, attachFunc, func(sdk.Event, error) bool) bool
	SubscribeStream(context.Context, string, string, attachFunc, func(sdk.Event, error) bool) bool
}

type partsKeyType struct{}
type rateTrapKeyType struct{}

func withParts(ctx context.Context, parts sdk.ContentParts) context.Context {
	return context.WithValue(ctx, partsKeyType{}, parts)
}

func partsFromContext(ctx context.Context) sdk.ContentParts {
	parts, _ := ctx.Value(partsKeyType{}).(sdk.ContentParts)
	return parts
}

func withRateLimitTrap(ctx context.Context, trap *atomic.Pointer[RateLimitError]) context.Context {
	return context.WithValue(ctx, rateTrapKeyType{}, trap)
}

func captureRateLimit(ctx context.Context, err error) {
	var rl *RateLimitError
	if !errors.As(err, &rl) {
		return
	}
	if trap, ok := ctx.Value(rateTrapKeyType{}).(*atomic.Pointer[RateLimitError]); ok && trap != nil {
		trap.Store(rl)
	}
}

type initialLimiter interface {
	PrepareInitial(context.Context, Caller) (scheduler.Admission, error)
}

func (s *dispatch) prepareInitial(ctx context.Context) (scheduler.Admission, error) {
	if limit, ok := s.repo.(initialLimiter); ok && s.RateLimiter == nil {
		return limit.PrepareInitial(ctx, s.Caller)
	}
	return nil, s.checkSendLimit(ctx, true)
}

func (s *dispatch) checkSendLimit(ctx context.Context, isNewTask bool) error {
	var err error
	if s.RateLimiter != nil {
		err = s.RateLimiter.CheckSendLimit(ctx, s.Caller, isNewTask)
	} else if limiter, ok := s.repo.(RateLimiter); ok {
		err = limiter.CheckSendLimit(ctx, s.Caller, isNewTask)
	}
	if err != nil {
		captureRateLimit(ctx, err)
	}
	return err
}

// prepareMember chooses who receives the message and loads what goes with it.
func (s *dispatch) prepareMember(ctx context.Context, p *Route, isNewTask bool) error {
	if isNewTask {
		if err := s.selectMemberForNewTask(ctx, p); err != nil {
			return err
		}
	}
	if p.Remote == nil || p.RemoteMember == nil || p.Mounts != nil {
		return nil
	}
	return s.loadMounts(ctx, p, p.RemoteMember.AgentID)
}

func (s *dispatch) loadMounts(ctx context.Context, p *Route, agentID string) error {
	list, err := s.repo.Mounts(ctx, *p, agentID)
	if errors.Is(err, mount.ErrRevoked) {
		return protocol.ErrDenied
	}
	if list == nil {
		list = []mount.Resource{}
	}
	p.Mounts = list
	return err
}

func (s *dispatch) selectMemberForNewTask(ctx context.Context, p *Route) error {
	if len(p.Members) == 0 {
		if p.GroupID != "" && p.Remote == nil {
			return protocol.ErrDenied
		}
		return nil
	}
	hasOutbound := false
	for i := range p.Members {
		m := p.Members[i]
		switch m.ConnectionMode {
		case "direct":
			chosen, err := s.chooseDirect(ctx, p, &m)
			if chosen || err != nil {
				return err
			}
		case "outbound":
			hasOutbound = true
			if s.online(ctx, m) {
				p.Remote, p.RemoteMember = nil, nil
				return nil
			}
		}
	}
	if !hasOutbound {
		return protocol.ErrDenied
	}
	p.Remote, p.RemoteMember = nil, nil
	return nil
}

// chooseDirect passes over a member whose mounts have been revoked.
func (s *dispatch) chooseDirect(ctx context.Context, p *Route, m *TargetMember) (bool, error) {
	if m.Interface == nil {
		return false, nil
	}
	err := s.loadMounts(ctx, p, m.AgentID)
	if errors.Is(err, protocol.ErrDenied) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	p.Remote, p.RemoteMember = m.Interface, m
	return true, nil
}

func (s *dispatch) online(ctx context.Context, m TargetMember) bool {
	if s.Outbound == nil {
		return false
	}
	ok, err := s.Outbound.Available(ctx, s.WorkspaceID, m.ProjectID, m.AgentID)
	return err == nil && ok
}

func (s *dispatch) wakeOutbound(ctx context.Context, t scheduler.Task) {
	if s.Outbound != nil {
		_ = s.Outbound.DispatchTask(ctx, t)
		return
	}
	if s.Scheduler != nil {
		_ = s.Scheduler.WakeOne(ctx, t.TaskKey)
	}
}

func (s *dispatch) buildRemoteAuth(p Route) (remote.AuthConfig, string, error) {
	if p.RemoteMember == nil {
		return remote.AuthConfig{Type: "none"}, "", nil
	}
	m := p.RemoteMember
	var cfg remote.AuthConfig
	if len(m.AuthConfig) > 0 {
		if json.Unmarshal(m.AuthConfig, &cfg) != nil {
			return remote.AuthConfig{}, "", protocol.ErrInvalid
		}
	}
	cfg.Type = m.AuthType
	if cfg.Type == "" || cfg.Type == "none" {
		return cfg, m.AgentID, nil
	}
	if m.CredentialRef != "" {
		if s.KeyRing == nil {
			return remote.AuthConfig{}, "", protocol.ErrInvalid
		}
		aad := catalog.CredentialAAD(catalog.Scope{WorkspaceID: s.WorkspaceID, ProjectID: m.ProjectID}, m.AgentID, m.Endpoint)
		secret, err := s.KeyRing.Open(m.CredentialRef, aad)
		if err != nil {
			return remote.AuthConfig{}, "", protocol.ErrDenied
		}
		cfg.Secret = string(secret)
	}
	return cfg, m.AgentID, nil
}

// httpClient reuses the injected connection pool. Without one, each call opens
// its own connection.
func (s *dispatch) httpClient(streaming bool) *http.Client {
	client := s.UpstreamClient
	if client == nil {
		client = remote.NewHTTPClient(s.Allowlist, s.UpstreamTimeout)
	}
	if !streaming {
		return client
	}
	unlimited := *client
	unlimited.Timeout = 0
	return &unlimited
}

func (s *dispatch) exchange(ctx context.Context, p Route, m protocol.Message, op string) (protocol.Task, error) {
	authCfg, agentID, err := s.buildRemoteAuth(p)
	if err != nil {
		return protocol.Task{}, err
	}
	req := remote.Request{
		Operation: op,
		MessageID: m.MessageID,
		TaskID:    p.RemoteTask,
		ContextID: p.RemoteContext,
		Input:     m.Input,
		Parts:     partsFromContext(ctx),
		Metadata:  mount.Attach(nil, p.Mounts),
		AgentID:   agentID,
		Auth:      authCfg,
		Allowlist: s.Allowlist,
	}
	if op == "send" || op == "input" || op == "auth" {
		sent := time.Now().UTC()
		p.RemoteDispatch = &sent
	}
	result, err := remote.Exchange(ctx, *p.Remote, s.httpClient(false), req)
	if err != nil {
		return protocol.Task{}, err
	}
	return s.recordRemote(ctx, p, m, result)
}

func (s *dispatch) recordRemote(ctx context.Context, p Route, m protocol.Message, res sdk.SendMessageResult) (protocol.Task, error) {
	if rec, ok := s.repo.(RemoteAttemptRecorder); ok {
		t, _, err := rec.RecordRemoteAttempt(ctx, p, m, res)
		return t, err
	}
	return s.repo.RecordRemote(ctx, p, m, res)
}

// ResultMeta merges the metadata of a result with that of its status message.
func ResultMeta(res sdk.SendMessageResult) map[string]any {
	if res == nil {
		return nil
	}
	out := map[string]any{}
	if t, ok := res.(*sdk.Task); ok && t.Status.Message != nil {
		maps.Copy(out, t.Status.Message.Metadata)
	}
	maps.Copy(out, res.Meta())
	return out
}

func (s *dispatch) Watch(ctx context.Context, alias, id string, emit func(protocol.Task) error) error {
	var ch <-chan struct{}
	if s.Events != nil {
		subCh, closeSub, err := s.Events.SubscribeTaskEvents(ctx, id)
		if err == nil {
			defer closeSub()
			ch = subCh
		}
	}
	interval := time.Second
	if ch != nil {
		interval = 5 * time.Second
	}
	var last protocol.Task
	for {
		t, err := s.Get(ctx, alias, id, true)
		if err != nil {
			return err
		}
		if t.Version != last.Version || t.Status != last.Status {
			if err := emit(t); err != nil {
				return err
			}
			last = t
		}
		if t.Terminal() || t.Interrupted() {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ch:
		case <-time.After(interval):
		}
	}
}

func (s *dispatch) SendStream(ctx context.Context, m protocol.Message, attach attachFunc, yield func(sdk.Event, error) bool) bool {
	action, op := "invoke", "send"
	if m.TaskID != "" {
		action, op = "resume", "input"
	}
	p, err := s.sendRoute(ctx, action, m)
	if err != nil {
		yield(nil, apiError(err))
		return true
	}
	if m.Resolution != "" && m.Resolution != p.Resolution {
		yield(nil, apiError(protocol.ErrState))
		return true
	}
	if m.TaskID != "" {
		prior, err := s.repo.Get(ctx, p.Alias, m.TaskID, false)
		if err != nil {
			yield(nil, apiError(err))
			return true
		}
		if prior.ContextID != m.ContextID || prior.Alias != p.Alias || prior.ID != m.TaskID {
			yield(nil, apiError(protocol.ErrDenied))
			return true
		}
		if prior.Status == "waiting_auth" {
			op = "auth"
		}
	}
	if err := s.prepareMember(ctx, &p, m.TaskID == ""); err != nil {
		yield(nil, apiError(err))
		return true
	}
	if p.Remote == nil {
		return false
	}
	// Outbound streams fall through to Send, which charges the request once.
	if err := s.checkSendLimit(ctx, m.TaskID == ""); err != nil {
		yield(nil, apiError(err))
		return true
	}
	s.runDirectStream(ctx, p, m, op, attach, yield)
	return true
}

func (s *dispatch) SubscribeStream(ctx context.Context, alias, id string, attach attachFunc, yield func(sdk.Event, error) bool) bool {
	p, err := s.route(ctx, protocol.Target{Action: "read", Alias: alias, TaskID: id})
	if err != nil {
		yield(nil, apiError(err))
		return true
	}
	t, err := s.repo.Get(ctx, p.Alias, id, false)
	if err != nil {
		yield(nil, apiError(err))
		return true
	}
	if t.Alias != p.Alias || t.ID != id {
		yield(nil, apiError(protocol.ErrDenied))
		return true
	}
	if p.Remote == nil {
		return false
	}
	if t.Terminal() {
		yield(nil, sdk.ErrUnsupportedOperation)
		return true
	}
	s.runDirectStream(ctx, p, protocol.Message{Alias: p.Alias, TaskID: id, ContextID: t.ContextID}, "reconcile", attach, yield)
	return true
}

func (s *dispatch) runDirectStream(ctx context.Context, p Route, m protocol.Message, op string, attach attachFunc, yield func(sdk.Event, error) bool) {
	authCfg, agentID, err := s.buildRemoteAuth(p)
	if err != nil {
		yield(nil, apiError(err))
		return
	}
	req := remote.Request{
		Operation: op, MessageID: m.MessageID, TaskID: p.RemoteTask, ContextID: p.RemoteContext,
		Input: m.Input, Parts: partsFromContext(ctx), Metadata: mount.Attach(nil, p.Mounts), AgentID: agentID, Auth: authCfg, Allowlist: s.Allowlist,
	}
	upstreamStreaming := p.RemoteMember != nil && p.RemoteMember.Streaming
	sent := time.Now().UTC()
	p.RemoteDispatch = &sent
	acc := &directStreamAcc{s: s, p: p, msg: m, attach: attach, meta: map[string]any{}, artifacts: map[sdk.ArtifactID]*sdk.Artifact{}}
	if m.TaskID != "" {
		acc.local = protocol.Task{ID: m.TaskID, ContextID: m.ContextID, Alias: p.Alias, Status: "running"}
	}
	for ev, err := range remote.Stream(ctx, *p.Remote, upstreamStreaming, s.httpClient(true), req) {
		if err != nil {
			yield(nil, apiError(err))
			return
		}
		if !acc.handle(ctx, ev, yield) {
			return
		}
	}
}
