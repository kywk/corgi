package main

import (
	"slices"
	"strings"

	corgi "github.com/whippet/corgi/sdks/go"
)

type identity struct{ kind, name string }

// Handshake errors with an index refer to resources. Registration errors
// index agents and resources separately, so match omitted entries by kind
// and name before assigning an error.
func (r *report) manifest(m corgi.Manifest, p corgi.ProjectResult) {
	status := r.Command == "manifest status"
	r.Code = "planned"
	if status {
		r.Code = "enabled"
	}
	submitted := map[identity]corgi.RegistrationItem{}
	if reg := p.Registration; reg != nil {
		if !registrationID.MatchString(reg.RegistrationID) {
			r.fail(6, "invalid_response", nil)
			return
		}
		r.RegistrationID, r.Code = reg.RegistrationID, "submitted"
		for _, x := range reg.Items {
			submitted[identity{x.Kind, x.Name}] = x
		}
	}
	resourceErrors := map[int]*corgi.SDKError{}
	for _, e := range p.Errors {
		if e.Index != nil && *e.Index >= 0 && *e.Index < len(m.Resources) {
			resourceErrors[*e.Index] = &e
		} else {
			r.consider(e.Code, &e, true)
		}
	}
	var problems []corgi.SDKError
	if p.Registration != nil {
		problems = p.Registration.Errors
	}
	matched := make([]bool, len(problems))
	appendItem := func(v item, index int, required, enabled bool, e *corgi.SDKError) {
		if x, ok := submitted[identity{v.Kind, v.Name}]; ok {
			v.Status, _ = classify(x.Status)
			if v.Status == "" {
				v.Status = "unknown"
			}
			v.Reasons = nil
			e = x.Error
			v.explain("", e)
		} else {
			for i, problem := range problems {
				if problem.Index != nil && *problem.Index == index {
					matched[i] = true
					e = &problem
					v.Status, _ = classify(e.Code)
					v.explain("", e)
				}
			}
		}
		r.Items = append(r.Items, v)
		if !required || r.Command == "manifest plan" {
			return
		}
		if e != nil {
			r.consider(e.Code, e, false)
		}
		r.consider(v.Status, e, false)
		for _, reason := range v.Reasons {
			r.consider(reason, e, false)
		}
		if status && !enabled {
			r.consider(v.Status, e, true)
			if r.exit == 0 {
				r.fail(4, "not_enabled", e)
			}
		}
	}
	if len(m.Resources) > 0 {
		name := m.Resources[0].Name
		if i := strings.LastIndexByte(name, '.'); i > 0 {
			name = name[:i]
		}
		if _, ok := submitted[identity{"namespace", name}]; ok {
			appendItem(item{Name: name, Kind: "namespace"}, -1, true, false, nil)
		}
	}
	for i, res := range m.Resources {
		v := item{Name: res.Name, Kind: res.Kind, Status: "present"}
		if slices.Contains(p.Missing, res) {
			v.Status = "missing"
		}
		if e := resourceErrors[i]; e != nil {
			v.Status, _ = classify(e.Code)
			v.explain("", e)
		}
		appendItem(v, i, true, v.Status == "present", resourceErrors[i])
	}
	for i, demand := range m.Agents {
		if i >= len(p.Agents) || p.Agents[i].Name != demand.Name {
			r.fail(6, "invalid_response", nil)
			return
		}
		a := p.Agents[i]
		v := agentItem(a.Name, a.Registration, a.Enabled, a.Reason, a.Error)
		appendItem(v, i, demand.Required, a.Enabled && !a.PendingApproval && v.Status == "enabled", a.Error)
	}
	for i, e := range problems {
		if !matched[i] {
			r.consider(e.Code, &e, true)
		}
	}
}
