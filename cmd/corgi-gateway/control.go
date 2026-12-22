package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	sdk "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/whippet/corgi/internal/catalog"
	connector "github.com/whippet/corgi/internal/connector/a2a"
	cp "github.com/whippet/corgi/internal/controlplane"
	"github.com/whippet/corgi/internal/governance"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/platform/config"
	"github.com/whippet/corgi/internal/platform/crypto"
	"github.com/whippet/corgi/internal/platform/httpkit"
	"github.com/whippet/corgi/internal/registry"
	"github.com/whippet/corgi/internal/scheduler"
	"github.com/whippet/corgi/internal/scheduler/dispatch"
)

type eventSecrets []byte

func aad(w, p string) []byte { return []byte("event\x00" + w + "\x00" + p) }

func (k eventSecrets) issue(_ context.Context, q catalog.Scope, _ string) (string, string, error) {
	secret := rand.Text() + rand.Text()
	b, err := crypto.Encrypt(k, []byte(secret), aad(q.WorkspaceID, q.ProjectID))
	if err != nil {
		return "", "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), secret, nil
}

func (k eventSecrets) resolve(_ context.Context, w, p, ref string) ([]byte, error) {
	b, err := base64.RawURLEncoding.DecodeString(ref)
	if err != nil {
		return nil, err
	}
	return crypto.Decrypt(k, b, aad(w, p))
}

func bearerToken(r *http.Request) string {
	scheme, t, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || len(r.Header.Values("Authorization")) != 1 {
		return ""
	}
	return t
}

func (g gateway) control() (cp.Config, error) {
	var c cp.Config
	u, err := url.Parse(g.public)
	if err != nil || u.Hostname() == "" || u.Scheme != "https" && u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return c, identity.ErrInvalid
	}
	c.PublicURL = g.public
	c.AdminDir = os.Getenv("GATEWAY_ADMIN_DIR")
	c.AdminBasePath = env("GATEWAY_ADMIN_BASE_PATH", "/admin")
	c.PublicKey = g.engine.Key.Public().(ed25519.PublicKey)
	c.KeyID = g.engine.KeyID
	c.Directory = g.catalog
	creators := strings.Fields(os.Getenv("GATEWAY_SUBPROJECT_CREATORS"))
	c.Consumer = cp.KeyConsumer(g.ids, g.catalog, g.ids.KeyWorkspace, func(_ context.Context, key identity.APIKey, _ string) (map[string]bool, bool, error) {
		for _, id := range creators {
			if id == key.ClientID {
				return nil, true, nil
			}
		}
		return nil, false, nil
	})
	c.Subprojects = children{store: g.catalog.Subprojects()}
	c.Outbound = g.outboundHandler()
	if err := g.configureAdminAuth(&c, u); err != nil {
		return c, err
	}
	c.Admin.Operations = g.buildAdminOps()
	c.Admin.Authorize = g.authorize
	return c, nil
}

func (g gateway) configureAdminAuth(c *cp.Config, u *url.URL) error {
	c.Admin.Sessions = identity.Admin{Store: g.ids, Origin: u.Scheme + "://" + u.Host}
	if endpoint := os.Getenv("GATEWAY_LDAP_URL"); endpoint != "" {
		pw, err := config.Secret("GATEWAY_LDAP_PASSWORD")
		if err != nil {
			return err
		}
		c.Admin.Sessions.Directory = &identity.Directory{
			URL: endpoint, BaseDN: os.Getenv("GATEWAY_LDAP_BASE_DN"),
			BindDN: os.Getenv("GATEWAY_LDAP_BIND_DN"), BindPassword: pw,
		}
	}
	token, err := config.Secret("GATEWAY_ADMIN_TOKEN")
	if err != nil {
		return err
	}
	user := os.Getenv("GATEWAY_ADMIN_USER")
	c.Admin.Bootstrap = func(_ context.Context, t string) (identity.Session, error) {
		if user == "" || token == "" || subtle.ConstantTimeCompare([]byte(t), []byte(token)) != 1 {
			return identity.Session{}, identity.ErrDenied
		}
		return identity.Session{UserID: user}, nil
	}
	c.Admin.Login = func(ctx context.Context, op string, b json.RawMessage) (identity.Session, string, error) {
		var req struct{ AdminToken string }
		if op != "loginAdminSession" || json.Unmarshal(b, &req) != nil {
			return identity.Session{}, "", identity.ErrDenied
		}
		s, err := c.Admin.Bootstrap(ctx, req.AdminToken)
		if err != nil {
			return s, "", err
		}
		return g.ids.StartSession(ctx, s.UserID)
	}
	return nil
}

