package identity

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/platform/database"
)

type ClientRef struct{ WorkspaceID, ClientID string }

type APIKey struct {
	Policies []*AdminGrant
	ClientRef
	KeyID                string
	Projects             []string
	ExpiresAt, RevokedAt *time.Time
}

func (s *Store) changeClient(ctx context.Context, c ClientRef, fn func(pgx.Tx) error) error {
	if !validID(c.WorkspaceID) || !validID(c.ClientID) {
		return ErrInvalid
	}
	return database.WithTx(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		var ok bool
		err := tx.QueryRow(ctx, `SELECT true FROM identity_access_clients WHERE workspace_id=$1 AND client_id=$2 FOR UPDATE`, c.WorkspaceID, c.ClientID).Scan(&ok)
		if err != nil {
			return checked(err)
		}
		return fn(tx)
	})
}

// ReplaceGrants removes dependent key scopes first. Regranting a project
// later must not silently restore access to previously issued keys.
func (s *Store) ReplaceGrants(ctx context.Context, c ClientRef, projects []string) error {
	if projects == nil {
		return ErrInvalid
	}
	return s.changeClient(ctx, c, func(tx pgx.Tx) error {
		args := []any{c.WorkspaceID, c.ClientID, projects}
		for _, q := range []string{
			`DELETE FROM identity_api_key_projects WHERE workspace_id=$1 AND client_id=$2 AND NOT(project_id=ANY($3::text[]))`,
			`DELETE FROM identity_project_grants WHERE workspace_id=$1 AND client_id=$2 AND NOT(project_id=ANY($3::text[]))`,
			`INSERT INTO identity_project_grants(workspace_id,client_id,project_id) SELECT $1,$2,unnest($3::text[]) ON CONFLICT DO NOTHING`,
		} {
			if _, err := tx.Exec(ctx, q, args...); err != nil {
				return err
			}
		}
		return nil
	})
}

func (k *APIKey) replace(projects []string, now time.Time) error {
	if projects == nil {
		return ErrInvalid
	}
	if k.RevokedAt != nil || k.ExpiresAt != nil && !now.Before(*k.ExpiresAt) {
		return ErrDenied
	}
	k.Projects = slices.Clone(projects)
	return nil
}

func (k *APIKey) rotate(id string, now time.Time) (APIKey, error) {
	if !validID(id) || id == k.KeyID {
		return APIKey{}, ErrInvalid
	}
	next := *k
	if err := next.replace(k.Projects, now); err != nil {
		return APIKey{}, err
	}
	next.KeyID = id
	k.RevokedAt = &now
	return next, nil
}

func loadKey(ctx context.Context, tx pgx.Tx, c ClientRef, id string) (APIKey, error) {
	k := APIKey{ClientRef: c, KeyID: id}
	err := tx.QueryRow(ctx, `SELECT expires_at,revoked_at,ARRAY(SELECT project_id FROM identity_api_key_projects
 WHERE workspace_id=$1 AND client_id=$2 AND key_id=$3)
 FROM identity_api_keys WHERE workspace_id=$1 AND client_id=$2 AND key_id=$3 FOR UPDATE`, c.WorkspaceID, c.ClientID, id).Scan(&k.ExpiresAt, &k.RevokedAt, &k.Projects)
	return k, checked(err)
}

func (k APIKey) saveProjects(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `DELETE FROM identity_api_key_projects WHERE workspace_id=$1 AND client_id=$2 AND key_id=$3`, k.WorkspaceID, k.ClientID, k.KeyID)
	if err != nil {
		return err
	}
	// The composite foreign key requires a current grant for every project.
	_, err = tx.Exec(ctx, `INSERT INTO identity_api_key_projects(workspace_id,client_id,key_id,project_id)
 SELECT $1,$2,$3,unnest($4::text[])`, k.WorkspaceID, k.ClientID, k.KeyID, k.Projects)
	return err
}

func (s *Store) ReplaceKeyProjects(ctx context.Context, c ClientRef, id string, projects []string) error {
	return s.changeClient(ctx, c, func(tx pgx.Tx) error {
		k, err := loadKey(ctx, tx, c, id)
		if err != nil {
			return err
		}
		if err = k.replace(projects, time.Now()); err != nil {
			return err
		}
		return k.saveProjects(ctx, tx)
	})
}

func (k APIKey) insert(ctx context.Context, tx pgx.Tx, token string) error {
	_, err := tx.Exec(ctx, `INSERT INTO identity_api_keys(workspace_id,client_id,key_id,key_hash,expires_at,masked_key)
 VALUES($1,$2,$3,$4,$5,$6)`, k.WorkspaceID, k.ClientID, k.KeyID, digest(token), k.ExpiresAt, "corgi_live_…"+token[len(token)-6:])
	if err != nil {
		return err
	}
	return k.saveProjects(ctx, tx)
}

func (s *Store) IssueKey(ctx context.Context, k APIKey) (string, error) {
	if !validID(k.KeyID) {
		return "", ErrInvalid
	}
	if err := k.replace(k.Projects, time.Now()); err != nil {
		return "", err
	}
	token := "corgi_live_" + secret()
	err := s.changeClient(ctx, k.ClientRef, func(tx pgx.Tx) error { return k.insert(ctx, tx, token) })
	if err != nil {
		return "", err
	}
	return token, nil
}

