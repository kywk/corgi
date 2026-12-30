package identity

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/platform/audit"
	"github.com/whippet/corgi/internal/platform/database"
)

var ErrAccessRevision = errors.New("stale access revision")

type AdminGrant struct {
	ProjectID        string   `json:"projectId"`
	Enabled          bool     `json:"enabled"`
	Actions          []string `json:"actions"`
	Targets          []string `json:"targets"`
	CreateSubproject bool     `json:"createSubproject"`
}

// AllTargets reports whether the grant covers every alias in its project. A "*"
// listed with other aliases is not a wildcard.
func (g *AdminGrant) AllTargets() bool {
	return len(g.Targets) == 0 || len(g.Targets) == 1 && g.Targets[0] == "*"
}

type AdminClient struct {
	ID      string       `json:"accessClient"`
	Name    string       `json:"name"`
	Enabled bool         `json:"enabled"`
	Grants  []AdminGrant `json:"grants"`
}

type AccessList[T any] struct {
	Items    []T   `json:"items"`
	Revision int64 `json:"revision"`
}

// The C collation keeps the per-grant pattern check cheap.
const grantProjection = `coalesce(jsonb_agg(coalesce(g.policy,jsonb_build_object(
 'projectId',g.project_id,'enabled',true,'actions',array['discover','invoke','read','resume','cancel'],
 'targets','[]'::jsonb,'createSubproject',false)) ORDER BY g.project_id COLLATE "C")
 FILTER (WHERE g.project_id COLLATE "C" ~ '^prj_[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'),'[]')`

func (s *Store) AdminClients(ctx context.Context, w string) (AccessList[AdminClient], error) {
	var out AccessList[AdminClient]
	err := s.pool.QueryRow(ctx, `SELECT client_revision,coalesce((SELECT jsonb_agg(x ORDER BY x."accessClient") FROM (
 SELECT c.client_id AS "accessClient",c.name,c.enabled,`+grantProjection+` AS grants
 FROM identity_access_clients c LEFT JOIN identity_project_grants g USING(workspace_id,client_id)
 WHERE c.workspace_id=$1 AND c.client_id ~ '^ac_[A-Za-z0-9_-]{1,125}$'
 GROUP BY c.workspace_id,c.client_id) x),'[]') FROM identity_workspaces WHERE workspace_id=$1`, w).Scan(&out.Revision, &out.Items)
	return out, checked(err)
}

func (s *Store) PutAdminClient(ctx context.Context, w string, c AdminClient, rev int64) error {
	return database.WithTx(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE identity_workspaces SET client_revision=client_revision+1
 WHERE workspace_id=$1 AND client_revision=$2`, w, rev)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrAccessRevision
		}
		if err = saveClient(ctx, tx, w, c); err != nil {
			return err
		}
		return audit.Record(ctx, tx, audit.Change{WorkspaceID: w, Subject: c.ID,
			Details: map[string]any{"name": c.Name, "enabled": c.Enabled, "grants": c.Grants}})
	})
}

func saveClient(ctx context.Context, tx pgx.Tx, w string, c AdminClient) error {
	data, err := json.Marshal(c.Grants)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO identity_access_clients(workspace_id,client_id,name,enabled) VALUES($1,$2,$3,$4)
 ON CONFLICT(workspace_id,client_id) DO UPDATE SET name=excluded.name,enabled=excluded.enabled`, w, c.ID, c.Name, c.Enabled)
	if err != nil {
		return err
	}
	ids := make([]string, 0, len(c.Grants))
	for _, g := range c.Grants {
		if g.Enabled {
			ids = append(ids, g.ProjectID)
		}
	}
	_, err = tx.Exec(ctx, `DELETE FROM identity_api_key_projects WHERE workspace_id=$1 AND client_id=$2 AND NOT(project_id=ANY($3::text[]))`, w, c.ID, ids)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `DELETE FROM identity_project_grants WHERE workspace_id=$1 AND client_id=$2 AND NOT EXISTS
 (SELECT FROM jsonb_array_elements($3::jsonb) x WHERE x->>'projectId'=project_id)`, w, c.ID, string(data))
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO identity_project_grants(workspace_id,client_id,project_id,policy)
 SELECT $1,$2,x->>'projectId',x FROM jsonb_array_elements($3::jsonb) x
 ON CONFLICT(workspace_id,client_id,project_id) DO UPDATE SET policy=excluded.policy`, w, c.ID, string(data))
	return err
}

func (s *Store) RevokeClientKeys(ctx context.Context, c ClientRef, reason string) error {
	return database.WithTx(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE identity_workspaces SET key_revision=key_revision+1 WHERE workspace_id=$1`, c.WorkspaceID)
		if err != nil {
			return err
		}
		var ok bool
		err = tx.QueryRow(ctx, `SELECT true FROM identity_access_clients WHERE workspace_id=$1 AND client_id=$2 FOR UPDATE`, c.WorkspaceID, c.ClientID).Scan(&ok)
		if err != nil {
			return checked(err)
		}
		tag, err := tx.Exec(ctx, `UPDATE identity_api_keys SET revoked_at=now() WHERE workspace_id=$1 AND client_id=$2 AND revoked_at IS NULL`, c.WorkspaceID, c.ClientID)
		if err != nil {
			return err
		}
		return audit.Record(ctx, tx, audit.Change{WorkspaceID: c.WorkspaceID, Subject: c.ClientID,
			Details: map[string]any{"revokedKeys": tag.RowsAffected(), "reason": reason}})
	})
}

