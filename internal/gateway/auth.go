package gateway

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/lib/pq"
)

const (
	adminCookie         = "gateway_admin_session"
	adminCookiePath     = "/v1/admin"
	adminSessionTTL     = 8 * time.Hour
	emergencySessionTTL = time.Hour
)

type principal struct {
	Identity
	AdminIdentity
	actionRevocations []actionRevocation
	keyID             string // Gateway-authenticated Project key ID, empty for host identities.
	keyLineageID      string
	keyRateLimitRPS   int64
	nodeID            string
	credentialID      string
	sessionHash       []byte
}

func (p principal) kind() string { return p.Actor.Kind }

// hostIdentity reads the trusted host's assertion: an administrator's role
// assignments for admin gates, a consumer Workspace, Project and user otherwise.
func (g *Gateway) hostIdentity(r *http.Request, gate Gate) (principal, error) {
	if gate == "" || gate == gateNode || r.Header.Get("Authorization") != "" {
		return principal{}, nil
	}
	if gate.admin() {
		if _, err := r.Cookie(adminCookie); err == nil || g.adminIdentity == nil {
			return principal{}, nil
		}
		identity, err := g.adminIdentity(r)
		if err != nil {
			return principal{}, errUnauthenticated
		}
		if identity.Actor == (Actor{}) && len(identity.Assignments) == 0 {
			return principal{}, nil
		}
		if identity.Actor.Kind != "human" || !validID(identity.Actor.ID) {
			return principal{}, errUnauthenticated
		}
		for i, a := range identity.Assignments {
			if !validAssignment(a) {
				return principal{}, errUnauthenticated
			}
			if a.ID == "" {
				identity.Assignments[i].ID = fmt.Sprintf("host-%d", i+1)
			}
			identity.Assignments[i].Revision = max(a.Revision, 1)
		}
		identity.Actor.Role = displayRole(identity.Assignments)
		return principal{AdminIdentity: identity}, nil
	}
	if g.identity == nil {
		return principal{}, nil
	}
	identity, err := g.identity(r)
	if err != nil {
		return principal{}, errUnauthenticated
	}
	if identity == (Identity{}) {
		return principal{}, nil
	}
	return principal{Identity: identity, AdminIdentity: AdminIdentity{Actor: Actor{Kind: "consumer", ID: identity.UserID, Role: "consumer"}}}, nil
}

