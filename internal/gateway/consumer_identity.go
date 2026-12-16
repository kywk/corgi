package gateway

import (
	"database/sql"
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"github.com/lib/pq"
	"github.com/whippet/corgi/internal/identity"
)

// OAuthConfig pins the issuer and its public signing keys at Gateway startup.
type OAuthConfig struct {
	Issuer   string          `json:"issuer"`
	Audience string          `json:"audience"`
	JWKS     json.RawMessage `json:"jwks"`
}

type consumerOAuth struct {
	issuer   string
	verifier *identity.Verifier
}

func configureConsumerOAuth(cfg *OAuthConfig) (*consumerOAuth, error) {
	if cfg == nil {
		return nil, nil
	}
	v, err := identity.NewVerifier(cfg.Issuer, cfg.Audience, cfg.JWKS)
	if err != nil {
		return nil, err
	}
	return &consumerOAuth{cfg.Issuer, v}, nil
}

var consumerAlias = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

func registrationAction(action string) bool {
	switch action {
	case "requestAgent", "registerSkill", "registerHarness":
		return true
	}
	return false
}

func consumerAction(action string) bool {
	switch action {
	case "discover", "invoke", "read", "resume", "cancel":
		return true
	}
	return registrationAction(action)
}

// Both credential types, discovery and background delivery use the same
// Workspace and Project binding. Empty target sets never mean wildcard.
const activeClientJoin = `
 JOIN gateway_access_clients ac ON (ac.workspace_id,ac.id)=(c.workspace_id,c.access_client_id) AND ac.enabled
 JOIN gateway_access_client_projects cp ON (cp.workspace_id,cp.access_client_id,cp.project_id)=
 (c.workspace_id,c.access_client_id,c.project_id) AND cp.enabled `

const effectiveTargets = `CASE WHEN '*'=ANY(cp.targets) THEN c.targets WHEN '*'=ANY(c.targets) THEN cp.targets
 ELSE ARRAY(SELECT target FROM unnest(c.targets) target WHERE target=ANY(cp.targets)) END`

const effectiveActions = `ARRAY(SELECT action FROM unnest(c.actions) action WHERE action=ANY(cp.actions)
 AND (action IN ('requestAgent','registerSkill','registerHarness') OR
 (cardinality(c.targets)>0 AND cardinality(cp.targets)>0 AND
 ('*'=ANY(c.targets) OR '*'=ANY(cp.targets) OR c.targets && cp.targets))))`

func (p principal) hasConsumerAction(action string) bool {
	return consumerAction(action) && slices.Contains(p.consumerActions, action)
}

// The caller must resolve the publication inside this principal's Project.
func (p principal) allows(action, alias string) bool {
	return !registrationAction(action) && p.hasConsumerAction(action) && p.allowsTarget(alias)
}

func (p principal) allowsTarget(alias string) bool {
	return consumerAlias.MatchString(alias) && (slices.Contains(p.consumerTargets, "*") || slices.Contains(p.consumerTargets, alias))
}

var errProjectInaccessible = &apiError{404, "project_inaccessible", "Project inaccessible"}