type AdminKey struct {
	WorkspaceID string       `json:"workspaceId"`
	ID          string       `json:"id"`
	Client      string       `json:"accessClient,omitempty"`
	Name        string       `json:"name"`
	Created     time.Time    `json:"createdAt"`
	Expires     *time.Time   `json:"expiresAt"`
	Revoked     *time.Time   `json:"revokedAt"`
	LastUsed    *time.Time   `json:"lastUsedAt"`
	Lineage     string       `json:"lineageId"`
	Previous    *string      `json:"supersedesKeyId"`
	RevokeAfter *time.Time   `json:"revokeAfter"`
	Environment string       `json:"environment"`
	Owner       string       `json:"owner"`
	Team        string       `json:"owningTeam"`
	Description *string      `json:"description"`
	Status      string       `json:"status"`
	Suspension  *string      `json:"suspendedReason"`
	Rate        int          `json:"rateLimitRps"`
	Concurrency int          `json:"maxConcurrency"`
	Revision    int64        `json:"revision"`
	Grants      []AdminGrant `json:"grants"`
	Mask        string       `json:"maskedKey"`
}

const keySelect = `SELECT k.workspace_id,k.key_id,k.client_id,coalesce(k.key_name,k.key_id),k.created_at,
 k.expires_at,k.revoked_at,k.last_used_at,coalesce(k.lineage_id,k.key_id),k.supersedes_key_id,k.revoke_after,
 k.environment,coalesce(k.owner_id,'unassigned'),coalesce(k.owning_team,'unassigned'),k.description,
 CASE WHEN k.revoked_at IS NOT NULL OR k.revoke_after<=now() THEN 'revoked'
 WHEN k.expires_at<=now() THEN 'expired' WHEN k.suspended_reason IS NOT NULL THEN 'suspended' ELSE 'active' END,
 k.suspended_reason,coalesce(k.rate_limit_rps,0),coalesce(k.max_concurrency,0),w.key_revision,
 (SELECT ` + grantProjection + ` FROM identity_api_key_projects g WHERE g.workspace_id=k.workspace_id AND g.client_id=k.client_id AND g.key_id=k.key_id),
 coalesce(k.masked_key,'corgi_live_…000000')
 FROM identity_api_keys k JOIN identity_workspaces w USING(workspace_id)
 WHERE k.workspace_id=$1 AND k.revoke_after IS NULL
 AND NOT EXISTS(SELECT FROM identity_api_keys n WHERE n.workspace_id=k.workspace_id AND n.supersedes_key_id=k.key_id)`

func (s *Store) AdminKeys(ctx context.Context, w string) (AccessList[AdminKey], error) {
	var out AccessList[AdminKey]
	err := database.WithTx(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, "SELECT key_revision FROM identity_workspaces WHERE workspace_id=$1", w).Scan(&out.Revision); err != nil {
			return checked(err)
		}
		rows, err := tx.Query(ctx, keySelect+" ORDER BY k.key_id", w)
		if err != nil {
			return err
		}
		out.Items, err = pgx.CollectRows(rows, pgx.RowToStructByPos[AdminKey])
		return err
	})
	return out, err
}

type keyReader interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