func (op *operation) authenticate(gate Gate) (principal, error) {
	r := op.request
	actor := op.host
	var err error
	admin := gate.admin()
	if header := r.Header.Get("Authorization"); header != "" {
		scheme, token, ok := strings.Cut(header, " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" || strings.ContainsAny(token, " \t") {
			return principal{}, errUnauthenticated
		}
		actor, err = op.bearer(token)
	} else if admin {
		if cookie, cookieErr := r.Cookie(adminCookie); cookieErr == nil {
			if !op.validAdminOrigin() {
				return principal{}, errForbidden
			}
			actor, err = op.sessionActor(cookie.Value)
		}
	}
	if err != nil {
		return principal{}, err
	}
	if actor.Actor.Kind == "" {
		return principal{}, errUnauthenticated
	}
	if admin {
		if actor.Actor.Kind != "human" && actor.Actor.Kind != "system" {
			return principal{}, errForbidden
		}
		if actor.Actor.Kind == "human" {
			if actor.actionRevocations, err = op.actionRevocations(actor.Actor.ID); err != nil {
				return principal{}, err
			}
		}
		op.actor = actor
		switch {
		case gate == gateSession:
			if len(actor.Assignments) == 0 && !(r.Method == http.MethodDelete && actor.sessionHash != nil) {
				return principal{}, errForbidden
			}
		case !op.hasAction(string(gate)):
			return principal{}, errForbidden
		}
		actor.Actor.Role = displayRole(actor.Assignments)
		return actor, nil
	}
	if gate == gateConsumer && actor.Actor.Kind != "consumer" || gate == gateNode && actor.Actor.Kind != "node" {
		return principal{}, errForbidden
	}
	if gate == gateConsumer && !validID(actor.UserID) {
		return principal{}, errUnauthenticated
	}
	if gate == gateNode && actor.nodeID != r.PathValue("node_id") {
		return principal{}, errNotFound
	}
	if err := op.limitConsumerRequest(actor); err != nil {
		return principal{}, err
	}
	return actor, nil
}

// bootstrapPrincipal is a bootstrap or emergency credential: the superadmin
// action set, globally. It does not appear in role assignment lists.
func bootstrapPrincipal(actor Actor, credentialID string) principal {
	assignments := []RoleAssignment{bootstrapAssignment()}
	actor.Role = displayRole(assignments)
	return principal{AdminIdentity: AdminIdentity{Actor: actor, Assignments: assignments}, credentialID: credentialID}
}

func (op *operation) bearer(token string) (principal, error) {
	hash := tokenHash(token)
	if op.gateway.configuredCredential(hash, "") {
		id, purpose, _, err := op.activeBootstrap(hash, true)
		if err != nil {
			return principal{}, err
		}
		if purpose != "bootstrap" {
			return principal{}, errUnauthenticated
		}
		return bootstrapPrincipal(Actor{Kind: "system", ID: id}, id), nil
	}
	var actor principal
	switch {
	case strings.HasPrefix(token, projectKeyPrefix):
		var suspended bool
		err := op.row(`WITH matched AS (
			SELECT id,COALESCE(lineage_id,id) AS lineage_id,workspace_id,project_id,suspended_at,rate_limit_rps
			FROM gateway_keys WHERE token_hash=$1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>$2) FOR UPDATE
		), used AS (
			UPDATE gateway_keys SET last_used_at=$2 FROM matched
			WHERE gateway_keys.id=matched.id AND matched.suspended_at IS NULL
		)
		SELECT id,lineage_id,workspace_id,project_id,suspended_at IS NOT NULL, `+effectiveKeyRateLimit+`
		FROM matched`, hash, op.now).
			Scan(&actor.keyID, &actor.keyLineageID, &actor.WorkspaceID, &actor.ProjectID, &suspended, &actor.keyRateLimitRPS)
		if err != nil {
			return principal{}, authFailure(err)
		}
		if suspended {
			return principal{}, errCredentialSuspended
		}
		actor.credentialID = actor.keyID
		actor.UserID = op.request.Header.Get("X-Gateway-User-ID")
		actor.Actor = Actor{Kind: "consumer", ID: actor.UserID, Role: "consumer"}
	case strings.HasPrefix(token, "gw_node_"):
		err := op.row(`UPDATE gateway_node_credentials SET last_used_at=$2
			WHERE token_hash=$1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>$2)
			RETURNING id,node_id`, hash, op.now).Scan(&actor.credentialID, &actor.nodeID)
		if err != nil {
			return principal{}, authFailure(err)
		}
		actor.Actor = Actor{Kind: "node", ID: actor.nodeID, Role: "node"}
	default:
		return principal{}, errUnauthenticated
	}
	return actor, nil
}

func (actor principal) outsideKeyLineage(lineageID string) bool {
	return lineageID != "" && actor.keyLineageID != "" && lineageID != actor.keyLineageID
}

// Call after authorizing the Project, Workspace and original user.
func (op *operation) authorizeConsumerLineage(p Project, lineageID string, event AuditEvent) error {
	if !op.actor.outsideKeyLineage(lineageID) {
		return nil
	}
	if !p.legacyVisibilityActive(op.now) {
		return errNotFound
	}
	event.ReasonCode = "legacy_visibility"
	return op.audit(event)
}

func authFailure(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return errUnauthenticated
	}
	return err
}

func (op *operation) sessionActor(token string) (principal, error) {
	hash := tokenHash(token)
	var source, actorID, clientID string
	var bootstrapHash []byte
	var groups []string
	err := op.row(`SELECT source,actor_id,bootstrap_hash,approved_groups,oidc_client_id FROM gateway_sessions
		WHERE token_hash=$1 AND expires_at>$2`, hash, op.now).
		Scan(&source, &actorID, &bootstrapHash, pq.Array(&groups), &clientID)
	if err != nil {
		return principal{}, authFailure(err)
	}
	var actor principal
	if source == "oidc" {
		if op.gateway.oidc == nil || clientID != op.gateway.oidc.oauth.ClientID {
			return principal{}, errUnauthenticated
		}
		var issuer string
		if err := op.row("SELECT issuer FROM gateway_admin_actors WHERE id=$1", actorID).Scan(&issuer); err != nil {
			return principal{}, authFailure(err)
		}
		if issuer != op.gateway.oidc.issuer {
			return principal{}, errUnauthenticated
		}
		assignments, err := op.currentAssignments(actorID, groups, true)
		if err != nil {
			return principal{}, err
		}
		actor.AdminIdentity = AdminIdentity{Actor{Kind: "human", ID: actorID}, assignments}
	} else {
		if !op.gateway.configuredCredential(bootstrapHash, source) {
			return principal{}, errUnauthenticated
		}
		id, _, _, err := op.activeBootstrap(bootstrapHash, false)
		if err != nil {
			return principal{}, err
		}
		identity := Actor{Kind: "system", ID: id}
		if source == "emergency" {
			identity = Actor{Kind: "human", ID: actorID}
		}
		actor = bootstrapPrincipal(identity, id)
	}
	actor.sessionHash = hash
	return actor, nil
}

