package corgi

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"time"
)

type State string

const (
	Initializing State = "INITIALIZING"
	Handshaking  State = "HANDSHAKING"
	Available    State = "AVAILABLE"
	Unavailable  State = "UNAVAILABLE"
	Suspended    State = "SUSPENDED"
	Unauthorized State = "UNAUTHORIZED"
	Archived     State = "ARCHIVED"
	Closed       State = "CLOSED"
)

type Status struct {
	Registration, BindingID string
	BindingRevision         int64
	ValidUntil              time.Time
	ProjectID, Alias, Kind  string
	State                   State
	Enabled                 bool
	Reason                  string
	Revision                int64
	ObservedAt              time.Time
}
type StatusEvent struct {
	Type, ProjectID, Alias string
	Before, After          Status
	Reason                 string
	Revision               int64
	ObservedAt             time.Time
}
type ProjectUnavailableError struct {
	Status Status
	Cause  error
}

func (e *ProjectUnavailableError) Error() string {
	return fmt.Sprintf("corgi: project %s %s (%s)", e.Status.ProjectID, e.Status.State, e.Status.Reason)
}

type AgentUnavailableError struct {
	Status Status
	Cause  error
}

func (e *AgentUnavailableError) Error() string {
	return fmt.Sprintf("corgi: target %s unavailable (%s)", e.Status.Alias, e.Status.Reason)
}

// Each subscriber drains its own ordered queue outside the state lock.
type listener struct {
	queue  []StatusEvent
	wake   chan struct{}
	active bool
}

func (l *listener) stop() { l.active = false; l.queue = nil; close(l.wake) }

// Subscribe returns an idempotent unsubscribe function. Callbacks run in order per listener.
func (c *Connection) Subscribe(fn func(StatusEvent)) func() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || fn == nil {
		return func() {}
	}
	l := &listener{wake: make(chan struct{}, 1), active: true}
	c.listeners[l] = true
	go func() {
		for range l.wake {
			for {
				c.mu.Lock()
				if len(l.queue) == 0 {
					c.mu.Unlock()
					break
				}
				event := l.queue[0]
				l.queue = l.queue[1:]
				c.mu.Unlock()
				func() { defer func() { recover() }(); fn(event) }()
			}
		}
	}()
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if l.active {
			delete(c.listeners, l)
			l.stop()
		}
	}
}

func (p *Project) notify(before, after Status) {
	if before.State == after.State && before.Reason == after.Reason && before.Enabled == after.Enabled {
		return
	}
	kind := "project.statusChanged"
	if after.Alias != "" {
		kind = "agent.statusChanged"
	}
	e := StatusEvent{kind, p.id, after.Alias, before, after, after.Reason, p.state.Revision, time.Now()}
	for l := range p.c.listeners {
		l.queue = append(l.queue, e)
		select {
		case l.wake <- struct{}{}:
		default:
		}
	}
}
func effective(project, target Status, alias string) Status {
	if target.State == "" {
		target = Status{State: Unavailable, Reason: "not_ready", Revision: project.Revision}
	}
	target.ProjectID = project.ProjectID
	target.Alias = alias
	if project.State != Available {
		target.State = Unavailable
		target.Reason = project.Reason
		if project.State == Closed {
			target.State = Closed
		}
	}
	return target
}