func (op *operation) resolveConsumer(token string) (principal, error) {
	if op.request == nil || op.request.URL == nil {
		return principal{}, errUnauthenticated
	}
	var p principal
	var claims identity.Principal
	project := op.request.PathValue("project")
	path := op.request.URL.Path
	if validProjectKeyV2(token) {
		var suspended bool
		err := op.row(`SELECT k.id,k.lineage_id,k.workspace_id,l.access_client_id,l.suspended_at IS NOT NULL,
 CASE WHEN l.rate_limit_rps>0 THEN LEAST(l.rate_limit_rps,
 (SELECT min(NULLIF(p.rps_limit,0)) FROM gateway_consumers c
 JOIN gateway_projects p ON (p.workspace_id,p.id)=(c.workspace_id,c.project_id)
 WHERE c.workspace_id=l.workspace_id AND c.lineage_id=l.lineage_id AND c.enabled)) ELSE 0 END
 FROM gateway_keys k JOIN gateway_key_lineages l USING(workspace_id,lineage_id)
 JOIN gateway_workspaces w ON w.id=k.workspace_id
 JOIN gateway_access_clients client ON (client.workspace_id,client.id)=(l.workspace_id,l.access_client_id) AND client.enabled
 WHERE k.token_hash=$1 AND (l.environment='prod')=$3 AND w.status='active'
 AND l.revoked_at IS NULL AND k.revoked_at IS NULL AND k.expires_at>$2
 AND (k.revoke_after IS NULL OR k.revoke_after>$2)
 FOR SHARE OF w,l,client FOR UPDATE OF k`, tokenHash(token), op.now, strings.HasPrefix(token, projectLivePrefix)).
			Scan(&p.keyID, &p.keyLineageID, &p.WorkspaceID, &p.accessClientID, &suspended, &p.keyRateLimitRPS)
		if err != nil {
			return principal{}, authFailure(err)
		}
		if suspended {
			return principal{}, errCredentialSuspended
		}
		p.credentialID = p.keyID
		p.Actor = Actor{Kind: "consumer", ID: p.keyLineageID, Role: "consumer"}
		if project == "" && path != "/v1/handshake" && path != "/v1/projects" {
			return principal{}, errProjectInaccessible
		}
		if _, err = op.exec(`UPDATE gateway_keys SET last_used_at=GREATEST(last_used_at,$2) WHERE id=$1`, p.keyID, op.now); err != nil {
			return principal{}, err
		}
		if project == "" {
			return p, nil
		}
		err = op.row(`SELECT c.id,c.project_id,`+effectiveActions+`,`+effectiveTargets+`
 FROM gateway_consumers c `+activeClientJoin+` JOIN gateway_projects p ON (p.workspace_id,p.id)=(c.workspace_id,c.project_id)
 WHERE c.workspace_id=$1 AND c.lineage_id=$2 AND (p.id=$3 OR p.slug=$3)
 AND c.enabled AND NOT p.is_subproject AND p.status<>'archived' FOR SHARE`, p.WorkspaceID, p.keyLineageID, project).Scan(&p.consumerID, &p.ProjectID, pq.Array(&p.consumerActions), pq.Array(&p.consumerTargets))
		if err == sql.ErrNoRows {
			if !op.childRuntimeRoute(project) {
				return principal{}, errProjectInaccessible
			}
			p, err = op.resolveSubprojectConsumer(p, project)
		}
		if err != nil {
			return principal{}, err
		}
	} else {
		prefix := "/v1/projects/" + project
		// The protocol adapter pins the canonical project ID, then strips
		// the project prefix for A2A or retains the original slug for MCP.
		internal := op.ctx.Value(protocolInternal{}) != nil && (strings.HasPrefix(path, "/agents/") || strings.HasPrefix(path, "/v1/projects/") && strings.HasSuffix(path, "/mcp"))
		if project == "" || !(internal || path == "/artifacts/download" || path == prefix+"/mcp" || strings.HasPrefix(path, prefix+"/agents/")) {
			return principal{}, errUnauthenticated
		}
		oauth := op.gateway.oauth
		if oauth == nil {
			return principal{}, errUnauthenticated
		}
		verified, err := oauth.verifier.Verify(token, op.now)
		if err != nil {
			return principal{}, errUnauthenticated
		}
		claims = verified
		err = op.row(`SELECT c.id,c.workspace_id,c.project_id,c.access_client_id,`+effectiveActions+`,`+effectiveTargets+`
    FROM gateway_oauth_clients o JOIN gateway_consumers c ON
    (o.workspace_id,o.project_id,o.consumer_id)=(c.workspace_id,c.project_id,c.id) `+activeClientJoin+`
    JOIN gateway_projects p ON (p.workspace_id,p.id)=(c.workspace_id,c.project_id)
 JOIN gateway_workspaces w ON w.id=p.workspace_id
 WHERE o.issuer=$1 AND o.client_id=$2 AND o.enabled AND c.enabled AND c.lineage_id IS NULL
 AND (p.id=$3 OR p.slug=$3) AND NOT p.is_subproject AND p.status<>'archived' AND w.status='active' FOR SHARE`,
			claims.Issuer, claims.ClientID, project).Scan(&p.consumerID, &p.WorkspaceID, &p.ProjectID, &p.accessClientID,
			pq.Array(&p.consumerActions), pq.Array(&p.consumerTargets))
		if err != nil {
			return principal{}, authFailure(err)
		}
		p.consumerActions = slices.DeleteFunc(p.consumerActions, func(a string) bool { return !slices.Contains(claims.Scopes, a) })
	}
	if len(p.consumerActions) == 0 {
		return principal{}, errForbidden
	}
	p.principalKind = "service"
	issuer, subject := "service", p.consumerID
	if p.parentProjectID != "" {
		issuer, subject = "subproject", p.sourceConsumerID
	} else if claims.UserSubject != "" {
		p.principalKind, issuer, subject = "delegated", claims.Issuer, claims.UserSubject
	}
	id, err := randomID("principal-")
	if err != nil {
		return principal{}, err
	}
	// Principal bindings are immutable. A concurrent insert can win, so read
	// the winner in a fresh READ COMMITTED statement after ON CONFLICT.
	args := []any{p.WorkspaceID, p.ProjectID, p.consumerID, p.principalKind, issuer, subject}
	err = op.row(`INSERT INTO gateway_principals(workspace_id,project_id,consumer_id,kind,issuer,subject,id)
 VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT (workspace_id,project_id,consumer_id,kind,issuer,subject)
 DO NOTHING RETURNING id`, append(args, id)...).Scan(&p.principalID)
	if err == sql.ErrNoRows {
		err = op.row(`SELECT id FROM gateway_principals WHERE workspace_id=$1 AND project_id=$2 AND consumer_id=$3
 AND kind=$4 AND issuer=$5 AND subject=$6`, args...).Scan(&p.principalID)
	}
	if err != nil {
		return principal{}, err
	}
	p.UserID = p.principalID
	p.Actor = Actor{Kind: "consumer", ID: p.consumerID, Role: "consumer"}
	return p, nil
}