func (g gateway) buildAdminOps() map[string]cp.Operation {
	gov := governance.Store{Pool: g.pool}
	ops := cp.CatalogOperations(g.catalog)
	maps.Copy(ops, g.projectOperations())
	ops["listWorkspaces"] = g.listWorkspaces
	ops["listAuditEvents"] = cp.AuditEvents(gov)
	review := cp.ReviewDecision(gov, g.review)
	ops["approveReleaseReview"] = review
	ops["rejectReleaseReview"] = review
	maps.Copy(ops, cp.SubscriptionOperations(g.events, g.scopes, g.secrets.issue))
	maps.Copy(ops, cp.UpstreamOperations(cp.UpstreamConfig{
		Catalog:     g.catalog,
		Credentials: g.engine,
		KeyRing:     g.keyRing,
		Allowlist:   g.allowlist,
		Runtime:     g.runtimeReader(),
	}))
	maps.Copy(ops, cp.GroupOperations(groupRepo{cat: g.catalog}))
	maps.Copy(ops, cp.ReviewOperations(gov, reviewRepo{cat: g.catalog, gov: gov}))
	maps.Copy(ops, cp.CostBudgetOperations(costBudgetRepo{g: g}))
	maps.Copy(ops, g.accessAdminOperations())
	maps.Copy(ops, g.subprojectAdminOperations())
	maps.Copy(ops, g.resourceAdminOperations())
	return ops
}

func (g gateway) authorize(ctx context.Context, c cp.Command) error {
	scope := identity.Scope{WorkspaceID: c.Path["workspaceId"], ProjectID: c.Path["projectId"]}
	roles := []string{"workspace admin", "superadmin"}
	switch c.Operation {
	case "listWorkspaces", "listEventSubscriptions":
		return nil // Both queries filter by authenticated membership.
	case "listProjects":
		if pid := c.Query.Get("projectId"); pid != "" {
			scope.ProjectID = pid
		}
		roles = append(roles, "project admin")
	case "createProject":
		// Workspace-scoped role check: workspace admin, superadmin.
	case "updateProject", "putConsumerProjectStatus":
		if scope.ProjectID == "" {
			return identity.ErrDenied
		}
	case "listCosts":
		if ws := c.Query.Get("workspaceId"); ws != "" {
			scope = identity.Scope{WorkspaceID: ws, ProjectID: c.Query.Get("projectId")}
			roles = append(roles, "project admin", "audit")
		} else {
			return nil // Query filters by authorized workspace memberships.
		}
	case "listAuditEvents":
		scope = identity.Scope{WorkspaceID: c.Query.Get("workspaceId"), ProjectID: c.Query.Get("projectId")}
		roles = append(roles, "audit")
	case "putConsumerEventSubscription":
		if json.Unmarshal(c.Body, &scope) != nil || scope.ProjectID == "" {
			return identity.ErrDenied
		}
	case "getTaskBudget", "putTaskBudget",
		"listAccessClients", "putAccessClient", "revokeAllClientKeys",
		"listWorkspaceKeys", "issueWorkspaceKey", "getWorkspaceKey",
		"updateGovernedWorkspaceKey", "rotateWorkspaceKey", "suspendWorkspaceKey",
		"resumeWorkspaceKey", "claimWorkspaceKeyOwnership", "revokeWorkspaceKey":
		// Workspace-scoped admin check: workspace admin, superadmin.
	case "approveReleaseReview", "rejectReleaseReview", "requestReleaseReview", "listReleaseReviews",
		"listAgentGroups", "getAgentGroup", "createAgentGroup", "updateAgentGroup",
		"listUpstreamAgents", "createUpstreamAgent", "getUpstreamAgent", "updateUpstreamAgent",
		"deleteUpstreamAgent", "probeUpstreamAgentCard",
		"listUpstreamAgentCredentials", "issueUpstreamAgentCredential",
		"rotateUpstreamAgentCredential", "revokeUpstreamAgentCredential", "putCostBudget",
		"listAdminSubprojects", "adminRenameSubproject", "adminArchiveSubproject",
		"listSubprojectAccess", "createSubprojectAccess", "updateSubprojectAccess", "updateSubprojectPolicy",
		"listProjectAgentResources", "createProjectAgentResource", "getProjectAgentResourceDraft",
		"putProjectAgentResourceDraft", "publishProjectAgentResource",
		"listProjectAgentResourceVersions", "getProjectAgentResourceVersion", "archiveProjectAgentResource":
		if scope.ProjectID == "" {
			return identity.ErrDenied
		}
		roles = append(roles, "project admin")
	default:
		return identity.ErrDenied
	}
	if scope.WorkspaceID == "" {
		return identity.ErrDenied
	}
	return g.ids.RequireRole(ctx, c.Actor, scope, roles...)
}

