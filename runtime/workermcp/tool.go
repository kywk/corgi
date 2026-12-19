package workermcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/whippet/corgi/internal/connector/mcp"
	"github.com/whippet/corgi/runtime"
)

type toolSpec struct {
	ID          string          `json:"tool_id"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
}

type boundTools struct {
	specs []toolSpec
	ids   map[string]bool
	mcp   *mcp.Session
}

func discoverTools(ctx context.Context, cfg config, a assignment) (*boundTools, fault) {
	project, _ := cfg.project(a.WorkspaceID, a.ProjectID)
	tools := &boundTools{specs: []toolSpec{}, ids: make(map[string]bool)}
	bindings := make(map[string]runtime.MCPToolBinding)
	known := make(map[string]toolSpec)
	for _, id := range a.Tools {
		if project.ToolURLs[id] != "" {
			known[id] = cfg.staticTools[id]
		}
		if project.MCP != nil {
			if binding, ok := project.MCP.Tools[id]; ok {
				bindings[id] = binding
			}
		}
	}
	if len(bindings) > 0 {
		session, defs, err := mcp.Discover(ctx, mcp.Config{
			WorkspaceID: a.WorkspaceID, ProjectID: a.ProjectID, Endpoint: project.MCP.Endpoint,
			Token: project.MCP.token, HTTPClient: cfg.domainHTTP, Tools: bindings,
		})
		if err != nil {
			return nil, toolFailed
		}
		for id, d := range defs {
			known[id] = toolSpec{id, d.Description, d.Parameters}
		}
		tools.mcp = session
	}
	for _, id := range a.Tools {
		if spec, ok := known[id]; ok && !tools.ids[id] {
			tools.specs = append(tools.specs, spec)
			tools.ids[id] = true
		}
	}
	return tools, ""
}

func (b *bridge) callTool(ctx context.Context, attemptID, callID, toolID string, raw json.RawMessage) (any, fault) {
	var values map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if !isObject(raw) || decoder.Decode(&values) != nil {
		return nil, invalidRequest
	}
	args, err := json.Marshal(values)
	if err != nil {
		return nil, invalidRequest
	}
	fingerprint := digest(args)

	b.mu.Lock()
	defer b.mu.Unlock()
	if code := b.ownedAttempt(attemptID); code != "" {
		return nil, code
	}
	r, known := b.state.Calls[callID]
	if known && (r.ToolID != toolID || r.Digest != fingerprint) {
		return nil, idempotencyConflict
	}
	if !b.active() {
		return nil, b.inactiveFault()
	}
	if b.state.Finish != nil {
		return nil, invalidState
	}
	if code := b.resourceReadyFault(); code != "" {
		return nil, code
	}
	if !b.tools.ids[toolID] {
		return nil, policyDenied
	}
	for id, previous := range b.state.Calls {
		if previous.ToolID != toolID || previous.Digest != fingerprint {
			continue
		}
		if b.activeCalls[id] {
			return nil, reclaimPending
		}
		if previous.Stage == callDispatched || previous.Stage == callConsuming || previous.Stage == string(toolOutcomeUnknown) {
			return nil, toolOutcomeUnknown
		}
	}
	if code := b.pulse(ctx); code != "" {
		return nil, code
	}
	if !b.active() {
		return nil, b.inactiveFault()
	}
	work, release := b.guard.bind(ctx)
	defer release()
	if known && r.Stage != callPrepared {
		if r.Stage == callComplete {
			if b.assignment.PolicyResources != nil {
				if _, code := b.authorizedToolGrant(work, callID, toolID, args); code != "" {
					return nil, code
				}
			}
			return map[string]json.RawMessage{"output": r.Output}, ""
		}
		return nil, fault(r.Stage)
	}
	project, _ := b.cfg.project(b.state.Lease.WorkspaceID, b.state.Lease.ProjectID)
	if !known {
		r = callReceipt{ToolID: toolID, Digest: fingerprint, Stage: callPrepared}
		if code := b.saveCall(callID, r); code != "" {
			return nil, code
		}
	}
	grant, code := b.authorizedToolGrant(work, callID, toolID, args)
	if code != "" {
		return nil, code
	}
	session := b.tools.mcp
	useMCP := session != nil && project.MCP.Tools[toolID].Name != ""
	if !useMCP {
		r.Stage = callDispatched
		if code := b.saveCall(callID, r); code != "" {
			return nil, code
		}
	}
	b.activeCalls[callID] = true
	b.mu.Unlock()
	var output json.RawMessage
	if useMCP {
		// Validate before redemption. Persist both boundaries under the bridge
		// lock, but keep the upstream network call outside it.
		output, err = session.Call(work, mcp.Grant(grant), args, func(ctx context.Context, g mcp.Grant, normalized json.RawMessage, digest string) (mcp.Grant, error) {
			used, faultCode := b.consumeMCPGrant(ctx, project.MCP.projectKey, runtime.ToolGrant(g), normalized, digest, callID, r)
			if faultCode != "" {
				code = faultCode
				return mcp.Grant{}, mcp.ErrGrant
			}
			return mcp.Grant(used), nil
		})
		if err != nil && code == "" {
			switch err {
			case mcp.ErrArguments:
				code = invalidRequest
			case mcp.ErrGrant, mcp.ErrBinding:
				code = policyDenied
			default:
				code = toolOutcomeUnknown
			}
		}
	} else {
		output, code = executeCallback(work, b.cfg.domainHTTP, project, grant, args)
	}
	b.mu.Lock()
	delete(b.activeCalls, callID)
	if code == toolOutcomeUnknown {
		// Preserve the consuming or dispatched receipt across restarts.
		return nil, code
	}
	if code != "" {
		return nil, b.recordToolFault(callID, r, code)
	}
	r.Stage = callComplete
	if b.active() {
		r.Output = output
	}
	if code := b.saveCall(callID, r); code != "" {
		return nil, code
	}
	if !b.active() {
		return nil, b.inactiveFault()
	}
	if b.assignment.PolicyResources != nil {
		if code := b.pulse(ctx); code != "" {
			return nil, code
		}
		if !b.active() {
			return nil, b.inactiveFault()
		}
	}
	return map[string]json.RawMessage{"output": output}, ""
}

func (b *bridge) saveCall(id string, r callReceipt) fault {
	if b.state.Calls == nil {
		b.state.Calls = make(map[string]callReceipt)
	}
	b.state.Calls[id] = r
	return b.save()
}

func (b *bridge) recordToolFault(id string, r callReceipt, code fault) fault {
	r.Stage = string(code)
	if disk := b.saveCall(id, r); disk != "" {
		return disk
	}
	return code
}

func (b *bridge) grantMatches(g runtime.ToolGrant, toolID string) bool {
	a := b.state.Lease
	return identifier.MatchString(g.ID) && g.ToolID == toolID && g.AttemptID == a.AttemptID && g.TaskID == a.TaskID &&
		g.ProjectID == a.ProjectID && g.WorkspaceID == a.WorkspaceID && g.UserID == a.UserID && !g.ExpiresAt.IsZero()
}

func (b *bridge) authorizedToolGrant(ctx context.Context, callID, toolID string, args json.RawMessage) (runtime.ToolGrant, fault) {
	grant, code := b.gateway.grant(ctx, b.state.Lease.Lease, callID, toolID, args)
	if code = b.observePolicyFault(code); code != "" {
		if !b.active() && code == gatewayUnavailable {
			code = b.inactiveFault()
		}
		return grant, code
	}
	if !b.grantMatches(grant, toolID) {
		return grant, policyDenied
	}
	if !b.active() {
		return grant, b.inactiveFault()
	}
	if !grant.ExpiresAt.After(time.Now()) {
		return grant, staleLease
	}
	return grant, ""
}

func (b *bridge) consumeMCPGrant(ctx context.Context, key string, grant runtime.ToolGrant, args json.RawMessage, digest, callID string, r callReceipt) (runtime.ToolGrant, fault) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.active() || ctx.Err() != nil {
		return runtime.ToolGrant{}, staleLease
	}
	r.Stage = callConsuming
	if code := b.saveCall(callID, r); code != "" {
		return runtime.ToolGrant{}, code
	}
	used, code := b.gateway.consume(ctx, key, grant, args, digest)
	code = b.observePolicyFault(code)
	switch code {
	case gatewayUnavailable, invalidState:
		// Keep the consuming receipt when redemption may have committed.
		code = toolOutcomeUnknown
	case unauthenticated, notFound:
		code = policyDenied
	case "":
		r.Stage = callDispatched
		code = b.saveCall(callID, r)
	}
	return used, code
}

func executeCallback(ctx context.Context, client *http.Client, project projectConfig, grant runtime.ToolGrant, args json.RawMessage) (json.RawMessage, fault) {
	if ctx.Err() != nil {
		return nil, staleLease
	}
	status, body, received := postJSON(ctx, client, project.ToolURLs[grant.ToolID], project.callbackToken, struct {
		Grant     runtime.ToolGrant `json:"grant"`
		Arguments json.RawMessage   `json:"arguments"`
	}{grant, args})
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return nil, policyDenied
	case definitiveFailure(status):
		return nil, toolFailed
	case received && status >= 200 && status < 300 && status != http.StatusAccepted && json.Valid(body):
		return body, ""
	default:
		return nil, toolOutcomeUnknown
	}
}

func definitiveFailure(status int) bool {
	return status >= 400 && status < 500 && status != http.StatusRequestTimeout
}
