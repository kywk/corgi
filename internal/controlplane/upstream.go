package controlplane

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/whippet/corgi/internal/catalog"
	connector "github.com/whippet/corgi/internal/connector/a2a"
	"github.com/whippet/corgi/internal/platform/crypto"
	"github.com/whippet/corgi/internal/platform/httpkit"
	"github.com/whippet/corgi/internal/registry"
	"github.com/whippet/corgi/internal/scheduler"
)

type RuntimeSnapshot struct {
	AvailableSlots, MaxSlots int
	ModelProfile, Role       string
	Skills                   []string
	Crew                     json.RawMessage
	UpdatedAt                time.Time
}

// RuntimeReader returns online Agents only. It may return partial results with an error.
type RuntimeReader func(ctx context.Context, q catalog.Scope, agentIDs []string) (map[string]RuntimeSnapshot, error)
type UpstreamCatalog interface {
	CreateUpstreamAgent(context.Context, catalog.UpstreamAgent) error
	GetUpstreamAgent(context.Context, catalog.Scope, string) (catalog.UpstreamAgent, error)
	ListUpstreamAgents(context.Context, catalog.Scope) ([]catalog.UpstreamAgent, error)
	UpdateUpstreamAgent(context.Context, catalog.UpstreamAgentUpdate) (catalog.UpstreamAgent, error)
	DeleteUpstreamAgent(context.Context, catalog.Scope, string) error
	SetAgentEnabled(context.Context, catalog.Scope, string, bool) error
	Publications(context.Context, catalog.Scope, string) (map[string]catalog.Publication, error)
}
type AgentCredentialStore interface {
	ListAgentCredentials(context.Context, scheduler.AgentKey) ([]scheduler.AgentCredential, error)
	IssueAgentCredential(context.Context, scheduler.AgentKey, string, time.Time) (scheduler.AgentCredential, string, error)
	RotateAgentCredential(context.Context, scheduler.AgentKey, string, string, time.Time) (scheduler.AgentCredential, string, error)
	RevokeAgentCredential(context.Context, scheduler.AgentKey, string) error
}
type UpstreamConfig struct {
	Catalog     UpstreamCatalog
	Credentials AgentCredentialStore
	KeyRing     *crypto.KeyRing
	Allowlist   httpkit.UpstreamAllowlist
	Runtime     RuntimeReader
	ProbeClient *http.Client
}
type optionalNullableString struct {
	Set   bool
	Value *string
}

