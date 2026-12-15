package corgi

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/url"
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

type handshake struct {
	Workspace struct{ ID string }
	APIKey    struct{ ExpiresAt time.Time }
	Projects  []struct {
		ProjectInfo
		AccessClient string `json:"accessClient"`
		Index        *int
		Permissions  struct {
			Access  bool
			Actions []string
		}
	}
	Errors []struct {
		Index *int
		Code  string
	}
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
	backoff := o.InitialBackoff
	hello := true
	for ctx.Err() == nil {
		var err error
		if hello {
			err = p.handshake(ctx)
			if err == nil {
				hello = false
				backoff = o.InitialBackoff
				continue
			}
		} else {
			err = p.refresh(ctx)
		}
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
func (p *Project) fetch(ctx context.Context, path string, body []byte, out any) error {
	ctx, cancel := context.WithTimeout(ctx, p.c.opts.CheckTimeout)
	defer cancel()
	method := http.MethodGet
	headers := http.Header{"Accept": {MediaTypeJSON}}
	if body != nil {
		method = http.MethodPost
		headers.Set("Content-Type", MediaTypeJSON)
	}
	data, _, err := p.c.client.doBuffered(ctx, method, path, body, headers, false, callOptions{})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}
func (p *Project) handshake(ctx context.Context) error {
	c := p.c
	c.mu.Lock()
	ref := p.ref
	if p.id != "" {
		ref = p.id
	}
	c.mu.Unlock()
	body, _ := json.Marshal(map[string][]string{"projects": {ref}})
	var h handshake
	err := p.fetch(ctx, c.client.baseURL+"/v1/handshake", body, &h)
	c.mu.Lock()
	defer c.mu.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return p.failure(err, "")
	}
	if len(h.Errors) > 0 {
		if len(h.Errors) == 1 && h.Errors[0].Index != nil && *h.Errors[0].Index == 0 && h.Errors[0].Code == "project_inaccessible" {
			p.stop(Unauthorized, "project_inaccessible")
			return nil
		}
		return p.failure(invalidResponse, "")
	}
	if len(h.Projects) != 1 || h.Workspace.ID == "" || c.workspace != "" && c.workspace != h.Workspace.ID {
		return p.failure(invalidResponse, "")
	}
	item := h.Projects[0]
	if p.id != "" && p.id != item.ID || item.Index == nil || *item.Index != 0 || !validSegment(item.ID) || ref != item.ID && ref != item.Slug || !item.Permissions.Access {
		return p.failure(invalidResponse, "")
	}
	c.workspace = h.Workspace.ID
	if !h.APIKey.ExpiresAt.IsZero() && (c.expires.IsZero() || h.APIKey.ExpiresAt.Before(c.expires)) {
		c.expires = h.APIKey.ExpiresAt
	}
	c.expireKey()
	if c.invalid {
		return nil
	}
	if other := c.refs[item.ID]; other != nil && other != p && other.id == item.ID {
		p.mergeInto(other)
		return nil
	}
	p.id = item.ID
	if other := c.refs[item.ID]; other != nil && other != p {
		other.mergeInto(p)
	}
	c.refs[item.ID] = p
	if item.Slug != "" && c.refs[item.Slug] == nil {
		c.refs[item.Slug] = p
	}
	p.discover = slices.Contains(item.Permissions.Actions, "discover")
	p.transition(Status{ProjectID: p.id, State: Handshaking, Revision: p.state.Revision}, p.targets)
	return nil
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
	for alias := range p.known {
		if !other.known[alias] && !other.discover && other.state.State != Handshaking {
			other.signal()
		}
		other.known[alias] = true
	}
}
func (p *Project) refresh(ctx context.Context) error {
	if err := p.poll(ctx, ""); err != nil {
		return err
	}
	p.c.mu.Lock()
	if ctx.Err() != nil || p.discover || p.state.State != Available {
		p.c.mu.Unlock()
		return nil
	}
	aliases := slices.Sorted(maps.Keys(p.known))
	p.c.mu.Unlock()
	var failure error
	for _, alias := range aliases {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := p.poll(ctx, alias); err != nil {
			failure = err
		}
	}
	return failure
}
func (p *Project) poll(ctx context.Context, alias string) error {
	p.c.mu.Lock()
	epoch := p.epoch
	path := p.c.client.baseURL + "/v1/projects/" + url.PathEscape(p.id) + "/availability"
	p.c.mu.Unlock()
	if alias != "" {
		path += "?alias=" + url.QueryEscape(alias)
	}
	var s snapshot
	err := p.fetch(ctx, path, nil, &s)
	p.c.mu.Lock()
	defer p.c.mu.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	p.expire()
	if api, ok := IsAPIError(err); ok && api.StatusCode == 401 {
		return p.failure(err, alias)
	}
	if epoch != p.epoch {
		return nil
	}
	if err != nil {
		return p.failure(err, alias)
	}
	if s.ProjectID != p.id || s.Project == nil || s.Revision == nil || *s.Revision < p.state.Revision {
		return p.failure(invalidResponse, alias)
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
	if alias != "" && project.State == Available {
		// A precise result can refresh only its alias, not the full snapshot.
		project = p.state
		project.Revision = *s.Revision
	}
	targets := map[string]Status{}
	if !p.discover {
		targets = maps.Clone(p.targets)
		if alias != "" {
			delete(targets, alias)
		}
	}
	if p.discover || alias != "" {
		for _, v := range s.Targets {
			if !validSegment(v.Alias) || alias != "" && v.Alias != alias {
				return p.failure(invalidResponse, alias)
			}
			targets[v.Alias] = status(v)
		}
	}
	p.transition(project, targets)
	return nil
}
func (p *Project) failure(err error, alias string) error {
	if api, ok := IsAPIError(err); ok {
		if p.reject(api, alias, false) {
			return nil
		}
		if api.StatusCode == 400 || api.StatusCode == 409 || api.StatusCode == 403 || api.StatusCode == 404 {
			if alias != "" {
				return err
			}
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
