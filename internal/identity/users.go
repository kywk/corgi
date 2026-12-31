package identity

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/platform/audit"
	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/platform/explain"
)

// AdminUser signs in through the company directory when Directory is set.
type AdminUser struct {
	ID        string    `json:"id"`
	Login     string    `json:"login"`
	Enabled   bool      `json:"enabled"`
	Directory *string   `json:"directorySubject"`
	Created   time.Time `json:"createdAt"`
}

// UserUpdate keeps the fields that are nil. An empty Directory removes the link.
type UserUpdate struct {
	Actor, ID        string
	Login, Directory *string
	Enabled          *bool
}

// CreateAdmin adds a user who cannot sign in until it joins a workspace.
func (s *Store) CreateAdmin(ctx context.Context, u AdminUser) error {
	return database.WithTx(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error { return insertAdmin(ctx, tx, u) })
}

func insertAdmin(ctx context.Context, tx pgx.Tx, u AdminUser) error {
	if !validID(u.ID) || !validID(u.Login) {
		return ErrInvalid
	}
	_, err := tx.Exec(ctx, "INSERT INTO identity_admin_users(user_id,login,enabled) VALUES($1,$2,$3)", u.ID, u.Login, u.Enabled)
	return err
}

const userSelect = `SELECT u.user_id,u.login,u.enabled,
 (SELECT x.subject FROM identity_external_identities x WHERE x.user_id=u.user_id AND x.issuer=$1),u.created_at
 FROM identity_admin_users u`

// Users lists every administrator. Issuer is the directory in use, if any.
func (s *Store) Users(ctx context.Context, issuer string) ([]AdminUser, error) {
	rows, err := s.pool.Query(ctx, userSelect+" ORDER BY u.login", issuer)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanUser)
}

func scanUser(row pgx.CollectableRow) (AdminUser, error) {
	u, err := pgx.RowToStructByPos[AdminUser](row)
	u.Created = u.Created.UTC()
	return u, err
}

func readUser(ctx context.Context, tx pgx.Tx, issuer, id string) (AdminUser, error) {
	rows, err := tx.Query(ctx, userSelect+" WHERE u.user_id=$2", issuer, id)
	if err != nil {
		return AdminUser{}, err
	}
	return pgx.CollectExactlyOneRow(rows, scanUser)
}

// AddUser creates an administrator from the console.
func (s *Store) AddUser(ctx context.Context, issuer string, u AdminUser, actor string) (AdminUser, error) {
	u.Enabled = true
	return s.changeUser(ctx, issuer, UserUpdate{Actor: actor, ID: u.ID, Directory: u.Directory}, func(tx pgx.Tx) error {
		return insertAdmin(ctx, tx, u)
	})
}

// UpdateUser ends every session of a user it disables.
func (s *Store) UpdateUser(ctx context.Context, issuer string, q UserUpdate) (AdminUser, error) {
	if q.Actor == q.ID && q.Enabled != nil && !*q.Enabled {
		return AdminUser{}, explain.New(ErrProtected, explain.CannotDisableSelf, nil)
	}
	return s.changeUser(ctx, issuer, q, func(tx pgx.Tx) error {
		if err := lockSuperadmins(ctx, tx); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, "UPDATE identity_admin_users SET login=coalesce($2,login),enabled=coalesce($3,enabled) WHERE user_id=$1", q.ID, q.Login, q.Enabled)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return pgx.ErrNoRows
		}
		if q.Enabled == nil || *q.Enabled {
			return nil
		}
		if _, err = tx.Exec(ctx, "DELETE FROM identity_admin_sessions WHERE user_id=$1", q.ID); err != nil {
			return err
		}
		return requireSuperadminLeft(ctx, tx)
	})
}

func (s *Store) changeUser(ctx context.Context, issuer string, q UserUpdate, change func(pgx.Tx) error) (AdminUser, error) {
	var out AdminUser
	err := database.WithTx(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if err := change(tx); err != nil {
			return userConflict(err)
		}
		if err := q.linkDirectory(ctx, tx, issuer); err != nil {
			return userConflict(err)
		}
		var err error
		if out, err = readUser(ctx, tx, issuer, q.ID); err != nil {
			return err
		}
		return recordForActor(ctx, tx, q.Actor, audit.Change{Subject: q.ID, Details: map[string]any{
			"login": out.Login, "enabled": out.Enabled, "directorySubject": out.Directory}})
	})
	return out, err
}

func (q UserUpdate) linkDirectory(ctx context.Context, tx pgx.Tx, issuer string) error {
	if q.Directory == nil {
		return nil
	}
	if issuer == "" {
		return explain.New(ErrInvalid, explain.DirectoryNotConfigured, nil)
	}
	if _, err := tx.Exec(ctx, "DELETE FROM identity_external_identities WHERE user_id=$1 AND issuer=$2", q.ID, issuer); err != nil {
		return err
	}
	if *q.Directory == "" {
		return nil
	}
	if !validID(*q.Directory) {
		return ErrInvalid
	}
	_, err := tx.Exec(ctx, "INSERT INTO identity_external_identities(issuer,subject,user_id) VALUES($1,$2,$3)", issuer, *q.Directory, q.ID)
	return err
}

func userConflict(err error) error {
	var db interface{ SQLState() string }
	if errors.As(err, &db) && db.SQLState() == "23505" {
		return explain.New(err, explain.AccountIdentifierTaken, nil)
	}
	return err
}

// recordForActor files a platform-wide change under the workspaces that its
// actor oversees, because the audit log is always read by workspace.
func recordForActor(ctx context.Context, tx pgx.Tx, actor string, c audit.Change) error {
	return recordInWorkspaces(ctx, tx, "SELECT workspace_id FROM identity_workspace_members WHERE user_id=$1 AND role='superadmin' ORDER BY 1", actor, c)
}

// recordForMember files a login event under every workspace of the user.
func recordForMember(ctx context.Context, tx pgx.Tx, user string) error {
	return recordInWorkspaces(ctx, tx, "SELECT workspace_id FROM identity_workspace_members WHERE user_id=$1 ORDER BY 1", user, audit.Change{Subject: user})
}

func recordInWorkspaces(ctx context.Context, tx pgx.Tx, query, user string, c audit.Change) error {
	rows, err := tx.Query(ctx, query, user)
	if err != nil {
		return err
	}
	workspaces, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, id := range workspaces {
		c.WorkspaceID = id
		if err = audit.Record(ctx, tx, c); err != nil {
			return err
		}
	}
	return nil
}
