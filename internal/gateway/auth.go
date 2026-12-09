package gateway

import (
	"database/sql"
	"errors"
	"net/http"
	"slices"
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
	workbenchAssignments []workbenchAssignment
	keyID                string // Gateway-authenticated Project key ID, empty for host identities.
	keyLineageID         string
	keyRateLimitRPS      int64
	nodeID               string
	credentialID         string
	sessionHash          []byte
}

func (g *Gateway) hostIdentity(r *http.Request, required Role) (principal, error) {
	if required == "" || required == roleNode || r.Header.Get("Authorization") != "" {
		return principal{}, nil
	}
	admin := rolesForGate(required) != nil
	if admin {
		if _, err := r.Cookie(adminCookie); err == nil {
			return principal{}, nil
		}
		if g.adminIdentity != nil {
			identity, err := g.adminIdentity(r)
			if err != nil {
				return principal{}, errUnauthenticated
			}
			if identity.Actor != (Actor{}) || len(identity.Grants) > 0 {
				if identity.Actor.Kind != "human" || !validID(identity.Actor.ID) {
					return principal{}, errUnauthenticated
				}
				for _, grant := range identity.Grants {
					if !validGrant(grant) {
						return principal{}, errUnauthenticated
					}
				}
				identity.Grants = mergeGrants(identity.Grants)
				identity.Actor.Role = firstAdminRole(identity.Grants)
				return principal{AdminIdentity: identity}, nil
			}
		}
	}
	if g.identity == nil {
		return principal{}, nil
	}
	identity, err := g.identity(r)
	if err != nil {
		return principal{}, errUnauthenticated
	}
	actor := principal{Identity: identity}
	switch identity.Role {
	case RolePlatformAdmin, RoleProjectAdmin:
		scope := Scope{}
		if identity.Role == RoleProjectAdmin {
			scope.ProjectID = identity.ProjectID
		}
		if grant := (Grant{Role: identity.Role, Scope: scope}); validGrant(grant) {
			actor.Grants = []Grant{grant}
		}
		actor.Actor = Actor{Kind: "system", ID: "embedded", Role: identity.Role}
		if validID(identity.UserID) {
			actor.Actor = Actor{Kind: "human", ID: identity.UserID, Role: identity.Role}
		}
	case RoleProject:
		actor.Actor = Actor{Kind: "consumer", ID: identity.UserID, Role: identity.Role}
	}
	return actor, nil
}

func (op *operation) authenticate(required Role) (principal, error) {
	r := op.request
	actor := op.host
	var err error
	admin := rolesForGate(required) != nil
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
	if actor.Role == "" && actor.Actor.ID == "" {
		return principal{}, errUnauthenticated
	}
	if admin {
		op.actor = actor
		op.workbenchGrants, err = op.workbenchLegacyGrants(op.workbenchAccess, r.PathValue("project_id"))
		if err != nil {
			return principal{}, err
		}
		grants := op.adminGrants("")
		validSession := required == adminSession && (len(actor.workbenchAssignments) != 0 || r.Method == http.MethodDelete && actor.sessionHash != nil)
		if len(grants) == 0 && !validSession && !op.hasWorkbenchRouteAction() {
			return principal{}, errForbidden
		}
		actor.Role = firstAdminRole(grants)
		return actor, nil
	}
	if actor.Role != required {
		return principal{}, errForbidden
	}
	if actor.Role == RoleProject && !validID(actor.UserID) {
		return principal{}, errUnauthenticated
	}
	if actor.Role == roleNode && actor.nodeID != r.PathValue("node_id") {
		return principal{}, errNotFound
	}
	if err := op.limitConsumerRequest(actor); err != nil {
		return principal{}, err
	}
	return actor, nil
}