func (g gateway) runtimeReader() cp.RuntimeReader {
	if g.hub == nil {
		return nil
	}
	return func(ctx context.Context, q catalog.Scope, ids []string) (map[string]cp.RuntimeSnapshot, error) {
		states, err := g.hub.RuntimeStates(ctx, q.WorkspaceID, q.ProjectID, ids)
		out := make(map[string]cp.RuntimeSnapshot, len(states))
		for id, st := range states {
			snap := cp.RuntimeSnapshot{
				AvailableSlots: st.AvailableSlots, MaxSlots: st.MaxSlots,
				ModelProfile: st.ModelProfile, Skills: st.Skills,
				Role: st.Role, UpdatedAt: st.UpdatedAt,
			}
			if len(st.Crew) > 0 {
				snap.Crew, _ = json.Marshal(st.Crew)
			}
			out[id] = snap
		}
		return out, err
	}
}

func (g gateway) outboundHandler() http.Handler {
	if g.hub == nil {
		return nil
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/upstream/outbound/connect", g.hub.HandleWS)
	mux.HandleFunc("/v1/upstream/outbound/poll", g.hub.HandlePoll)
	mux.HandleFunc("/v1/upstream/outbound/send", g.hub.HandleSend)
	return mux
}

type directRunner struct {
	keyRing   *crypto.KeyRing
	allowlist httpkit.UpstreamAllowlist
	client    *http.Client
}

// newDirectRunner shares one connection pool across dispatches. The allowlist
// is fixed at startup and is enforced whenever a connection is dialed.
func newDirectRunner(keys *crypto.KeyRing, allow httpkit.UpstreamAllowlist) directRunner {
	return directRunner{keyRing: keys, allowlist: allow, client: &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			DialContext: allow.DialContext, TLSHandshakeTimeout: 10 * time.Second,
			MaxIdleConns: 256, MaxIdleConnsPerHost: 16, IdleConnTimeout: 90 * time.Second,
		},
	}}
}

func (r directRunner) RunDirect(ctx context.Context, req dispatch.DirectDispatchInput) (dispatch.DirectDispatchResult, error) {
	iface := resolveDirectInterface(req.Agent)
	authCfg, err := r.resolveDirectAuth(req)
	if err != nil {
		return dispatch.DirectDispatchResult{}, err
	}
	exReq := buildDirectExchangeReq(req, authCfg, r.allowlist)
	res, err := connector.Exchange(ctx, iface, r.client, exReq)
	if err != nil {
		return dispatch.DirectDispatchResult{}, err
	}
	return mapDirectResult(req.AttemptID, res), nil
}