func (o *optionalNullableString) UnmarshalJSON(b []byte) error {
	o.Set = true
	if string(b) == "null" {
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	o.Value = &s
	return nil
}

// UpstreamOperations registers all 10 /v1/admin/.../upstream-agents* operations.
func UpstreamOperations(cfg UpstreamConfig) map[string]Operation {
	h := upstreamHandler{cfg: cfg}
	cat := func(fn Operation) Operation {
		return func(ctx context.Context, c Command) (any, error) {
			if h.cfg.Catalog == nil {
				return nil, status(503)
			}
			return fn(ctx, c)
		}
	}
	ops := map[string]Operation{"listUpstreamAgents": cat(h.list), "createUpstreamAgent": cat(h.create), "getUpstreamAgent": cat(h.get), "updateUpstreamAgent": cat(h.update), "deleteUpstreamAgent": cat(h.delete), "probeUpstreamAgentCard": h.probe}
	for k, v := range credentialOperations(cfg) {
		ops[k] = cat(v)
	}
	return ops
}

type upstreamHandler struct{ cfg UpstreamConfig }

func agentScope(c Command) catalog.Scope {
	return catalog.Scope{WorkspaceID: c.Path["workspaceId"], ProjectID: c.Path["projectId"]}
}
func upstreamAAD(q catalog.Scope, agentID, ep string) []byte {
	return []byte("catalog_upstream_agents\x00" + q.WorkspaceID + "\x00" + q.ProjectID + "\x00" + agentID + "\x00" + ep)
}
func (h upstreamHandler) list(ctx context.Context, c Command) (any, error) {
	agents, err := h.cfg.Catalog.ListUpstreamAgents(ctx, agentScope(c))
	if err != nil {
		return nil, err
	}
	published, err := h.cfg.Catalog.Publications(ctx, agentScope(c), "")
	if err != nil {
		return nil, err
	}
	live := h.runtimes(ctx, agentScope(c), agents...)
	items := make([]map[string]any, 0, len(agents))
	for _, a := range agents {
		out, _ := summaryAndRuntime(a, live)
		addPublication(out, a, published)
		items = append(items, out)
	}
	return map[string]any{"items": items}, nil
}
func (h upstreamHandler) get(ctx context.Context, c Command) (any, error) {
	a, err := h.cfg.Catalog.GetUpstreamAgent(ctx, agentScope(c), c.Path["agentId"])
	if err != nil {
		return nil, err
	}
	return h.toDetail(ctx, a)
}

type createUpstreamReq struct {
	Alias, Name, ConnectionMode, Role, Endpoint, CardURL, AuthType, Credential string
	AuthConfig                                                                 json.RawMessage
	Capacity                                                                   int
	Enabled                                                                    *bool
}

func (h upstreamHandler) create(ctx context.Context, c Command) (any, error) {
	var req createUpstreamReq
	if json.Unmarshal(c.Body, &req) != nil {
		return nil, status(400)
	}
	q, agentID := agentScope(c), rand.Text()
	ep, card, err := h.resolveInitialCard(ctx, req)
	if err != nil {
		return nil, err
	}
	authType, authCfg := strOr(nil, req.AuthType, "none"), nonEmptyJSON(req.AuthConfig, "{}")
	if err := h.validateAuthInput(authType, authCfg, req.Credential); err != nil {
		return nil, err
	}
	var credRef string
	if req.Credential != "" {
		if h.cfg.KeyRing == nil {
			return nil, status(500)
		}
		if credRef, err = h.cfg.KeyRing.Seal([]byte(req.Credential), upstreamAAD(q, agentID, ep)); err != nil {
			return nil, err
		}
	}
	a := catalog.UpstreamAgent{
		Agent: catalog.Agent{Scope: q, AgentID: agentID, Name: req.Name}, Alias: req.Alias,
		ConnectionMode: req.ConnectionMode, Role: req.Role, Endpoint: ep, AuthType: authType,
		AuthConfig: authCfg, CredentialRef: credRef, Capacity: max(req.Capacity, 1),
		AgentCard: card, RuntimeMeta: json.RawMessage(`{}`), Enabled: true, Version: 1,
	}
	if err := h.cfg.Catalog.CreateUpstreamAgent(ctx, a); err != nil {
		return nil, err
	}
	if req.Enabled != nil && !*req.Enabled {
		if err := h.cfg.Catalog.SetAgentEnabled(ctx, q, agentID, false); err != nil {
			return nil, err
		}
		a.Enabled = false
	}
	return h.toDetail(ctx, a)
}
func (h upstreamHandler) resolveInitialCard(ctx context.Context, req createUpstreamReq) (string, json.RawMessage, error) {
	if req.ConnectionMode == "outbound" {
		return req.Endpoint, json.RawMessage(`{}`), nil
	}
	if req.CardURL != "" {
		res := h.runProbe(ctx, probeReq{CardURL: req.CardURL, AuthType: req.AuthType, AuthConfig: req.AuthConfig, Credential: req.Credential})
		ep, _ := res["endpoint"].(string)
		ep = strOr(nil, req.Endpoint, ep)
		if valid, _ := res["valid"].(bool); !valid || !registry.ValidEndpointURL(ep, h.cfg.Allowlist) {
			return "", nil, status(400)
		}
		return ep, res["agentCard"].(json.RawMessage), nil
	}
	if strings.TrimSpace(req.Endpoint) == "" || !registry.ValidEndpointURL(req.Endpoint, h.cfg.Allowlist) {
		return "", nil, status(400)
	}
	card, _ := json.Marshal(map[string]any{"name": req.Name, "version": "1.0.0", "supportedInterfaces": []map[string]string{{"url": req.Endpoint, "protocolBinding": "HTTP+JSON", "protocolVersion": "1.0"}}})
	return req.Endpoint, card, nil
}
func (h upstreamHandler) validateAuthInput(authType string, authCfgRaw json.RawMessage, secret string) error {
	var cfg connector.AuthConfig
	if len(authCfgRaw) > 0 && json.Unmarshal(authCfgRaw, &cfg) != nil {
		return status(400)
	}
	cfg.Type, cfg.Secret = authType, secret
	if cfg.Type == "" || cfg.Type == "none" {
		return nil
	}
	if secret == "" {
		if cfg.Type == "oauth2_client_credentials" && (cfg.TokenURL == "" || !registry.ValidEndpointURL(cfg.TokenURL, h.cfg.Allowlist)) {
			return status(400)
		}
		return nil
	}
	if cfg.Validate(h.cfg.Allowlist) != nil {
		return status(400)
	}
	return nil
}
func (h upstreamHandler) update(ctx context.Context, c Command) (any, error) {
	var req struct {
		Name, Endpoint, AuthType *string
		AuthConfig               json.RawMessage
		Credential               optionalNullableString
		Capacity                 *int
		Enabled                  *bool
		ExpectedRevision         int64
	}
	if json.Unmarshal(c.Body, &req) != nil || req.ExpectedRevision < 1 {
		return nil, status(400)
	}
	q, agentID := agentScope(c), c.Path["agentId"]
	cur, err := h.cfg.Catalog.GetUpstreamAgent(ctx, q, agentID)
	if err != nil {
		return nil, err
	}
	targetEP := strOr(req.Endpoint, cur.Endpoint, cur.Endpoint)
	if req.Endpoint != nil && cur.ConnectionMode == "direct" && !registry.ValidEndpointURL(targetEP, h.cfg.Allowlist) {
		return nil, status(400)
	}
	var secret string
	if req.Credential.Set && req.Credential.Value != nil {
		secret = *req.Credential.Value
	}
	if err := h.validateAuthInput(strOr(req.AuthType, cur.AuthType, cur.AuthType), nonEmptyJSON(req.AuthConfig, string(cur.AuthConfig)), secret); err != nil {
		return nil, err
	}
	upd := catalog.UpstreamAgentUpdate{Scope: q, AgentID: agentID, ExpectedVersion: req.ExpectedRevision, Name: req.Name, Endpoint: req.Endpoint, AuthType: req.AuthType, AuthConfig: req.AuthConfig, Capacity: req.Capacity, Enabled: req.Enabled}
	if err := h.applyUpdateCredential(q, cur, targetEP, req.Credential, &upd); err != nil {
		return nil, err
	}
	if cur.ConnectionMode == "direct" && req.Endpoint != nil && *req.Endpoint != cur.Endpoint {
		upd.AgentCard = rewriteCardEndpoint(cur.AgentCard, cur.Endpoint, targetEP)
	}
	updated, err := h.cfg.Catalog.UpdateUpstreamAgent(ctx, upd)
	if err != nil {
		return nil, err
	}
	return h.toDetail(ctx, updated)
}
func (h upstreamHandler) applyUpdateCredential(q catalog.Scope, cur catalog.UpstreamAgent, targetEP string, cred optionalNullableString, upd *catalog.UpstreamAgentUpdate) error {
	if cred.Set && (cred.Value == nil || *cred.Value == "") {
		upd.ClearCredentialRef = true
		return nil
	}
	if !cred.Set && (targetEP == cur.Endpoint || cur.CredentialRef == "") {
		return nil
	}
	if h.cfg.KeyRing == nil {
		return status(500)
	}
	plain := []byte{}
	if cred.Set {
		plain = []byte(*cred.Value)
	} else {
		var err error
		if plain, err = h.cfg.KeyRing.Open(cur.CredentialRef, upstreamAAD(q, cur.AgentID, cur.Endpoint)); err != nil {
			return status(500)
		}
	}
	sealed, err := h.cfg.KeyRing.Seal(plain, upstreamAAD(q, cur.AgentID, targetEP))
	if err == nil {
		upd.CredentialRef = &sealed
	}
	return err
}
func rewriteCardEndpoint(cardRaw json.RawMessage, oldEP, newEP string) json.RawMessage {
	var doc map[string]any
	if len(cardRaw) == 0 || json.Unmarshal(cardRaw, &doc) != nil || doc == nil {
		return nil
	}
	ifaces, _ := doc["supportedInterfaces"].([]any)
	var changed bool
	for _, raw := range ifaces {
		if m, ok := raw.(map[string]any); ok && m["url"] == oldEP {
			m["url"], changed = newEP, true
		}
	}
	if !changed {
		return nil
	}
	out, _ := json.Marshal(doc)
	return out
}
func (h upstreamHandler) delete(ctx context.Context, c Command) (any, error) {
	return nil, h.cfg.Catalog.DeleteUpstreamAgent(ctx, agentScope(c), c.Path["agentId"])
}

type probeReq struct {
	CardURL, AuthType, Credential string
	AuthConfig                    json.RawMessage
}

func (h upstreamHandler) probe(ctx context.Context, c Command) (any, error) {
	var req probeReq
	if json.Unmarshal(c.Body, &req) != nil || strings.TrimSpace(req.CardURL) == "" {
		return nil, status(400)
	}
	return h.runProbe(ctx, req), nil
}
func (h upstreamHandler) runProbe(ctx context.Context, req probeReq) map[string]any {
	fail := func(err error) map[string]any {
		return map[string]any{"valid": false, "endpoint": "", "agentCard": json.RawMessage(`{}`), "interfaces": []string{}, "extensions": []string{}, "error": err.Error()}
	}
	var authCfg connector.AuthConfig
	if len(req.AuthConfig) > 0 && json.Unmarshal(req.AuthConfig, &authCfg) != nil {
		return fail(connector.ErrInvalidAuth)
	}
	authCfg.Type, authCfg.Secret = req.AuthType, req.Credential
	client, err := authCfg.WrapClient("probe", h.cfg.ProbeClient, h.cfg.Allowlist, nil)
	if err != nil {
		return fail(err)
	}
	disc, err := (registry.Remote{CardURL: req.CardURL, Allowlist: h.cfg.Allowlist, Timeout: 10 * time.Second}).Discover(ctx, client, nil)
	if err != nil {
		return fail(err)
	}
	ifaces, exts := make([]string, 0, len(disc.Candidate.Interfaces)), disc.Candidate.Extensions
	for _, i := range disc.Candidate.Interfaces {
		ifaces = append(ifaces, i.Binding+" "+i.URL)
	}
	if exts == nil {
		exts = []string{}
	}
	return map[string]any{"valid": true, "endpoint": disc.Candidate.Interfaces[0].URL, "agentCard": nonEmptyJSON(disc.Candidate.Card, "{}"), "interfaces": ifaces, "extensions": exts, "error": nil}
}

// runtimes looks up all outbound Agents at once. Agents that cannot be read
// are shown as offline.
func (h upstreamHandler) runtimes(ctx context.Context, q catalog.Scope, agents ...catalog.UpstreamAgent) map[string]RuntimeSnapshot {
	if h.cfg.Runtime == nil {
		return nil
	}
	ids := make([]string, 0, len(agents))
	for _, a := range agents {
		if a.ConnectionMode == "outbound" {
			ids = append(ids, a.AgentID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	live, _ := h.cfg.Runtime(ctx, q, ids)
	return live
}

// addPublication reports whether consumers can call the Agent, which is
// separate from the Agent accepting work.
func addPublication(out map[string]any, a catalog.UpstreamAgent, published map[string]catalog.Publication) {
	p := published[a.Alias]
	out["published"], out["publicationRevision"] = p.Live, max(p.Revision, 1)
	if p.Publishable > 0 {
		out["publishableRevision"] = p.Publishable
	}
}
func (h upstreamHandler) toDetail(ctx context.Context, a catalog.UpstreamAgent) (map[string]any, error) {
	published, err := h.cfg.Catalog.Publications(ctx, a.Scope, a.Alias)
	if err != nil {
		return nil, err
	}
	out, rt := summaryAndRuntime(a, h.runtimes(ctx, a.Scope, a))
	rtMeta := nonEmptyJSON(a.RuntimeMeta, "{}")
	if rt != nil {
		rtMeta = mergeRuntimeMeta(rtMeta, *rt)
	}
	out["endpoint"], out["authType"], out["authConfig"] = a.Endpoint, strOr(nil, a.AuthType, "none"), nonEmptyJSON(a.AuthConfig, "{}")
	out["credentialConfigured"], out["agentCard"], out["runtimeMeta"] = a.CredentialRef != "", nonEmptyJSON(a.AgentCard, "{}"), rtMeta
	addPublication(out, a, published)
	return out, nil
}
func summaryAndRuntime(a catalog.UpstreamAgent, live map[string]RuntimeSnapshot) (map[string]any, *RuntimeSnapshot) {
	var lastSeen *time.Time
	if a.LastSeenAt != nil {
		t := a.LastSeenAt.UTC()
		lastSeen = &t
	}
	var model *string
	var stored struct{ ModelProfile string }
	if len(a.RuntimeMeta) > 0 && json.Unmarshal(a.RuntimeMeta, &stored) == nil && stored.ModelProfile != "" {
		model = &stored.ModelProfile
	}
	st, avail, rtPtr := "offline", 0, (*RuntimeSnapshot)(nil)
	if a.ConnectionMode == "direct" && a.Enabled {
		st, avail = "online", max(a.Capacity, 1)
	} else if a.ConnectionMode == "outbound" {
		if rt, ok := live[a.AgentID]; ok {
			rtPtr, avail = &rt, max(rt.AvailableSlots, 0)
			st = map[bool]string{true: "online", false: "busy"}[rt.AvailableSlots > 0]
			if rt.ModelProfile != "" {
				model = &rt.ModelProfile
			}
			if !rt.UpdatedAt.IsZero() {
				t := rt.UpdatedAt.UTC()
				lastSeen = &t
			}
		}
	}
	return map[string]any{"id": a.AgentID, "alias": a.Alias, "name": a.Name, "connectionMode": a.ConnectionMode, "role": a.Role, "status": st, "capacity": max(a.Capacity, 1), "availableSlots": avail, "modelProfile": model, "lastSeenAt": lastSeen, "enabled": a.Enabled, "revision": max(a.Version, 1)}, rtPtr
}
func mergeRuntimeMeta(base json.RawMessage, rt RuntimeSnapshot) json.RawMessage {
	m := map[string]any{}
	_ = json.Unmarshal(base, &m)
	m["availableSlots"] = max(rt.AvailableSlots, 0)
	for k, v := range map[string]any{"role": rt.Role, "modelProfile": rt.ModelProfile, "maxSlots": rt.MaxSlots} {
		if v != "" && v != 0 {
			m[k] = v
		}
	}
	if rt.Skills != nil {
		m["skills"] = rt.Skills
	}
	if len(rt.Crew) > 0 {
		m["crew"] = rt.Crew
	}
	if b, err := json.Marshal(m); err == nil {
		return b
	}
	return base
}
func nonEmptyJSON(raw json.RawMessage, fb string) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage(fb)
	}
	return raw
}
func strOr(p *string, v, d string) string {
	if p != nil {
		return *p
	}
	if v != "" {
		return v
	}
	return d
}
