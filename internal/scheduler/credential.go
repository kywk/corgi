package scheduler

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/platform/audit"
	"github.com/whippet/corgi/internal/platform/database"
)

const (
	agentTokenPrefix          = "corgi_agt_"
	defaultAgentCredentialTTL = 90 * 24 * time.Hour
)

type AgentKey struct {
	credentialHash string
	WorkspaceID    string
	ProjectID      string
	AgentID        string
	Role           string
}

type AgentCredential struct {
	WorkspaceID  string
	ProjectID    string
	AgentID      string
	CredentialID string
	ExpiresAt    time.Time
	RevokedAt    *time.Time
	CreatedAt    time.Time
}

func hashAgentToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func validAgentScope(k AgentKey) bool {
	return k.WorkspaceID != "" && k.ProjectID != "" && k.AgentID != ""
}

func resolveExpiry(expiresAt time.Time) (time.Time, error) {
	if expiresAt.IsZero() {
		return time.Now().UTC().Add(defaultAgentCredentialTTL), nil
	}
	if !expiresAt.After(time.Now()) {
		return time.Time{}, ErrInvalid
	}
	return expiresAt.UTC(), nil
}

func (e *Engine) IssueAgentCredential(ctx context.Context, k AgentKey, credentialID string, expiresAt time.Time) (AgentCredential, string, error) {
	if !validAgentScope(k) {
		return AgentCredential{}, "", ErrInvalid
	}
	exp, err := resolveExpiry(expiresAt)
	if err != nil {
		return AgentCredential{}, "", err
	}
	if credentialID == "" {
		credentialID = rand.Text()
	}
	token := agentTokenPrefix + rand.Text() + rand.Text()
	cred := AgentCredential{
		WorkspaceID:  k.WorkspaceID,
		ProjectID:    k.ProjectID,
		AgentID:      k.AgentID,
		CredentialID: credentialID,
	}
	err = database.WithTx(ctx, e.DB, pgx.TxOptions{}, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `INSERT INTO scheduler_agent_credentials
 (workspace_id,project_id,agent_id,credential_id,token_hash,expires_at)
 SELECT $1,$2,$3,$4,$5,$6 FROM catalog_upstream_agents
 WHERE workspace_id=$1 AND project_id=$2 AND agent_id=$3
 RETURNING created_at,expires_at`,
			k.WorkspaceID, k.ProjectID, k.AgentID, credentialID, hashAgentToken(token), exp).Scan(&cred.CreatedAt, &cred.ExpiresAt)
		if err != nil {
			return err
		}
		return k.record(ctx, tx, credentialID, map[string]any{"expiresAt": cred.ExpiresAt.UTC()})
	})
	if err != nil {
		return AgentCredential{}, "", err
	}
	return cred, token, nil
}

// record names the credential, never its token.
func (k AgentKey) record(ctx context.Context, tx pgx.Tx, credentialID string, details map[string]any) error {
	details["agentId"] = k.AgentID
	return audit.Record(ctx, tx, audit.Change{WorkspaceID: k.WorkspaceID, ProjectID: k.ProjectID, Subject: credentialID, Details: details})
}

