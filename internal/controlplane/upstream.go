package controlplane

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"time"

	"github.com/whippet/corgi/internal/catalog"
	connector "github.com/whippet/corgi/internal/connector/a2a"
	"github.com/whippet/corgi/internal/mount"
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
	CardChecks(context.Context, catalog.Scope, string) (map[string]catalog.CardCheck, error)
	AgentMounts(context.Context, catalog.Scope, string, int64) ([]catalog.AgentMount, error)
}

// MountActivityReader reports when an Agent last received and confirmed versions.
type MountActivityReader func(context.Context, scheduler.AgentKey, []mount.Ref) (map[mount.Ref]scheduler.MountActivity, error)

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
	Activity    MountActivityReader
	ProbeClient *http.Client
	// CredentialTTL applies when a request names no expiry. Zero means one year.
	CredentialTTL time.Duration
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
func (h upstreamHandler) list(ctx context.Context, c Command) (any, error) {
	agents, err := h.cfg.Catalog.ListUpstreamAgents(ctx, agentScope(c))
	if err != nil {
		return nil, err
	}
	published, err := h.cfg.Catalog.Publications(ctx, agentScope(c), "")
	if err != nil {
		return nil, err
	}
	checks, err := h.cfg.Catalog.CardChecks(ctx, agentScope(c), "")
	if err != nil {
		return nil, err
	}
	live := h.runtimes(ctx, agentScope(c), agents...)
	items := make([]map[string]any, 0, len(agents))
	for _, a := range agents {
		out, _ := summaryAndRuntime(a, live)
		addPublication(out, a, published)
		addCardCheck(out, checks[a.AgentID])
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
	Resources                                                                  []mount.Ref
}

func (h upstreamHandler) create(ctx context.Context, c Command) (any, error) {
	var req createUpstreamReq
	if json.Unmarshal(c.Body, &req) != nil {
		return nil, status(400)
	}
	q, agentID := agentScope(c), rand.Text()
	card, err := h.resolveInitialCard(ctx, req)
	if err != nil {
		return nil, err
	}
	ep := card.Endpoint
	authType, authCfg := strOr(nil, req.AuthType, "none"), nonEmptyJSON(req.AuthConfig, "{}")
	if err := h.validateAuthInput(authType, authCfg, req.Credential); err != nil {
		return nil, err
	}
	var credRef string
	if req.Credential != "" {
		if h.cfg.KeyRing == nil {
			return nil, status(500)
		}
		if credRef, err = h.cfg.KeyRing.Seal([]byte(req.Credential), catalog.CredentialAAD(q, agentID, ep)); err != nil {
			return nil, err
		}
	}
	a := catalog.UpstreamAgent{
		Agent: catalog.Agent{Scope: q, AgentID: agentID, Name: req.Name}, Alias: req.Alias,
		ConnectionMode: req.ConnectionMode, Role: req.Role, Endpoint: ep, AuthType: authType,
		AuthConfig: authCfg, CredentialRef: credRef, Capacity: max(req.Capacity, 1),
		AgentCard: card.Card, CardURL: card.URL, FetchedCard: card.Fetched, RuntimeMeta: json.RawMessage(`{}`), Enabled: true, Version: 1, Mounts: req.Resources,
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

type updateUpstreamReq struct {
	Name, Endpoint, CardURL, AuthType *string
	AuthConfig                        json.RawMessage
	Credential                        optionalNullableString
	Capacity                          *int
	Enabled                           *bool
	ExpectedRevision                  int64
	Resources                         *[]mount.Ref
}

func (h upstreamHandler) update(ctx context.Context, c Command) (any, error) {
	var req updateUpstreamReq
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
	upd := catalog.UpstreamAgentUpdate{Scope: q, AgentID: agentID, ExpectedVersion: req.ExpectedRevision, Name: req.Name, Endpoint: req.Endpoint, AuthType: req.AuthType, AuthConfig: req.AuthConfig, Capacity: req.Capacity, Enabled: req.Enabled, Mounts: req.Resources}
	if err := h.applyUpdateCredential(q, cur, targetEP, req.Credential, &upd); err != nil {
		return nil, err
	}
	if err := h.applyUpdateCard(ctx, cur, targetEP, req, &upd); err != nil {
		return nil, err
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
		if plain, err = h.cfg.KeyRing.Open(cur.CredentialRef, catalog.CredentialAAD(q, cur.AgentID, cur.Endpoint)); err != nil {
			return status(500)
		}
	}
	sealed, err := h.cfg.KeyRing.Seal(plain, catalog.CredentialAAD(q, cur.AgentID, targetEP))
	if err == nil {
		upd.CredentialRef = &sealed
	}
	return err
}
func (h upstreamHandler) delete(ctx context.Context, c Command) (any, error) {
	return nil, h.cfg.Catalog.DeleteUpstreamAgent(ctx, agentScope(c), c.Path["agentId"])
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
	checks, err := h.cfg.Catalog.CardChecks(ctx, a.Scope, a.AgentID)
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
	if a.CardURL != "" {
		out["cardUrl"] = a.CardURL
	}
	addPublication(out, a, published)
	addCardCheck(out, checks[a.AgentID])
	out["resources"], err = h.mounts(ctx, a)
	return out, err
}

type agentMountDTO struct {
	catalog.AgentMount
	Assigned  *time.Time `json:"lastAssignedAt"`
	Confirmed *time.Time `json:"lastConfirmedAt"`
}

func (h upstreamHandler) mounts(ctx context.Context, a catalog.UpstreamAgent) ([]agentMountDTO, error) {
	list, err := h.cfg.Catalog.AgentMounts(ctx, a.Scope, a.AgentID, a.Version)
	if err != nil {
		return nil, err
	}
	out, refs := make([]agentMountDTO, len(list)), make([]mount.Ref, len(list))
	for i, m := range list {
		out[i].AgentMount, refs[i] = m, m.Ref
	}
	if len(list) == 0 || h.cfg.Activity == nil {
		return out, nil
	}
	seen, err := h.cfg.Activity(ctx, scheduler.AgentKey{WorkspaceID: a.WorkspaceID, ProjectID: a.ProjectID, AgentID: a.AgentID}, refs)
	for i, ref := range refs {
		out[i].Assigned, out[i].Confirmed = utcTime(seen[ref].Assigned), utcTime(seen[ref].Confirmed)
	}
	return out, err
}

func utcTime(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	v := t.UTC()
	return &v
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
