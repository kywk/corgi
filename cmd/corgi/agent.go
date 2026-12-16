package main

import (
	"context"
	"encoding/json"

	corgi "github.com/whippet/corgi/sdks/go"
)

// Discover without sending declarations or mixing in unassigned requirements.
// Retain both identity checks when the manifest pins a project and client.
func (r *report) list(ctx context.Context, opts corgi.Options, m corgi.Manifest) {
	raw, err := m.HandshakeProject("manifest")
	if err != nil {
		r.problem(err)
		return
	}
	var scope struct {
		Ref          json.RawMessage
		AccessClient string
	}
	var ref corgi.ManifestProject
	if json.Unmarshal(raw, &scope) != nil || json.Unmarshal(scope.Ref, &ref.ID) != nil && json.Unmarshal(scope.Ref, &ref) != nil {
		r.fail(2, "invalid_request", nil)
		return
	}
	opts.Manifest = nil
	opts.Projects = []string{ref.ID}
	h, err := corgi.Plan(ctx, opts)
	if err != nil {
		r.problem(err)
		return
	}
	p := h.Projects[0]
	if scope.AccessClient != "" && scope.AccessClient != p.AccessClient || ref.Slug != "" && (p.Slug == nil || ref.Slug != *p.Slug) {
		r.fail(3, "access_client_mismatch", nil)
		return
	}
	r.Code = "listed"
	for _, e := range p.Errors {
		r.consider(e.Code, &e, true)
	}
	for _, a := range p.Agents {
		v := agentItem(a.Name, a.Registration, a.Enabled, a.Reason, a.Error)
		r.Items = append(r.Items, v)
	}
}

func agentItem(name, registration string, enabled bool, reason string, e *corgi.SDKError) item {
	status, _ := classify(registration)
	if status == "" {
		if enabled {
			status = "enabled"
		} else if reason != "" && reason != "unassigned" {
			status, _ = classify(reason)
		} else {
			status = "missing"
		}
	}
	v := item{Name: name, Status: status, Kind: "agent"}
	v.explain(reason, e)
	return v
}

func (o options) agent(ctx context.Context, opts corgi.Options, r *report) {
	parent := ctx
	wait := o.command == "agent wait"
	if wait {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, o.timeout)
		defer cancel()
	}
	c, err := corgi.Connect(parent, opts)
	if err != nil {
		r.problem(err)
		return
	}
	defer c.Close()
	a := c.Agent(o.name)
	switch {
	case !wait:
		err = c.Project("").WaitForHandshake(ctx)
	case o.ready:
		err = a.WaitUntilReady(ctx)
	default:
		err = a.WaitUntilAvailable(ctx)
	}
	s := a.Status()
	v := agentItem(o.name, s.Registration, s.Enabled, s.Reason, s.Error)
	if !wait {
		v.Dimensions = &Dimensions{s.Enabled, s.Online, s.Available, s.Ready}
	}
	r.Items = append(r.Items, v)
	if err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		} else if e := c.Status().Error; e != nil {
			err = e
		}
		r.problem(err)
		return
	}
	r.Code = "available"
	if o.ready {
		r.Code = "ready"
	}
	if !wait && !s.Available {
		r.consider(s.Reason, s.Error, true)
		if s.Error != nil {
			r.consider(s.Error.Code, s.Error, true)
		}
		r.consider(v.Status, s.Error, true)
		if r.exit == 0 {
			r.fail(4, "not_ready", nil)
		}
	}
}