func resolveDirectInterface(agent dispatch.WorkerRecord) registry.Interface {
	var card sdk.AgentCard
	if len(agent.AgentCard) > 0 {
		_ = json.Unmarshal(agent.AgentCard, &card)
	}
	for _, i := range card.SupportedInterfaces {
		if i != nil && i.URL == agent.Endpoint && i.ProtocolVersion == sdk.Version {
			if i.ProtocolBinding == sdk.TransportProtocolHTTPJSON || i.ProtocolBinding == sdk.TransportProtocolJSONRPC {
				return registry.Interface{
					URL: i.URL, Binding: string(i.ProtocolBinding),
					ProtocolVersion: string(i.ProtocolVersion), Tenant: i.Tenant,
				}
			}
		}
	}
	return registry.Interface{
		URL: agent.Endpoint, Binding: string(sdk.TransportProtocolHTTPJSON), ProtocolVersion: string(sdk.Version),
	}
}

func (r directRunner) resolveDirectAuth(req dispatch.DirectDispatchInput) (connector.AuthConfig, error) {
	var authCfg connector.AuthConfig
	if len(req.Agent.AuthConfig) > 0 {
		_ = json.Unmarshal(req.Agent.AuthConfig, &authCfg)
	}
	authCfg.Type = req.Agent.AuthType
	if req.Agent.CredentialRef != "" && r.keyRing != nil {
		aad := []byte("catalog_upstream_agents\x00" + req.WorkspaceID + "\x00" + req.PublicationProjectID + "\x00" + req.Agent.AgentID + "\x00" + req.Agent.Endpoint)
		secret, err := r.keyRing.Open(req.Agent.CredentialRef, aad)
		if err != nil {
			return connector.AuthConfig{}, err
		}
		authCfg.Secret = string(secret)
	}
	return authCfg, nil
}

func buildDirectExchangeReq(req dispatch.DirectDispatchInput, authCfg connector.AuthConfig, allowlist httpkit.UpstreamAllowlist) connector.Request {
	op := req.Operation
	if op == "" {
		op = "send"
	}
	var parts sdk.ContentParts
	if req.Message != nil {
		parts = req.Message.Parts
	}
	exReq := connector.Request{
		Operation: op, MessageID: req.AttemptID, Input: req.Input, Parts: parts,
		AgentID: req.Agent.AgentID, Auth: authCfg, Allowlist: allowlist,
	}
	if op != "send" {
		exReq.TaskID = req.TaskID
		exReq.ContextID = req.ContextID
		if req.Message != nil {
			if req.Message.TaskID != "" {
				exReq.TaskID = string(req.Message.TaskID)
			}
			if req.Message.ContextID != "" {
				exReq.ContextID = req.Message.ContextID
			}
		}
	}
	return exReq
}

func mapDirectResult(attemptID string, res sdk.SendMessageResult) dispatch.DirectDispatchResult {
	out := dispatch.DirectDispatchResult{Status: scheduler.Completed, Metadata: res.Meta()}
	switch v := res.(type) {
	case *sdk.Task:
		out.RemoteTaskID, out.RemoteCtxID, out.Artifacts = string(v.ID), v.ContextID, v.Artifacts
		switch v.Status.State {
		case sdk.TaskStateWorking:
			out.Status = scheduler.Working
		case sdk.TaskStateSubmitted:
			out.Status = scheduler.Submitted
		case sdk.TaskStateFailed:
			out.Status = scheduler.Failed
		case sdk.TaskStateCanceled:
			out.Status = scheduler.Canceled
		case sdk.TaskStateRejected:
			out.Status = scheduler.Rejected
		case sdk.TaskStateInputRequired:
			out.Status = scheduler.InputRequired
		}
	case *sdk.Message:
		out.Artifacts = []*sdk.Artifact{{ID: sdk.ArtifactID(attemptID), Parts: v.Parts}}
	}
	return out
}

func (r directRunner) CancelDirect(context.Context, string, string, string, string, string) error {
	return nil
}