// transition atomically publishes a snapshot. Callers hold the connection lock.
func (p *Project) transition(state Status, targets map[string]Status) {
	old, previous := p.state, p.targets
	p.state, p.targets = state, targets
	close(p.changed)
	p.changed = make(chan struct{})
	if len(p.c.listeners) > 0 {
		p.notify(old, state)
		aliases := maps.Clone(p.known)
		for k := range previous {
			aliases[k] = true
		}
		for k := range targets {
			aliases[k] = true
		}
		for _, k := range slices.Sorted(maps.Keys(aliases)) {
			p.notify(effective(old, previous[k], k), effective(state, targets[k], k))
		}
	}
	if p.expiry != nil {
		p.expiry.Stop()
		p.expiry = nil
	}
	p.nextExpiry = time.Time{}
	if state.State == Closed || state.State == Unauthorized || state.State == Archived {
		return
	}
	var deadline time.Time
	consider := func(s Status) {
		if s.ObservedAt.IsZero() || s.Reason == "snapshot_expired" {
			return
		}
		d := s.ObservedAt.Add(p.c.opts.SnapshotTTL)
		if !s.ValidUntil.IsZero() && s.ValidUntil.Before(d) {
			d = s.ValidUntil
		}
		if deadline.IsZero() || d.Before(deadline) {
			deadline = d
		}
	}
	consider(state)
	for _, s := range targets {
		consider(s)
	}
	p.nextExpiry = deadline
	if key := p.c.expires; !key.IsZero() && (deadline.IsZero() || key.Before(deadline)) {
		deadline = key
	}
	if !deadline.IsZero() {
		p.expiry = time.AfterFunc(time.Until(deadline), func() { p.c.mu.Lock(); defer p.c.mu.Unlock(); p.root().expire() })
	}
}
func (p *Project) expire() {
	p.c.expireKey()
	now := time.Now()
	if p.nextExpiry.IsZero() || now.Before(p.nextExpiry) {
		return
	}
	expire := func(s Status) Status {
		if !s.ObservedAt.IsZero() && (now.Sub(s.ObservedAt) >= p.c.opts.SnapshotTTL || !s.ValidUntil.IsZero() && !now.Before(s.ValidUntil)) {
			s.State = Unavailable
			s.Reason = "snapshot_expired"
		}
		return s
	}
	next := expire(p.state)
	var targets map[string]Status
	for k, s := range p.targets {
		if v := expire(s); v != s {
			if targets == nil {
				targets = maps.Clone(p.targets)
			}
			targets[k] = v
		}
	}
	if next != p.state || targets != nil {
		if targets == nil {
			targets = p.targets
		}
		p.transition(next, targets)
	}
}
func (p *Project) Status() Status {
	p.c.mu.Lock()
	defer p.c.mu.Unlock()
	p = p.root()
	p.expire()
	return p.state
}
func (p *Project) IsAvailable() bool                        { return p.Status().State == Available }
func (p *Project) WaitUntilReady(ctx context.Context) error { return p.wait(ctx, "") }
func (p *Project) wait(ctx context.Context, alias string) error {
	for {
		p.c.mu.Lock()
		p = p.root()
		p.expire()
		state, ch := p.state, p.changed
		err := p.check(alias)
		terminal := p.problem != nil && p.result == nil
		p.c.mu.Unlock()
		if terminal || err == nil || state.State == Closed || state.State == Archived || state.State == Unauthorized {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ch:
		}
	}
}
func (p *Project) check(alias string) error {
	if p.state.State != Available {
		if p.problem != nil {
			return &ProjectUnavailableError{Status: p.state, Cause: p.problem.clone()}
		}
		return &ProjectUnavailableError{Status: p.state}
	}
	if alias != "" {
		if s := effective(p.state, p.targets[alias], alias); s.State != Available {
			return &AgentUnavailableError{Status: s}
		}
	}
	return nil
}

// Agent binds an agent or group alias locally, including during handshake.
func (p *Project) Agent(alias string) *AgentClient {
	p.c.mu.Lock()
	defer p.c.mu.Unlock()
	p = p.root()
	if !p.c.closed && validSegment(alias) && !p.known[alias] {
		p.known[alias] = true
	}
	return &AgentClient{client: p.c.client, project: p, alias: alias}
}
func (a *AgentClient) Status() Status {
	if a.project == nil {
		return Status{State: Available, Enabled: true}
	}
	p := a.project
	p.c.mu.Lock()
	defer p.c.mu.Unlock()
	p = p.root()
	p.expire()
	return effective(p.state, p.targets[a.alias], a.alias)
}
func (a *AgentClient) IsAvailable() bool { return a.Status().State == Available }
func (a *AgentClient) WaitUntilReady(ctx context.Context) error {
	if a.project == nil {
		return nil
	}
	if !validSegment(a.alias) {
		return &AgentUnavailableError{Status: a.Status()}
	}
	return a.project.wait(ctx, a.alias)
}
func (p *Project) base() string {
	return p.c.client.baseURL + "/v1/projects/" + url.PathEscape(p.Status().ProjectID)
}