func (e *Engine) ListAgentCredentials(ctx context.Context, k AgentKey) ([]AgentCredential, error) {
	if !validAgentScope(k) {
		return nil, ErrInvalid
	}
	rows, err := e.DB.Query(ctx, `SELECT workspace_id,project_id,agent_id,credential_id,expires_at,revoked_at,created_at
 FROM scheduler_agent_credentials WHERE workspace_id=$1 AND project_id=$2 AND agent_id=$3
 ORDER BY created_at DESC,credential_id DESC`, k.WorkspaceID, k.ProjectID, k.AgentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AgentCredential
	for rows.Next() {
		var c AgentCredential
		if err := rows.Scan(&c.WorkspaceID, &c.ProjectID, &c.AgentID, &c.CredentialID, &c.ExpiresAt, &c.RevokedAt, &c.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (e *Engine) RotateAgentCredential(ctx context.Context, k AgentKey, oldCredentialID, newCredentialID string, expiresAt time.Time) (AgentCredential, string, error) {
	if !validAgentScope(k) || oldCredentialID == "" {
		return AgentCredential{}, "", ErrInvalid
	}
	exp, err := resolveExpiry(expiresAt)
	if err != nil {
		return AgentCredential{}, "", err
	}
	if newCredentialID == "" {
		newCredentialID = rand.Text()
	}
	if newCredentialID == oldCredentialID {
		return AgentCredential{}, "", ErrInvalid
	}
	token := agentTokenPrefix + rand.Text() + rand.Text()
	cred := AgentCredential{
		WorkspaceID:  k.WorkspaceID,
		ProjectID:    k.ProjectID,
		AgentID:      k.AgentID,
		CredentialID: newCredentialID,
	}
	err = database.WithTx(ctx, e.DB, pgx.TxOptions{}, func(tx pgx.Tx) error {
		var oldExp time.Time
		var revokedAt *time.Time
		if err := tx.QueryRow(ctx, `SELECT expires_at,revoked_at FROM scheduler_agent_credentials
 WHERE workspace_id=$1 AND project_id=$2 AND agent_id=$3 AND credential_id=$4 FOR UPDATE`,
			k.WorkspaceID, k.ProjectID, k.AgentID, oldCredentialID).Scan(&oldExp, &revokedAt); err != nil {
			return err
		}
		if revokedAt != nil || !oldExp.After(time.Now()) {
			return ErrConflict
		}
		if _, err := tx.Exec(ctx, `UPDATE scheduler_agent_credentials SET revoked_at=clock_timestamp()
 WHERE workspace_id=$1 AND project_id=$2 AND agent_id=$3 AND credential_id=$4 AND revoked_at IS NULL`,
			k.WorkspaceID, k.ProjectID, k.AgentID, oldCredentialID); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO scheduler_agent_credentials
 (workspace_id,project_id,agent_id,credential_id,token_hash,expires_at)
 VALUES ($1,$2,$3,$4,$5,$6) RETURNING created_at,expires_at`,
			k.WorkspaceID, k.ProjectID, k.AgentID, newCredentialID, hashAgentToken(token), exp).Scan(&cred.CreatedAt, &cred.ExpiresAt); err != nil {
			return err
		}
		return k.record(ctx, tx, newCredentialID, map[string]any{"expiresAt": cred.ExpiresAt.UTC(), "replacedCredentialId": oldCredentialID})
	})
	if err != nil {
		return AgentCredential{}, "", err
	}
	return cred, token, nil
}

func (e *Engine) RevokeAgentCredential(ctx context.Context, k AgentKey, credentialID string) error {
	if !validAgentScope(k) || credentialID == "" {
		return ErrInvalid
	}
	return database.WithTx(ctx, e.DB, pgx.TxOptions{}, func(tx pgx.Tx) error {
		var revokedAt *time.Time
		if err := tx.QueryRow(ctx, `SELECT revoked_at FROM scheduler_agent_credentials
 WHERE workspace_id=$1 AND project_id=$2 AND agent_id=$3 AND credential_id=$4 FOR UPDATE`,
			k.WorkspaceID, k.ProjectID, k.AgentID, credentialID).Scan(&revokedAt); err != nil {
			return err
		}
		if revokedAt != nil {
			return ErrConflict
		}
		_, err := tx.Exec(ctx, `UPDATE scheduler_agent_credentials SET revoked_at=clock_timestamp()
 WHERE workspace_id=$1 AND project_id=$2 AND agent_id=$3 AND credential_id=$4 AND revoked_at IS NULL`,
			k.WorkspaceID, k.ProjectID, k.AgentID, credentialID)
		if err != nil {
			return err
		}
		return k.record(ctx, tx, credentialID, map[string]any{})
	})
}

const authenticatedAgent = `SELECT a.workspace_id,a.project_id,a.agent_id,a.role
 FROM scheduler_agent_credentials c
 JOIN catalog_upstream_agents a USING(workspace_id,project_id,agent_id)
 JOIN identity_workspaces w USING(workspace_id)
 JOIN catalog_projects p USING(workspace_id,project_id)
 WHERE c.token_hash=$1 AND c.revoked_at IS NULL AND c.expires_at>clock_timestamp()
 AND a.enabled AND w.enabled AND p.enabled AND p.archived_at IS NULL`

func (e *Engine) AuthenticateAgent(ctx context.Context, token string) (AgentKey, error) {
	var a AgentKey
	if token == "" {
		return a, identity.ErrDenied
	}
	err := e.DB.QueryRow(ctx, authenticatedAgent,
		hashAgentToken(token)).Scan(&a.WorkspaceID, &a.ProjectID, &a.AgentID, &a.Role)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, identity.ErrDenied
	}
	if err == nil {
		a.credentialHash = hashAgentToken(token)
	}
	return a, err
}

// LockStopReporter rechecks the exact handshake credential and its scope.
// SHARE conflicts with revocation, rotation and scope changes until commit.
func (a AgentKey) LockStopReporter(ctx context.Context, tx pgx.Tx) error {
	if a.credentialHash == "" {
		return identity.ErrDenied
	}
	var current AgentKey
	err := tx.QueryRow(ctx, authenticatedAgent+` AND a.connection_mode='outbound'
 FOR SHARE OF c,a,w,p`, a.credentialHash).Scan(&current.WorkspaceID, &current.ProjectID, &current.AgentID, &current.Role)
	if err != nil {
		return err
	}
	current.credentialHash = a.credentialHash
	if current != a {
		return identity.ErrDenied
	}
	return nil
}

// CheckStopExpiry uses database time after any wait for the observation row.
func (a AgentKey) CheckStopExpiry(ctx context.Context, tx pgx.Tx) error {
	var live bool
	err := tx.QueryRow(ctx, `SELECT expires_at>clock_timestamp() FROM scheduler_agent_credentials WHERE token_hash=$1`, a.credentialHash).Scan(&live)
	if err != nil {
		return err
	}
	if !live {
		return identity.ErrDenied
	}
	return nil
}
