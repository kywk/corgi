package main

import (
	"cmp"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"time"

	sdk "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/whippet/corgi/internal/catalog"
	connector "github.com/whippet/corgi/internal/connector/a2a"
	cp "github.com/whippet/corgi/internal/controlplane"
	"github.com/whippet/corgi/internal/governance"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/mount"
	"github.com/whippet/corgi/internal/platform/crypto"
	"github.com/whippet/corgi/internal/platform/httpkit"
	"github.com/whippet/corgi/internal/platform/redis"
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

func (g gateway) control() (cp.Config, error) {
	var c cp.Config
	u, err := url.Parse(g.public)
	if err != nil || u.Hostname() == "" || u.Scheme != "https" && u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return c, identity.ErrInvalid
	}
	c.PublicURL = g.public
	admin := g.cfg.Admin
	c.AdminDir, c.AdminBasePath = admin.Dir, cmp.Or(admin.BasePath, "/admin")
	c.Console = cp.Console{PublicURL: g.public, TokenLogin: admin.Token != "" && admin.User != "", AccountLogin: admin.LDAP.URL != ""}
	c.PublicKey = g.engine.Key.Public().(ed25519.PublicKey)
	c.KeyID = g.engine.KeyID
	c.Directory = g.catalog
	c.Consumer = cp.KeyConsumer(g.ids, g.catalog, g.ids.KeyWorkspace, func(_ context.Context, key identity.APIKey, _ string) (map[string]bool, bool, error) {
		return nil, slices.Contains(g.cfg.SubprojectCreators, key.ClientID), nil
	})
	c.Subprojects = children{store: g.catalog.Subprojects()}
	c.Outbound = g.outboundHandler()
	g.configureAdminAuth(&c, u)
	c.Admin.Operations = g.buildAdminOps()
	c.Admin.Authorize = g.authorize
	c.Admin.SessionView = g.sessionView
	return c, nil
}

func (g gateway) configureAdminAuth(c *cp.Config, u *url.URL) {
	c.Admin.Sessions = identity.Admin{Store: g.ids, Origin: u.Scheme + "://" + u.Host}
	if l := g.cfg.Admin.LDAP; l.URL != "" {
		c.Admin.Sessions.Directory = &identity.Directory{URL: l.URL, BaseDN: l.BaseDN, BindDN: l.BindDN, BindPassword: l.Password, UserAttribute: l.UserAttribute, Roots: l.Roots}
	}
	user, token := g.cfg.Admin.User, g.cfg.Admin.Token
	c.Admin.Token = func(t string) (string, error) {
		if user == "" || token == "" || subtle.ConstantTimeCompare([]byte(t), []byte(token)) != 1 {
			return "", identity.ErrDenied
		}
		return user, nil
	}
	if limits := g.cfg.Admin.Login; g.redis != nil && limits.Window > 0 {
		c.Admin.Limits = &cp.LoginLimits{
			Attempts: redis.Attempts{Client: g.redis, Keys: redis.Keys{Prefix: g.cfg.Redis.KeyPrefix}, Window: limits.Window},
			Account:  limits.AccountLimit, Source: limits.SourceLimit, Proxies: g.cfg.HTTP.TrustedProxies,
		}
	}
}