func readAdminKey(ctx context.Context, db keyReader, w, line string) (AdminKey, error) {
	rows, err := db.Query(ctx, keySelect+" AND coalesce(k.lineage_id,k.key_id)=$2", w, line)
	if err != nil {
		return AdminKey{}, err
	}
	k, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[AdminKey])
	return k, checked(err)
}
func (s *Store) AdminKey(ctx context.Context, w, line string) (AdminKey, error) {
	return readAdminKey(ctx, s.pool, w, line)
}

type KeyChange struct {
	Workspace, Lineage, Actor string
	Revision                  int64
	Action                    string
	Reason                    string
	OverlapDays               int
	ReplaceGrants             bool
	Apply                     func(*AdminKey) error
}

func (q KeyChange) advance(ctx context.Context, tx pgx.Tx) error {
	tag, err := tx.Exec(ctx, `UPDATE identity_workspaces SET key_revision=key_revision+1 WHERE workspace_id=$1 AND key_revision=$2`, q.Workspace, q.Revision)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrAccessRevision
	}
	return err
}

func (s *Store) ChangeKey(ctx context.Context, q KeyChange) (AdminKey, string, error) {
	var k AdminKey
	var token string
	err := database.WithTx(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if err := q.advance(ctx, tx); err != nil {
			return err
		}
		var err error
		k = AdminKey{WorkspaceID: q.Workspace, Lineage: "key_" + rand.Text()}
		if q.Action != "issue" {
			k, err = readAdminKey(ctx, tx, q.Workspace, q.Lineage)
			if err != nil {
				return err
			}
		}
		if err = q.Apply(&k); err != nil {
			return err
		}
		if err = q.transition(&k); err != nil {
			return err
		}
		if err = k.ensureClient(ctx, tx); err != nil {
			return err
		}
		token, err = q.persist(ctx, tx, &k)
		if err != nil {
			return err
		}
		k, err = readAdminKey(ctx, tx, k.WorkspaceID, k.Lineage)
		if err != nil {
			return err
		}
		return audit.Record(ctx, tx, q.change(k))
	})
	if err != nil {
		return AdminKey{}, "", err
	}
	return k, token, nil
}

// change never includes the token, which is returned to the caller only once.
func (q KeyChange) change(k AdminKey) audit.Change {
	details := map[string]any{
		"keyId": k.ID, "accessClient": k.Client, "name": k.Name, "status": k.Status, "environment": k.Environment,
		"owner": k.Owner, "owningTeam": k.Team, "expiresAt": k.Expires, "rateLimitRps": k.Rate, "maxConcurrency": k.Concurrency,
		"grants": k.Grants,
	}
	if q.Reason != "" {
		details["reason"] = q.Reason
	}
	if q.Action == "rotate" {
		details["overlapDays"] = q.OverlapDays
	}
	return audit.Change{WorkspaceID: k.WorkspaceID, Subject: k.Lineage, Details: details}
}

func (k *AdminKey) ensureClient(ctx context.Context, tx pgx.Tx) error {
	if k.Client != "" {
		return nil
	}
	if _, err := tx.Exec(ctx, "UPDATE identity_workspaces SET client_revision=client_revision+1 WHERE workspace_id=$1", k.WorkspaceID); err != nil {
		return err
	}
	k.Client = "ac_" + rand.Text()
	return saveClient(ctx, tx, k.WorkspaceID, AdminClient{k.Client, k.ID, true, k.Grants})
}

// requiredStatus names the status a key must have before each action.
var requiredStatus = map[string]string{"rotate": "active", "suspend": "active", "resume": "suspended"}

func (q KeyChange) transition(k *AdminKey) error {
	if k.Status == "revoked" {
		return ErrDenied
	}
	if required := requiredStatus[q.Action]; required != "" && k.Status != required {
		return ErrInvalid
	}
	switch q.Action {
	case "issue":
		k.ID = k.Lineage
	case "rotate":
		if q.OverlapDays < 0 || q.OverlapDays > 36500 {
			return ErrInvalid
		}
		old := k.ID
		k.Previous = &old
		k.ID = "key_" + rand.Text()
	case "suspend":
		k.Suspension = &q.Reason
	case "resume":
		k.Suspension = nil
	case "claim":
		k.Owner = q.Actor
	case "revoke":
		now := time.Now()
		k.Revoked = &now
	case "update":
	default:
		return ErrInvalid
	}
	if q.issues() && k.expired() {
		return ErrInvalid
	}
	return nil
}

// issues reports whether the action hands out a new token.
func (q KeyChange) issues() bool { return q.Action == "issue" || q.Action == "rotate" }

func (k *AdminKey) expired() bool { return k.Expires != nil && !k.Expires.After(time.Now()) }

