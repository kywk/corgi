package gateway

import (
	"context"
	"crypto/subtle"
	"fmt"
	"time"
)

type BootstrapToken struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}

type bootstrapCredential struct {
	hash      []byte
	purpose   string
	actorID   string
	expiresAt *time.Time
}

func configuredBootstrap(v1Token string, admin AdminConfig) ([]bootstrapCredential, error) {
	var credentials []bootstrapCredential
	appendToken := func(token, purpose, actorID string, expiresAt *time.Time) error {
		if token == "" {
			return fmt.Errorf("configure a nonempty %s token", purpose)
		}
		hash := tokenHash(token)
		for _, credential := range credentials {
			if subtle.ConstantTimeCompare(hash, credential.hash) == 1 {
				return fmt.Errorf("configure distinct bootstrap and emergency tokens")
			}
		}
		credentials = append(credentials, bootstrapCredential{hash, purpose, actorID, expiresAt})
		return nil
	}
	if v1Token != "" {
		if err := appendToken(v1Token, "bootstrap", "", nil); err != nil {
			return nil, err
		}
	}
	for _, token := range admin.BootstrapTokens {
		if token.ExpiresAt.IsZero() {
			return nil, fmt.Errorf("configure expires_at for each additional bootstrap token")
		}
		expires := token.ExpiresAt.UTC().Truncate(time.Microsecond)
		if err := appendToken(token.Token, "bootstrap", "", &expires); err != nil {
			return nil, err
		}
	}
	for id, token := range admin.EmergencyTokens {
		if !validID(id) {
			return nil, fmt.Errorf("configure a valid emergency actor ID")
		}
		if err := appendToken(token, "emergency", id, nil); err != nil {
			return nil, err
		}
	}
	return credentials, nil
}

func (g *Gateway) registerBootstrap(ctx context.Context) error {
	if len(g.bootstrap) == 0 {
		return nil
	}
	tx, now, err := g.transaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, credential := range g.bootstrap {
		id, err := randomID("bootstrap-")
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO gateway_bootstrap_credentials
			(id,purpose,actor_id,token_hash,issued_at,expires_at) VALUES ($1,$2,$3,$4,$5,$6)
			ON CONFLICT (token_hash) DO NOTHING`, id, credential.purpose, credential.actorID, credential.hash,
			now, credential.expiresAt); err != nil {
			return err
		}
		var matches bool
		if err := tx.QueryRowContext(ctx, `SELECT purpose=$2 AND actor_id=$3 AND expires_at IS NOT DISTINCT FROM $4
			FROM gateway_bootstrap_credentials WHERE token_hash=$1`, credential.hash, credential.purpose,
			credential.actorID, credential.expiresAt).Scan(&matches); err != nil {
			return err
		}
		if !matches {
			return fmt.Errorf("a configured token already has a different purpose, actor or expiry")
		}
	}
	return tx.Commit()
}

func (g *Gateway) configuredCredential(hash []byte, purpose string) bool {
	for _, credential := range g.bootstrap {
		if subtle.ConstantTimeCompare(hash, credential.hash) == 1 &&
			(purpose == "" || purpose == credential.purpose) {
			return true
		}
	}
	return false
}

func (op *operation) activeBootstrap(hash []byte, use bool) (id, purpose, actorID string, err error) {
	const active = " WHERE token_hash=$1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>$2)"
	if use {
		err = op.row("UPDATE gateway_bootstrap_credentials SET last_used_at=$2"+active+" RETURNING id,purpose,actor_id",
			hash, op.now).Scan(&id, &purpose, &actorID)
	} else {
		err = op.row("SELECT id,purpose,actor_id FROM gateway_bootstrap_credentials"+active, hash, op.now).
			Scan(&id, &purpose, &actorID)
	}
	return id, purpose, actorID, authFailure(err)
}

type bootstrapMetadata struct {
	ID         string     `json:"id"`
	Purpose    string     `json:"purpose"`
	ActorID    string     `json:"actor_id,omitempty"`
	IssuedAt   time.Time  `json:"issued_at"`
	ExpiresAt  *time.Time `json:"expires_at"`
	RevokedAt  *time.Time `json:"revoked_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

func listBootstrapCredentials(op *operation) (reply, error) {
	rows, err := op.rows(`SELECT id,purpose,actor_id,issued_at,expires_at,revoked_at,last_used_at
		FROM gateway_bootstrap_credentials ORDER BY issued_at,id`)
	if err != nil {
		return reply{}, err
	}
	items, err := collect(rows, func(row scanner) (bootstrapMetadata, error) {
		var m bootstrapMetadata
		err := row.Scan(&m.ID, &m.Purpose, &m.ActorID, &m.IssuedAt, &m.ExpiresAt, &m.RevokedAt, &m.LastUsedAt)
		asUTC(&m.IssuedAt)
		asUTC(m.ExpiresAt)
		asUTC(m.RevokedAt)
		asUTC(m.LastUsedAt)
		return m, err
	})
	return respond(200, map[string][]bootstrapMetadata{"credentials": items}), err
}

func revokeBootstrapCredential(op *operation) (reply, error) {
	id := op.request.PathValue("credential_id")
	var found string
	if err := op.row(`UPDATE gateway_bootstrap_credentials SET revoked_at=COALESCE(revoked_at,$2)
		WHERE id=$1 RETURNING id`, id, op.now).Scan(&found); err != nil {
		return reply{}, missing(err)
	}
	op.event.CredentialID = found
	op.event.ReasonCode = "revoked"
	return respond(204, nil), nil
}
