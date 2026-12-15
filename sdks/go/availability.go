package corgi

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"time"
)

type ProjectInfo struct {
	ID              string  `json:"id"`
	Name            string  `json:"name"`
	Slug            string  `json:"slug"`
	ParentProjectID *string `json:"parentProjectId"`
}
type ProjectPage struct {
	Items      []ProjectInfo `json:"items"`
	NextCursor string        `json:"next_cursor"`
}

type availability struct {
	Alias, Kind, Reason string
	Enabled, Available  bool
}
type snapshot struct {
	ProjectID string
	Revision  *int64
	Project   *availability
	Targets   []availability
}

var invalidResponse = errors.New("corgi: invalid availability response")

// One worker per project. A denial increments epoch so an outstanding
// response cannot undo it, even when both carry the same revision.
func (p *Project) run(ctx context.Context, wake <-chan struct{}) {
	o := p.c.opts
	if !p.handshake(ctx) {
		return
	}
	backoff := o.InitialBackoff
	for ctx.Err() == nil {
		err := p.refresh(ctx)
		if ctx.Err() != nil {
			return
		}
		delay := o.RefreshInterval
		if err != nil {
			delay = backoff
			backoff = min(backoff*2, o.MaxBackoff)
			if api, ok := IsAPIError(err); ok {
				delay = max(delay, api.RetryAfter)
			}
		} else {
			backoff = o.InitialBackoff
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-wake:
			timer.Stop()
		case <-timer.C:
		}
	}
}

// Only discovery with an explicitly usable binding can continue to the
// publication checks. Manifest requirements never fall back to aliases.
func (p *Project) handshake(ctx context.Context) bool {
	c := p.c
	c.mu.Lock()
	d := p.declaration
	c.mu.Unlock()
	h, err := c.compare(ctx, d)
	c.mu.Lock()
	defer c.mu.Unlock()
	if ctx.Err() != nil {
		return false
	}
	if err != nil {
		return p.controlFailure(err)
	}
	item := h.Projects[0]
	if p.id != "" && p.id != item.ID {
		return p.controlFailure(invalidHandshake())
	}
	if other := c.refs[item.ID]; other != nil && other != p {
		if d.source != other.declaration.source || d.manifest.ManifestHash != other.declaration.manifest.ManifestHash || d.mode != other.declaration.mode {
			return p.controlFailure(versionConflict())
		}
		if other.id == item.ID {
			p.mergeInto(other)
			return false
		}
		other.mergeInto(p)
	}
	p.id = item.ID
	c.refs[item.ID] = p
	if item.Slug != nil && c.refs[*item.Slug] == nil {
		c.refs[*item.Slug] = p
	}
	p.discover = slices.Contains(item.Permissions.Actions, "discover")
	if d.source != "discover" {
		c.mu.Unlock()
		err = c.submit(ctx, d, &item, false)
		c.mu.Lock()
		if ctx.Err() != nil {
			return false
		}
		if err != nil {
			if !errors.As(err, &p.problem) || p.problem.Category == "AuthenticationError" {
				return p.controlFailure(err)
			}
			item.Errors = append(item.Errors, *p.problem)
		}
	}
	p.result = &item
	state := Status{ProjectID: p.id, State: Available, Enabled: item.Available, Revision: item.Revision}
	if !item.Available {
		state.State = Unavailable
		state.Reason = "project_unavailable"
	}
	targets := map[string]Status{}
	poll := false
	for _, a := range item.Agents {
		reason := a.Reason
		if reason == "" {
			reason = a.Registration
		}
		if a.BindingID != "" && a.Available && reason == "" {
			reason = "native_binding_required"
		} else if reason == "" || reason == "enabled" {
			reason = "unassigned"
		}
		targets[a.Name] = Status{ProjectID: p.id, Alias: a.Name, Kind: "agent", State: Unavailable, Enabled: a.Enabled, Reason: reason, Revision: item.Revision, Registration: a.Registration, BindingID: a.BindingID, BindingRevision: a.BindingRevision}
		if d.source == "discover" && p.canInvoke(a) {
			poll = true
		}
	}
	if poll && item.Available {
		state.State = Handshaking
	}
	p.transition(state, targets)
	return state.State == Handshaking
}

func (p *Project) controlFailure(err error) bool {
	if !errors.As(err, &p.problem) {
		p.problem = &SDKError{Category: "HandshakeError", Code: "invalid_response"}
	}
	switch p.problem.Category {
	case "AuthenticationError":
		p.c.invalidate(p.problem.Code)
	case "AuthorizationError":
		p.stop(Unauthorized, p.problem.Code)
	default:
		p.stop(Unavailable, p.problem.Code)
	}
	return false
}

var bindingIDPattern = regexp.MustCompile(`^bind_[a-zA-Z0-9_-]{1,123}$`)

func (p *Project) canInvoke(a AgentStatus) bool {
	return a.Enabled && a.Available && a.Error == nil && !a.PendingApproval &&
		(a.Reason == "" || a.Reason == "capacity_busy") &&
		(a.Online == "online" || a.AllowQueue && (a.Online == "offline" || a.Online == "unknown")) &&
		(a.Registration == "" || a.Registration == "enabled") && bindingIDPattern.MatchString(a.BindingID) && a.BindingRevision > 0 &&
		slices.Contains(p.result.Permissions.Actions, "invoke") && time.Now().Before(a.StatusValidUntil)
}