func (q KeyChange) persist(ctx context.Context, tx pgx.Tx, k *AdminKey) (string, error) {
	var ok bool
	err := tx.QueryRow(ctx, `SELECT true FROM identity_access_clients WHERE workspace_id=$1 AND client_id=$2 FOR UPDATE`, k.WorkspaceID, k.Client).Scan(&ok)
	if err != nil {
		return "", checked(err)
	}
	if q.Action == "rotate" {
		_, err = tx.Exec(ctx, `UPDATE identity_api_keys SET revoke_after=now()+make_interval(days=>$3),
 revoked_at=CASE WHEN $3=0 THEN now() END WHERE workspace_id=$1 AND key_id=$2 AND revoked_at IS NULL`, k.WorkspaceID, *k.Previous, q.OverlapDays)
		if err != nil {
			return "", err
		}
	}
	token := ""
	if q.Action == "rotate" || q.Action == "issue" {
		token, err = k.issue(ctx, tx)
		if err != nil {
			return "", err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE identity_api_keys SET suspended_reason=$3,revoked_at=$4,
 key_name=$5,owner_id=$6,owning_team=$7,description=$8,rate_limit_rps=nullif($9,0),max_concurrency=nullif($10,0),environment=$11
 WHERE workspace_id=$1 AND coalesce(lineage_id,key_id)=$2 AND revoked_at IS NULL`,
		k.WorkspaceID, k.Lineage, k.Suspension, k.Revoked, k.Name, k.Owner, k.Team, k.Description, k.Rate, k.Concurrency, k.Environment)
	if err != nil {
		return "", err
	}
	if q.Action == "issue" || q.Action == "rotate" || q.ReplaceGrants {
		err = k.saveGrants(ctx, tx)
	}
	return token, err
}

func (k *AdminKey) issue(ctx context.Context, tx pgx.Tx) (string, error) {
	token := newToken(k.Environment == "prod")
	_, err := tx.Exec(ctx, `INSERT INTO identity_api_keys(workspace_id,client_id,key_id,key_hash,expires_at,lineage_id,supersedes_key_id,masked_key)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, k.WorkspaceID, k.Client, k.ID, digest(token.value), k.Expires, k.Lineage, k.Previous, token.mask)
	return token.value, err
}

func (k *AdminKey) saveGrants(ctx context.Context, tx pgx.Tx) error {
	data, err := json.Marshal(k.Grants)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `DELETE FROM identity_api_key_projects a USING identity_api_keys k
 WHERE a.workspace_id=$1 AND k.workspace_id=a.workspace_id AND a.key_id=k.key_id
 AND coalesce(k.lineage_id,k.key_id)=$2 AND k.revoked_at IS NULL
 AND (k.revoke_after IS NULL OR NOT EXISTS (SELECT FROM jsonb_array_elements($3::jsonb) x WHERE x->>'projectId'=a.project_id))`, k.WorkspaceID, k.Lineage, string(data))
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE identity_api_key_projects a SET policy=x FROM identity_api_keys k,jsonb_array_elements($3::jsonb) x
WHERE a.workspace_id=$1 AND a.workspace_id=k.workspace_id AND a.key_id=k.key_id AND coalesce(k.lineage_id,k.key_id)=$2
 AND k.revoke_after IS NOT NULL AND k.revoked_at IS NULL AND a.project_id=x->>'projectId'`, k.WorkspaceID, k.Lineage, string(data))
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO identity_api_key_projects(workspace_id,client_id,key_id,project_id,policy)
 SELECT $1,$2,$3,g.project_id,x FROM jsonb_array_elements($4::jsonb) x JOIN identity_project_grants g
 ON g.workspace_id=$1 AND g.client_id=$2 AND g.project_id=x->>'projectId'
 WHERE coalesce((g.policy->>'enabled')::boolean,true)`, k.WorkspaceID, k.Client, k.ID, string(data))
	if err == nil && tag.RowsAffected() != int64(len(k.Grants)) {
		return ErrDenied
	}
	return err
}

// Allows intersects client and key grants. A nil policy denotes a project-only grant.
func (k APIKey) Allows(action, alias string) bool {
	for _, g := range k.Policies {
		if g == nil {
			continue
		}
		if !g.Enabled || !slices.Contains(g.Actions, action) {
			return false
		}
		if alias != "" && !g.AllTargets() && !slices.Contains(g.Targets, alias) {
			return false
		}
	}
	return true
}