func platformPrincipal(actor Actor, credentialID string) principal {
	actor.Role = RolePlatformAdmin
	return principal{
		Identity:      Identity{Role: RolePlatformAdmin},
		AdminIdentity: AdminIdentity{Actor: actor, Grants: []Grant{{Role: RolePlatformAdmin}}},
		credentialID:  credentialID,
	}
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
		return platformPrincipal(Actor{Kind: "system", ID: id}, id), nil
	}
	var actor principal
	switch {
	case strings.HasPrefix(token, projectKeyPrefix):
		var suspended bool
		err := op.row(`WITH matched AS (
			SELECT id,COALESCE(lineage_id,id) AS lineage_id,project_id,role,workspace_ids,suspended_at,rate_limit_rps
			FROM gateway_keys WHERE token_hash=$1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>$2)
			AND (token_format='v1' OR $3) FOR UPDATE
		), used AS (
			UPDATE gateway_keys SET last_used_at=$2 FROM matched
			WHERE gateway_keys.id=matched.id AND matched.suspended_at IS NULL
		)
		SELECT id,lineage_id,project_id,role,workspace_ids,suspended_at IS NOT NULL, `+effectiveKeyRateLimit+`
		FROM matched`, hash, op.now, validProjectKeyV2(token)).
			Scan(&actor.keyID, &actor.keyLineageID, &actor.ProjectID, &actor.Role, pq.Array(&actor.WorkspaceIDs), &suspended, &actor.keyRateLimitRPS)
		if err != nil {
			return principal{}, authFailure(err)
		}
		if suspended {
			return principal{}, errCredentialSuspended
		}
		actor.credentialID = actor.keyID
		if actor.Role == RoleProject {
			actor.UserID = op.request.Header.Get("X-Gateway-User-ID")
			actor.Actor = Actor{Kind: "consumer", ID: actor.UserID, Role: actor.Role}
		} else {
			actor.Actor = Actor{Kind: "consumer", ID: actor.keyID, Role: actor.Role}
			actor.Grants = []Grant{{Role: actor.Role, Scope: Scope{ProjectID: actor.ProjectID}}}
		}
	case strings.HasPrefix(token, "gw_node_"):
		err := op.row(`UPDATE gateway_node_credentials SET last_used_at=$2
			WHERE token_hash=$1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>$2)
			RETURNING id,node_id`, hash, op.now).Scan(&actor.credentialID, &actor.nodeID)
		if err != nil {
			return principal{}, authFailure(err)
		}
		actor.Role = roleNode
		actor.Actor = Actor{Kind: "node", ID: actor.nodeID, Role: roleNode}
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
		grants, err := op.oidcGrants(actorID, groups)
		if err != nil {
			return principal{}, err
		}
		actor.AdminIdentity = AdminIdentity{Actor{Kind: "human", ID: actorID, Role: firstAdminRole(grants)}, grants}
		actor.workbenchAssignments, err = op.currentWorkbenchAssignments(actorID, groups, true)
		if err != nil {
			return principal{}, err
		}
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
		actor = platformPrincipal(identity, id)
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
	return reply{status: 200, body: sessionView(actor),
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
	identity := Actor{Kind: "system", ID: id, Role: RolePlatformAdmin}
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
	return op.createAdminSession(purpose, platformPrincipal(identity, id), hash, nil, ttl)
}

type adminSessionView struct {
	Role Role `json:"role"`
	AdminIdentity
	Workbench *workbenchSessionView `json:"workbench,omitempty"`
}

func sessionView(actor principal) adminSessionView {
	identity := actor.AdminIdentity
	if identity.Grants == nil {
		identity.Grants = []Grant{}
	}
	role := firstAdminRole(identity.Grants)
	if role == "" {
		role = workbenchSessionRole(actor.workbenchAssignments)
		identity.Actor.Role = role
	}
	return adminSessionView{Role: role, AdminIdentity: identity}
}

func session(op *operation) (reply, error) {
	view := sessionView(op.actor)
	var err error
	if op.gateway.workbenchScopes || len(op.actor.workbenchAssignments) != 0 {
		view.Workbench, err = op.workbenchSession()
	}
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

type grantRevocation struct {
	Role       Role   `json:"role"`
	Scope      *Scope `json:"scope"`
	Permission string `json:"permission"`
	Revoked    *bool  `json:"revoked"`
}

func setGrantRevocation(op *operation) (reply, error) {
	actorID := op.request.PathValue("actor_id")
	var body grantRevocation
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if body.Scope == nil || body.Revoked == nil {
		return reply{}, invalid("scope and revoked are required")
	}
	grant := Grant{Role: body.Role, Scope: *body.Scope}
	if body.Permission != "" {
		grant.Permissions = []string{body.Permission}
	}
	if !validGrant(grant) {
		return reply{}, invalid("Invalid grant role, scope or permission")
	}
	var found string
	if err := op.row("SELECT id FROM gateway_admin_actors WHERE id=$1", actorID).Scan(&found); err != nil {
		return reply{}, missing(err)
	}
	op.event.ProjectID, op.event.WorkspaceID = body.Scope.ProjectID, body.Scope.WorkspaceID
	args := []any{found, body.Role, body.Scope.ProjectID, body.Scope.WorkspaceID, body.Permission}
	query := `DELETE FROM gateway_admin_grant_revocations
		WHERE actor_id=$1 AND role=$2 AND project_id=$3 AND workspace_id=$4 AND permission=$5`
	op.event.ReasonCode = "restored"
	if *body.Revoked {
		query = `INSERT INTO gateway_admin_grant_revocations (actor_id,role,project_id,workspace_id,permission)
			VALUES ($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`
		op.event.ReasonCode = "revoked"
	}
	op.event.TargetActorID = found
	_, err := op.exec(query, args...)
	return respond(204, nil), err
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

func (op *operation) oidcGrants(actorID string, groups []string) ([]Grant, error) {
	var grants []Grant
	for _, group := range groups {
		grants = append(grants, op.gateway.oidc.groups[group]...)
	}
	grants = mergeGrants(grants)
	rows, err := op.rows(`SELECT role,project_id,workspace_id,permission FROM gateway_admin_grant_revocations
		WHERE actor_id=$1`, actorID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var role Role
		var scope Scope
		var permission string
		if err := rows.Scan(&role, &scope.ProjectID, &scope.WorkspaceID, &permission); err != nil {
			return nil, err
		}
		i := slices.IndexFunc(grants, func(g Grant) bool { return g.Role == role && g.Scope == scope })
		if i < 0 {
			continue
		}
		if permission == "" {
			grants = slices.Delete(grants, i, i+1)
		} else {
			grants[i].Permissions = slices.DeleteFunc(grants[i].Permissions, func(p string) bool { return p == permission })
		}
	}
	return grants, rows.Err()
}