func (g gateway) buildAdminOps() map[string]cp.Operation {
	gov := governance.Store{Pool: g.pool}
	ops := cp.CatalogOperations(g.catalog)
	for _, name := range monitoringOperations {
		ops[name] = g.monitoring
	}
	maps.Copy(ops, g.projectOperations())
	maps.Copy(ops, g.workspaceOperations())
	maps.Copy(ops, g.memberOperations())
	ops["listAuditEvents"] = cp.AuditEvents(gov)
	review := cp.ReviewDecision(gov, g.review)
	ops["approveReleaseReview"] = review
	ops["rejectReleaseReview"] = review
	maps.Copy(ops, cp.SubscriptionOperations(cp.SubscriptionConfig{Store: g.events, Scopes: g.scopes, Issue: g.secrets.issue}))
	maps.Copy(ops, cp.UpstreamOperations(cp.UpstreamConfig{
		Catalog:       g.catalog,
		Credentials:   g.engine,
		KeyRing:       g.keyRing,
		Allowlist:     g.allowlist,
		Runtime:       g.runtimeReader(),
		Activity:      g.engine.MountActivities,
		CredentialTTL: g.cfg.Tasks.CredentialTTL,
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
	if slices.Contains(monitoringOperations, c.Operation) {
		_, err := g.monitoringScopes(ctx, c)
		return err
	}
	if decided, err := g.authorizeMember(ctx, c); decided {
		return err
	}
	access, err := requiredAccess(c)
	if err != nil || access.open {
		return err
	}
	if access.scope.WorkspaceID == "" {
		return identity.ErrDenied
	}
	return g.ids.RequireRole(ctx, c.Actor, access.scope, access.roles...)
}

// access is what an operation demands of the signed-in administrator.
type access struct {
	scope identity.Scope
	roles []string
	open  bool // The handler filters by the caller's own memberships.
}

// workspaceOperations need a workspace admin or superadmin.
var workspaceOperations = []string{
	"listWorkspaceMembers", "putWorkspaceMember", "deleteWorkspaceMember",
	"updateWorkspace", "createProject", "getTaskBudget", "putTaskBudget",
	"listAccessClients", "putAccessClient", "revokeAllClientKeys",
	"listWorkspaceKeys", "issueWorkspaceKey", "getWorkspaceKey",
	"updateGovernedWorkspaceKey", "rotateWorkspaceKey", "suspendWorkspaceKey",
	"resumeWorkspaceKey", "claimWorkspaceKeyOwnership", "revokeWorkspaceKey",
}

// projectOperations also accept an admin of the named project.
var projectOperations = []string{
	"approveReleaseReview", "rejectReleaseReview", "requestReleaseReview", "listReleaseReviews",
	"listAgentGroups", "getAgentGroup", "createAgentGroup", "updateAgentGroup",
	"listUpstreamAgents", "createUpstreamAgent", "getUpstreamAgent", "updateUpstreamAgent",
	"deleteUpstreamAgent", "probeUpstreamAgentCard",
	"listUpstreamAgentCredentials", "issueUpstreamAgentCredential",
	"rotateUpstreamAgentCredential", "revokeUpstreamAgentCredential", "putCostBudget",
	"listAdminSubprojects", "adminRenameSubproject", "adminArchiveSubproject",
	"listSubprojectAccess", "createSubprojectAccess", "updateSubprojectAccess", "updateSubprojectPolicy",
	"getProject", "getProjectAgentResource", "getProjectAgentResourceUsage", "revokeProjectAgentResourceVersion",
	"listProjectAgentResources", "createProjectAgentResource", "getProjectAgentResourceDraft",
	"putProjectAgentResourceDraft", "publishProjectAgentResource",
	"listProjectAgentResourceVersions", "getProjectAgentResourceVersion", "archiveProjectAgentResource",
}

func requiredAccess(c cp.Command) (access, error) {
	a := access{
		scope: identity.Scope{WorkspaceID: c.Path["workspaceId"], ProjectID: c.Path["projectId"]},
		roles: []string{"workspace admin", "superadmin"},
	}
	queried := identity.Scope{WorkspaceID: c.Query.Get("workspaceId"), ProjectID: c.Query.Get("projectId")}
	needsProject := false
	switch c.Operation {
	case "listProjects": // Members see only the projects they manage.
		a.roles = append(a.roles, identity.RoleAudit, identity.RoleMember)
	case "updateProject", "putConsumerProjectStatus":
		needsProject = true
	case "listCosts":
		a.scope, a.open = queried, queried.WorkspaceID == ""
		a.roles = append(a.roles, "project admin", "audit")
	case "listAuditEvents":
		a.scope = queried
		a.roles = append(a.roles, "audit")
	case "putConsumerEventSubscription":
		if json.Unmarshal(c.Body, &a.scope) != nil {
			return a, identity.ErrDenied
		}
		needsProject = true
	default:
		needsProject = slices.Contains(projectOperations, c.Operation)
		if !needsProject && !slices.Contains(workspaceOperations, c.Operation) {
			return a, identity.ErrDenied
		}
		if needsProject {
			a.roles = append(a.roles, "project admin")
		}
	}
	if needsProject && a.scope.ProjectID == "" {
		return a, identity.ErrDenied
	}
	return a, nil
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

// newDirectRunner shares one connection pool across dispatches.
func newDirectRunner(keys *crypto.KeyRing, allow httpkit.UpstreamAllowlist, timeout time.Duration) directRunner {
	return directRunner{keyRing: keys, allowlist: allow, client: connector.NewHTTPClient(allow, timeout)}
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
		aad := catalog.CredentialAAD(catalog.Scope{WorkspaceID: req.WorkspaceID, ProjectID: req.PublicationProjectID}, req.Agent.AgentID, req.Agent.Endpoint)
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
		Operation: op, MessageID: req.AttemptID, Input: req.Input, Parts: parts, Metadata: mount.Attach(nil, req.Mounts),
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
