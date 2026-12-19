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

	"github.com/whippet/corgi/internal/catalog"
	cp "github.com/whippet/corgi/internal/controlplane"
	"github.com/whippet/corgi/internal/governance"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/platform/config"
	"github.com/whippet/corgi/internal/platform/crypto"
	"github.com/whippet/corgi/internal/platform/httpkit"
	"github.com/whippet/corgi/internal/registry"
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
	c.Subprojects = children{g.pool}
	c.Nodes = cp.Nodes{Instance: rand.Text(), Scheduler: g.engine, Authenticate: g.engine.AuthenticateNode, Model: g.model}
	c.Admin.Sessions = identity.Admin{Store: g.ids, Origin: u.Scheme + "://" + u.Host}
	if endpoint := os.Getenv("GATEWAY_LDAP_URL"); endpoint != "" {
		pw, err := config.Secret("GATEWAY_LDAP_PASSWORD")
		if err != nil {
			return c, err
		}
		c.Admin.Sessions.Directory = &identity.Directory{URL: endpoint, BaseDN: os.Getenv("GATEWAY_LDAP_BASE_DN"), BindDN: os.Getenv("GATEWAY_LDAP_BIND_DN"), BindPassword: pw}
	}
	token, err := config.Secret("GATEWAY_ADMIN_TOKEN")
	if err != nil {
		return c, err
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
	gov := governance.Store{Pool: g.pool}
	ops := cp.CatalogOperations(g.catalog, discover)
	ops["listWorkspaces"] = g.listWorkspaces
	ops["listAuditEvents"] = cp.AuditEvents(gov)
	review := cp.ReviewDecision(gov, g.review)
	ops["approveReleaseReview"] = review
	ops["rejectReleaseReview"] = review
	maps.Copy(ops, cp.SubscriptionOperations(g.events, g.scopes, g.secrets.issue))
	c.Admin.Operations = ops
	c.Admin.Authorize = g.authorize
	return c, nil
}
func discover(ctx context.Context, _ catalog.Scope, card string) (string, json.RawMessage, error) {
	remote := registry.Remote{CardURL: card, AllowedEndpoints: strings.Fields(os.Getenv("GATEWAY_REMOTE_ENDPOINTS")), Timeout: 10 * time.Second}
	tr := &http.Transport{DialContext: httpkit.SafeDialContext}
	defer tr.CloseIdleConnections()
	d, err := remote.Discover(ctx, &http.Client{Transport: tr}, nil)
	if err != nil {
		return "", nil, err
	}
	if len(d.Candidate.Interfaces) == 0 {
		return "", nil, registry.ErrUnsupported
	}
	return d.Candidate.Interfaces[0].URL, d.Candidate.Card, nil
}

func (g gateway) authorize(ctx context.Context, c cp.Command) error {
	scope := identity.Scope{WorkspaceID: c.Path["workspaceId"], ProjectID: c.Path["projectId"]}
	roles := []string{"workspace admin", "superadmin"}
	switch c.Operation {
	case "listWorkspaces", "listEventSubscriptions":
		return nil // Both queries filter by authenticated membership.
	case "listAuditEvents":
		scope = identity.Scope{WorkspaceID: c.Query.Get("workspaceId"), ProjectID: c.Query.Get("projectId")}
		roles = append(roles, "audit")
	case "putConsumerEventSubscription":
		if json.Unmarshal(c.Body, &scope) != nil || scope.ProjectID == "" {
			return identity.ErrDenied
		}
	case "approveReleaseReview", "rejectReleaseReview", "createManagedAgent", "createRemoteAgent", "createAgentGroup":
		if scope.ProjectID == "" {
			return identity.ErrDenied
		}
	default:
		return identity.ErrDenied
	}
	if scope.WorkspaceID == "" {
		return identity.ErrDenied
	}
	return g.ids.RequireRole(ctx, c.Actor, scope, roles...)
}