func (p *Project) mergeInto(other *Project) {
	p.cancel()
	if p.expiry != nil {
		p.expiry.Stop()
	}
	p.canonical = other
	close(p.changed)
	for ref, v := range p.c.refs {
		if v == p {
			p.c.refs[ref] = other
		}
	}
	maps.Copy(other.known, p.known)
}
func (p *Project) refresh(ctx context.Context) error {
	p.c.mu.Lock()
	epoch := p.epoch
	path := p.c.client.baseURL + "/v1/projects/" + url.PathEscape(p.id) + "/availability"
	p.c.mu.Unlock()
	check, cancel := context.WithTimeout(ctx, p.c.opts.CheckTimeout)
	defer cancel()
	var s snapshot
	data, _, err := p.c.client.doBuffered(check, http.MethodGet, path, nil, http.Header{"Accept": {MediaTypeJSON}}, false, callOptions{})
	if err == nil {
		err = json.Unmarshal(data, &s)
	}
	p.c.mu.Lock()
	defer p.c.mu.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	p.expire()
	if api, ok := IsAPIError(err); ok && api.StatusCode == 401 {
		return p.failure(err)
	}
	if epoch != p.epoch {
		return nil
	}
	if err != nil {
		return p.failure(err)
	}
	if s.ProjectID != p.id || s.Project == nil || s.Revision == nil || *s.Revision < p.state.Revision {
		return p.failure(invalidResponse)
	}
	now := time.Now()
	status := func(v availability) Status {
		st := Status{ProjectID: p.id, Revision: *s.Revision, ObservedAt: now, Alias: v.Alias, Kind: v.Kind, Enabled: v.Enabled, State: Unavailable, Reason: v.Reason}
		if v.Enabled && v.Available {
			st.State = Available
		}
		return st
	}
	project := status(*s.Project)
	switch project.Reason {
	case "project_archived":
		p.stop(Archived, project.Reason)
		return nil
	case "project_suspended":
		project.State = Suspended
	}
	publications := make(map[string]availability, len(s.Targets))
	for _, v := range s.Targets {
		if _, duplicate := publications[v.Alias]; duplicate || !validSegment(v.Alias) {
			return p.failure(invalidResponse)
		}
		publications[v.Alias] = v
	}
	targets := map[string]Status{}
	for _, a := range p.result.Agents {
		if !p.canInvoke(a) {
			st := p.targets[a.Name]
			st.State = Unavailable
			if !a.StatusValidUntil.IsZero() && !now.Before(a.StatusValidUntil) {
				st.Reason = "status_expired"
			}
			targets[a.Name] = st
			continue
		}
		if v, ok := publications[a.Name]; ok {
			st := status(v)
			st.BindingID, st.BindingRevision, st.Registration = a.BindingID, a.BindingRevision, a.Registration
			st.ValidUntil = a.StatusValidUntil
			targets[a.Name] = st
		}
	}
	p.transition(project, targets)
	return nil
}
func (p *Project) failure(err error) error {
	if api, ok := IsAPIError(err); ok {
		if p.reject(api, "", false) {
			return nil
		}
		if api.StatusCode == 400 || api.StatusCode == 409 || api.StatusCode == 403 || api.StatusCode == 404 {
			p.stop(Unavailable, api.Code)
			return nil
		}
	}
	if p.state.State == Handshaking {
		p.transition(Status{State: Unavailable, ProjectID: p.id, Reason: "check_failed", Revision: p.state.Revision}, p.targets)
	}
	return err
}

// reject applies explicit Gateway decisions only. Task errors do not imply
// that an agent has been disabled.
func (p *Project) reject(e *APIError, alias string, business bool) bool {
	if e.StatusCode == 401 {
		p.c.invalidate("key_invalid")
		return true
	}
	if p.state.State == Archived || p.state.State == Unauthorized || p.state.State == Closed {
		return false
	}
	switch {
	case e.StatusCode == 404 && e.Code == "project_inaccessible":
		p.stop(Unauthorized, e.Code)
		return true
	case e.Code == "project_archived":
		p.stop(Archived, e.Code)
		return true
	case e.StatusCode == 403 && e.Code == "project_suspended":
		next := p.state
		next.State = Suspended
		next.Enabled = false
		next.Reason = e.Code
		p.transition(next, p.targets)
	case alias != "" && (e.StatusCode == 403 && (e.Code == "target_disabled" || e.Code == "action_denied") || e.StatusCode == 404 && e.Code == "target_inaccessible"):
		targets := maps.Clone(p.targets)
		s := effective(p.state, targets[alias], alias)
		s.State = Unavailable
		s.Reason = e.Code
		if e.Code == "target_disabled" {
			s.Enabled = false
		}
		targets[alias] = s
		p.transition(p.state, targets)
	default:
		return false
	}
	p.epoch++
	if business {
		p.signal()
	}
	return true
}
