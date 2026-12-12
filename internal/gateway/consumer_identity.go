package gateway

import (
	"database/sql"
	"encoding/json"
	"regexp"
	"slices"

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

func consumerAction(action string) bool {
	switch action {
	case "discover", "invoke", "read", "resume", "cancel":
		return true
	}
	return false
}

// The caller must resolve the publication inside this principal's Project.
func (p principal) allows(action, alias string) bool {
	return consumerAction(action) && slices.Contains(p.consumerActions, action) &&
		consumerAlias.MatchString(alias) && (slices.Contains(p.consumerTargets, "*") || slices.Contains(p.consumerTargets, alias))
}

// resolveConsumer uses only the bearer credential. No request-supplied identity
// or scope participates in the lookup. Call once per operation, within its tx.
func (op *operation) resolveConsumer(token string) (principal, error) {
	var p principal
	var claims identity.Principal
	if validProjectKeyV2(token) {
		var suspended bool
		err := op.row(`SELECT matched.id,matched.lineage_id,c.workspace_id,c.project_id,
    matched.suspended_at IS NOT NULL,`+effectiveKeyRateLimit+`,c.actions,c.targets
    FROM gateway_keys matched JOIN gateway_consumers c ON
    (matched.workspace_id,matched.project_id,matched.consumer_id)=(c.workspace_id,c.project_id,c.id)
    WHERE matched.token_hash=$1 AND matched.lineage_id=c.id AND c.enabled
    AND matched.revoked_at IS NULL AND matched.expires_at>$2
    AND (matched.revoke_after IS NULL OR matched.revoke_after>$2)
    FOR UPDATE OF matched FOR SHARE OF c`, tokenHash(token), op.now).
			Scan(&p.keyID, &p.keyLineageID, &p.WorkspaceID, &p.ProjectID, &suspended, &p.keyRateLimitRPS,
				pq.Array(&p.consumerActions), pq.Array(&p.consumerTargets))
		if err != nil {
			return principal{}, authFailure(err)
		}
		if suspended {
			return principal{}, errCredentialSuspended
		}
		p.consumerID, p.credentialID = p.keyLineageID, p.keyID
		if _, err := op.exec(`UPDATE gateway_keys SET last_used_at=$2 WHERE id=$1`, p.keyID, op.now); err != nil {
			return principal{}, err
		}
	} else {
		oauth := op.gateway.oauth
		if oauth == nil {
			return principal{}, errUnauthenticated
		}
		verified, err := oauth.verifier.Verify(token, op.now)
		if err != nil {
			return principal{}, errUnauthenticated
		}
		claims = verified
		err = op.row(`SELECT c.id,c.workspace_id,c.project_id,c.actions,c.targets
    FROM gateway_oauth_clients o JOIN gateway_consumers c ON
    (o.workspace_id,o.project_id,o.consumer_id)=(c.workspace_id,c.project_id,c.id)
    WHERE o.issuer=$1 AND o.client_id=$2 AND o.enabled AND c.enabled FOR SHARE`,
			claims.Issuer, claims.ClientID).Scan(&p.consumerID, &p.WorkspaceID, &p.ProjectID,
			pq.Array(&p.consumerActions), pq.Array(&p.consumerTargets))
		if err != nil {
			return principal{}, authFailure(err)
		}
		p.consumerActions = slices.DeleteFunc(p.consumerActions, func(a string) bool { return !slices.Contains(claims.Scopes, a) })
	}
	if len(p.consumerActions) == 0 || len(p.consumerTargets) == 0 {
		return principal{}, errForbidden
	}
	p.principalKind = "service"
	issuer, subject := "service", p.consumerID
	if claims.UserSubject != "" {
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