func (g *Gateway) validAdminOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	expected := g.adminOrigin
	if expected == "" {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		expected = scheme + "://" + r.Host
	}
	return origin == expected
}

func (op *operation) validAdminOrigin() bool {
	return op.gateway.validAdminOrigin(op.request)
}

func (g *Gateway) adminCookie(r *http.Request, name, value string, maxAge int, sameSite http.SameSite) *http.Cookie {
	return &http.Cookie{
		Name: name, Value: value, Path: g.adminBasePath + adminCookiePath, MaxAge: maxAge,
		HttpOnly: true, SameSite: sameSite,
		Secure: r.TLS != nil || strings.HasPrefix(g.adminOrigin, "https://"),
	}
}

func (op *operation) createAdminSession(source string, actor principal, bootstrapHash []byte, groups []string, ttl time.Duration) (reply, error) {
	token, err := randomID("gw_session_")
	if err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`DELETE FROM gateway_sessions WHERE expires_at <= $1`, op.now); err != nil {
		return reply{}, err
	}
	actorID := actor.Actor.ID
	if source == "bootstrap" {
		actorID = ""
	}
	if groups == nil {
		groups = []string{}
	}
	var boundHash any
	if bootstrapHash != nil {
		boundHash = bootstrapHash
	}
	clientID := ""
	if source == "oidc" {
		clientID = op.gateway.oidc.oauth.ClientID
	}
	if _, err := op.exec(`INSERT INTO gateway_sessions (token_hash,bootstrap_hash,expires_at,source,actor_id,approved_groups,oidc_client_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7)`, tokenHash(token), boundHash, op.now.Add(ttl), source, actorID, pq.Array(groups), clientID); err != nil {
		return reply{}, err
	}
	op.actor = actor
	view, err := op.adminSessionView()
	if err != nil {
		return reply{}, err
	}
	return reply{status: 200, body: view,
		cookie: op.gateway.adminCookie(op.request, adminCookie, token, int(ttl.Seconds()), http.SameSiteStrictMode)}, nil
}

func login(op *operation) (reply, error) {
	if !op.validAdminOrigin() {
		return reply{}, errForbidden
	}
	var body struct {
		Token  string `json:"admin_token"`
		Reason string `json:"reason"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	hash := tokenHash(body.Token)
	if !op.gateway.configuredCredential(hash, "") {
		return reply{}, errUnauthenticated
	}
	id, purpose, actorID, err := op.activeBootstrap(hash, true)
	if err != nil {
		return reply{}, err
	}
	identity := Actor{Kind: "system", ID: id, Role: workbenchSuperadmin}
	op.event.Actor, op.event.CredentialID = &identity, id
	ttl := adminSessionTTL
	if purpose == "emergency" {
		identity.Kind, identity.ID = "human", actorID
		op.event.Action, op.event.ReasonCode = "auth.login", "emergency"
		if !validLabel(strings.TrimSpace(body.Reason), 512) {
			return reply{}, invalid("An emergency login reason is required")
		}
		op.event.Reason = strings.TrimSpace(body.Reason)
		ttl = emergencySessionTTL
	} else if body.Reason != "" {
		return reply{}, errUnauthenticated
	}
	return op.createAdminSession(purpose, bootstrapPrincipal(identity, id), hash, nil, ttl)
}

func session(op *operation) (reply, error) {
	view, err := op.adminSessionView()
	return respond(200, view), err
}

func logout(op *operation) (reply, error) {
	if op.actor.sessionHash != nil {
		if _, err := op.exec(`DELETE FROM gateway_sessions WHERE token_hash = $1`, op.actor.sessionHash); err != nil {
			return reply{}, err
		}
	}
	return reply{status: 204, cookie: op.gateway.adminCookie(op.request, adminCookie, "", -1, http.SameSiteStrictMode)}, nil
}

func revokeActorSessions(op *operation) (reply, error) {
	id := op.request.PathValue("actor_id")
	var found bool
	err := op.row(`SELECT EXISTS (SELECT 1 FROM gateway_admin_actors WHERE id=$1)
		OR EXISTS (SELECT 1 FROM gateway_bootstrap_credentials WHERE actor_id=$1 AND actor_id<>'')`, id).Scan(&found)
	if err != nil {
		return reply{}, err
	}
	if !found {
		return reply{}, errNotFound
	}
	op.event.TargetActorID = id
	_, err = op.exec("DELETE FROM gateway_sessions WHERE actor_id=$1", id)
	return respond(204, nil), err
}
