package corgi

import (
	"context"
	"errors"
)

// Subproject owns one reference to a shared discover session.
type Subproject struct {
	client                 SubprojectClient
	external, id, parentID string
	project                *Project
	ctx                    context.Context
	cancel                 context.CancelFunc
}

// Open waits for discovery, including when no agents are configured yet.
// The caller's deadline only governs this wait. Close releases the handle.
func (s SubprojectClient) Open(ctx context.Context, external string) (*Subproject, error) {
	if !externalIDPattern.MatchString(external) || !validRef(s.parent) {
		return nil, configError("invalid_request", "invalid subproject selector")
	}
	c := s.c
	// A slash is invalid in both selectors and in ordinary project refs.
	key := s.parent + "/" + external
	c.mu.Lock()
	c.expireKey()
	if err := ctx.Err(); err != nil {
		c.mu.Unlock()
		return nil, err
	}
	if err := c.ctx.Err(); err != nil {
		c.mu.Unlock()
		return nil, err
	}
	if c.invalid || c.closed {
		c.mu.Unlock()
		return nil, errors.New("corgi: connection closed or key invalid")
	}
	p := c.refs[key]
	if p == nil {
		d := declaration{ref: key, parent: s.parent, external: external, source: "discover", mode: "auto", period: profile(c.opts.HeartbeatProfile)}
		d.body, _ = d.handshakeBody("")
		p = c.start(d, nil)
	}
	p.leases++
	life, cancel := context.WithCancel(c.ctx)
	child := &Subproject{client: s, external: external, project: p, ctx: life, cancel: cancel}
	// Canonicalization may redirect the handle to another in-flight handshake.
	for {
		p = p.root()
		err := ctx.Err()
		if err == nil && p.problem != nil {
			err = p.problem.clone()
		}
		if err == nil {
			err = p.ctx.Err()
		}
		if err == nil && p.result != nil {
			if p.result.ParentProjectID == nil {
				err = invalidHandshake()
			} else {
				child.id, child.parentID = p.id, *p.result.ParentProjectID
				c.mu.Unlock()
				return child, nil
			}
		}
		if err != nil {
			c.mu.Unlock()
			child.Close()
			return nil, child.wrap(err, "")
		}
		changed := c.changed
		c.mu.Unlock()
		select {
		case <-ctx.Done():
		case <-life.Done():
		case <-changed:
		}
		c.mu.Lock()
	}
}

func (h *Subproject) wrap(err error, name string) error {
	var sdk *SDKError
	if err == nil || !errors.As(err, &sdk) {
		return err
	}
	problem := sdk.clone()
	problem.ExternalProjectID, problem.AgentName = h.external, name
	if problem.Code == "agent_not_configured" {
		problem.Retryable = false
	}
	if err == sdk {
		return problem
	}
	return errors.Join(problem, err)
}

// Close is idempotent. Directly configured projects retain their connection lifetime.
func (h *Subproject) Close() {
	c := h.client.c
	c.mu.Lock()
	defer c.mu.Unlock()
	if h.ctx.Err() != nil {
		return
	}
	h.cancel()
	p := h.project.root()
	p.leases--
	if p.leases != 0 || p.persistent {
		return
	}
	for ref, v := range c.refs {
		if v == p {
			delete(c.refs, ref)
		}
	}
	p.stop(Closed, "closed")
}

func (h *Subproject) operation(ctx context.Context) (context.Context, func()) {
	call, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(h.ctx, cancel)
	if h.ctx.Err() != nil {
		cancel()
	}
	return call, func() { stop(); cancel() }
}

// Status reads the authoritative six-state detail without starting another timer.
func (h *Subproject) Status(ctx context.Context) (*SubprojectDetail, error) {
	ctx, done := h.operation(ctx)
	defer done()
	detail, err := h.client.GetSubproject(ctx, h.id)
	c := h.client.c
	c.mu.Lock()
	defer c.mu.Unlock()
	p := h.project.root()
	if err != nil {
		if api, ok := IsAPIError(err); ok && (api.StatusCode == 403 || api.StatusCode == 404) && (p.ctx.Err() == nil || p.state.State == Archived) {
			p.stop(Unauthorized, api.Code)
		}
		return nil, h.wrap(err, "")
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if p.ctx.Err() != nil && !(p.state.State == Archived && detail.Status == "ARCHIVED") {
		return nil, p.ctx.Err()
	}
	if detail.ExternalProjectID != h.external || detail.ParentProjectID != h.parentID {
		return nil, badSubproject(h.external)
	}
	return detail, nil
}

// Refresh joins a running heartbeat or requests a fresh execution snapshot.
func (h *Subproject) Refresh(ctx context.Context) error {
	ctx, done := h.operation(ctx)
	defer done()
	c := h.client.c
	c.mu.Lock()
	archived := h.project.root().state.State == Archived
	c.mu.Unlock()
	// An archived child has no execution snapshot to refresh.
	if archived {
		return ctx.Err()
	}
	return h.wrap(h.project.Refresh(ctx), "")
}

// Invoke sends once against the child's current binding.
func (h *Subproject) Invoke(ctx context.Context, name string, req SendMessageRequest, opts ...CallOption) (*Task, error) {
	ctx, done := h.operation(ctx)
	defer done()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	task, err := h.project.Agent(name).SendMessage(ctx, req, opts...)
	return task, h.wrap(err, name)
}

// A denial under another parent must not evict a valid session.
func (s SubprojectClient) rejectChild(id string, err error) {
	api, ok := IsAPIError(err)
	if !ok || api.Code != "project_inaccessible" && api.Code != "project_archived" {
		return
	}
	s.c.mu.Lock()
	defer s.c.mu.Unlock()
	if p := s.c.refs[id]; p != nil && p.declaration.parent == s.parent {
		p.reject(api, "")
	}
}

func (s SubprojectClient) denyExternal(external string) {
	s.c.mu.Lock()
	defer s.c.mu.Unlock()
	if p := s.c.refs[s.parent+"/"+external]; p != nil && p.ctx.Err() == nil {
		p.stop(Unauthorized, "project_inaccessible")
	}
}

func (s SubprojectClient) observe(item SubprojectSummary) {
	if item.Status != "ARCHIVED" {
		return
	}
	s.c.mu.Lock()
	defer s.c.mu.Unlock()
	if p := s.c.refs[item.ID]; p != nil && p.ctx.Err() == nil {
		p.stop(Archived, "project_archived")
	}
}
