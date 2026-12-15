package corgi

import (
	"context"
	"errors"
	"maps"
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

var invalidResponse = errors.New("corgi: invalid availability response")

func (p *Project) handshake(ctx context.Context) {
	c := p.c
	c.mu.Lock()
	d := p.declaration
	c.mu.Unlock()
	h, err := c.compare(ctx, d)
	c.mu.Lock()
	defer c.mu.Unlock()
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		p.controlFailure(err)
		return
	}
	item := h.Projects[0]
	if p.id != "" && p.id != item.ID {
		p.controlFailure(invalidHandshake())
		return
	}
	if other := c.refs[item.ID]; other != nil && other != p {
		if d.source != other.declaration.source || d.manifest.ManifestHash != other.declaration.manifest.ManifestHash || d.mode != other.declaration.mode {
			p.controlFailure(versionConflict())
			return
		}
		if other.id == item.ID {
			p.mergeInto(other)
			return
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
			return
		}
		if err != nil {
			if !errors.As(err, &p.problem) || p.problem.Category == "AuthenticationError" {
				p.controlFailure(err)
				return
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
	now := time.Now()
	for _, a := range item.Agents {
		st := Status{
			ProjectID: p.id, Alias: a.Name, Kind: "agent", State: Unavailable,
			Enabled: a.Enabled, Reason: a.Reason, Revision: item.Revision,
			Registration: a.Registration, BindingID: a.BindingID, BindingRevision: a.BindingRevision,
		}
		if a.Available && a.Enabled && a.Error == nil && !a.PendingApproval &&
			(a.Reason == "" || a.Reason == "capacity_busy") && (a.Registration == "" || a.Registration == "enabled") {
			st.ObservedAt = now
			if !a.ObservedAt.IsZero() && a.ObservedAt.Before(now) {
				st.ObservedAt = a.ObservedAt
			}
			st.ValidUntil = a.StatusValidUntil
			if slices.Contains(item.Permissions.Actions, "invoke") || slices.Contains(item.Permissions.Actions, "resume") {
				st.State = Available
			} else {
				st.Reason = "permission_denied"
			}
		} else if st.Reason == "" {
			st.Reason = a.Registration
			if st.Reason == "" || st.Reason == "enabled" {
				st.Reason = "unassigned"
			}
		}
		targets[a.Name] = st
	}
	p.transition(state, targets)
}

func (p *Project) controlFailure(err error) {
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
}

var bindingIDPattern = regexp.MustCompile(`^bind_[a-zA-Z0-9_-]{1,123}$`)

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

// reject applies explicit Gateway decisions only. Task errors do not imply
// that an agent has been disabled.
func (p *Project) reject(e *APIError, alias string) bool {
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
	case alias != "" && (e.Code == "resource_revoked" || e.Code == "binding_disabled" || e.StatusCode == 403 && (e.Code == "target_disabled" || e.Code == "action_denied") || e.StatusCode == 404 && e.Code == "target_inaccessible"):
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

	return true
}