func (k APIKey) revoke(ctx context.Context, tx pgx.Tx) error {
	tag, err := tx.Exec(ctx, `UPDATE identity_api_keys SET revoked_at=$4 WHERE workspace_id=$1 AND client_id=$2 AND key_id=$3 AND revoked_at IS NULL`, k.WorkspaceID, k.ClientID, k.KeyID, k.RevokedAt)
	if err == nil && tag.RowsAffected() != 1 {
		return ErrDenied
	}
	return err
}

func (s *Store) RevokeKey(ctx context.Context, c ClientRef, id string) error {
	return s.changeClient(ctx, c, func(tx pgx.Tx) error {
		now := time.Now()
		return (APIKey{ClientRef: c, KeyID: id, RevokedAt: &now}).revoke(ctx, tx)
	})
}

func (s *Store) RotateKey(ctx context.Context, c ClientRef, oldID, newID string) (string, error) {
	token := "corgi_live_" + secret()
	err := s.changeClient(ctx, c, func(tx pgx.Tx) error {
		old, err := loadKey(ctx, tx, c, oldID)
		if err != nil {
			return err
		}
		next, err := old.rotate(newID, time.Now())
		if err != nil {
			return err
		}
		if err = old.revoke(ctx, tx); err != nil {
			return err
		}
		return next.insert(ctx, tx, token)
	})
	if err != nil {
		return "", err
	}
	return token, nil
}

func (s *Store) AuthenticateKey(ctx context.Context, target Scope, token string) (APIKey, error) {
	var k APIKey
	if token == "" {
		return k, ErrDenied
	}
	err := s.pool.QueryRow(ctx, `WITH authenticated AS (SELECT k.workspace_id,k.client_id,k.key_id,k.expires_at,jsonb_build_array(g.policy,a.policy) AS policies
 FROM identity_api_keys k JOIN identity_api_key_projects a USING(workspace_id,client_id,key_id)
 JOIN identity_effective_grants g USING(workspace_id,client_id,project_id)
 JOIN identity_access_clients c USING(workspace_id,client_id)
 JOIN identity_workspaces w USING(workspace_id)
 JOIN catalog_projects p USING(workspace_id,project_id)
 WHERE k.workspace_id=$1 AND a.project_id=$2 AND k.key_hash=$3 AND k.revoked_at IS NULL
 AND k.suspended_reason IS NULL AND (k.revoke_after IS NULL OR k.revoke_after>now())
 AND coalesce((a.policy->>'enabled')::boolean,true) AND coalesce((g.policy->>'enabled')::boolean,true)
 AND (k.expires_at IS NULL OR k.expires_at>now()) AND c.enabled AND w.enabled AND p.enabled AND p.archived_at IS NULL),
 touched AS (UPDATE identity_api_keys k SET last_used_at=now() FROM authenticated a
 WHERE k.key_id=a.key_id AND k.workspace_id=a.workspace_id AND (k.last_used_at IS NULL OR k.last_used_at<now()-interval '1 minute'))
 SELECT workspace_id,client_id,key_id,expires_at,policies FROM authenticated`, target.WorkspaceID, target.ProjectID, digest(token)).Scan(&k.WorkspaceID, &k.ClientID, &k.KeyID, &k.ExpiresAt, &k.Policies)
	if err != nil {
		return APIKey{}, checked(err)
	}
	k.Projects = []string{target.ProjectID}
	return k, nil
}

func (s *Store) BindOAuth(ctx context.Context, c ClientRef, issuer, subject string) error {
	if !validID(issuer) || !validID(subject) {
		return ErrInvalid
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO identity_oauth_bindings(issuer,subject,workspace_id,client_id) VALUES($1,$2,$3,$4)`, issuer, subject, c.WorkspaceID, c.ClientID)
	return err
}

// AuthenticateBearer binds the issuer's client_id, never a delegated user's sub.
func (s *Store) AuthenticateBearer(r *http.Request, v *Verifier, g ProjectGrant, requiredScope string) (Principal, error) {
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if v == nil || len(r.Header.Values("Authorization")) != 1 || !ok || !strings.EqualFold(scheme, "Bearer") {
		return Principal{}, ErrInvalidToken
	}
	p, err := v.Verify(token, time.Now())
	if err != nil {
		return Principal{}, err
	}
	if !slices.Contains(p.Scopes, requiredScope) {
		return Principal{}, ErrDenied
	}
	var allowed bool
	err = s.pool.QueryRow(r.Context(), "SELECT true"+activeGrant+` AND EXISTS(SELECT 1 FROM identity_oauth_bindings
 WHERE workspace_id=$1 AND client_id=$2 AND issuer=$4 AND subject=$5)`, g.WorkspaceID, g.ClientID, g.ProjectID, p.Issuer, p.ClientID).Scan(&allowed)
	if err != nil {
		return Principal{}, checked(err)
	}
	return p, nil
}

// KeyWorkspace resolves only the routing scope. AuthenticateKey must still
// validate the selected project, client and workspace.
func (s *Store) KeyWorkspace(ctx context.Context, token string) (string, error) {
	if token == "" {
		return "", ErrDenied
	}
	var w string
	err := s.pool.QueryRow(ctx, "SELECT workspace_id FROM identity_api_keys WHERE key_hash=$1 AND suspended_reason IS NULL AND (revoke_after IS NULL OR revoke_after>now()) AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>now())", digest(token)).Scan(&w)
	return w, checked(err)
}
