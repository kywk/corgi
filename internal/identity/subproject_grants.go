package identity

import (
	"context"

	"github.com/jackc/pgx/v5"
)

type ChildGrant struct {
	ID          string `json:"grantId"`
	WorkspaceID string `json:"sourceWorkspaceId"`
	ClientID    string `json:"accessClient"`
	ProjectID   string `json:"projectId"`
	Derived     bool   `json:"derived"`
	Independent bool   `json:"independent"`
	Denied      bool   `json:"denied"`
	Rename      bool   `json:"rename"`
	Archive     bool   `json:"archive"`
	Revision    int64  `json:"revision"`
}

type ParentClient struct {
	ClientID string `json:"accessClient"`
	Name     string `json:"name"`
	Create   bool   `json:"createSubproject"`
	Rate     int    `json:"rateLimit"`
	Revision int64  `json:"revision"`
}

func (s *Store) CanCreateChild(ctx context.Context, g ProjectGrant, fallback bool) (bool, error) {
	var allowed bool
	err := s.pool.QueryRow(ctx, childCreationSQL, g.WorkspaceID, g.ClientID, g.ProjectID, fallback).Scan(&allowed)
	return allowed, checked(err)
}

func (s *Store) ParentClients(ctx context.Context, q Scope, creators []string) ([]ParentClient, error) {
	rows, err := s.pool.Query(ctx, `SELECT client_id,name,coalesce(create_subproject,client_id=ANY($3::text[]),false),10,revision
 FROM identity_project_grants JOIN identity_access_clients USING(workspace_id,client_id)
 WHERE workspace_id=$1 AND project_id=$2 ORDER BY client_id`, q.WorkspaceID, q.ProjectID, creators)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ParentClient])
}

func SetChildCreator(ctx context.Context, tx pgx.Tx, g ProjectGrant, on bool) error {
	var revision int64
	return tx.QueryRow(ctx, `UPDATE identity_project_grants SET create_subproject=$4,revision=revision+1
 WHERE workspace_id=$1 AND client_id=$2 AND project_id=$3 RETURNING revision`, g.WorkspaceID, g.ClientID, g.ProjectID, on).Scan(&revision)
}

const childGrantColumns = `grant_id::text,workspace_id,client_id,project_id,derived,independent,denied,can_rename,can_archive,revision`

func (s *Store) ChildGrants(ctx context.Context, q Scope) ([]ChildGrant, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+childGrantColumns+" FROM identity_project_grants WHERE workspace_id=$1 AND project_id=$2 ORDER BY client_id", q.WorkspaceID, q.ProjectID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ChildGrant])
}

func WriteChildGrant(ctx context.Context, tx pgx.Tx, g ChildGrant, reason string) (ChildGrant, error) {
	args := []any{g.WorkspaceID, g.ProjectID, g.Independent, g.Denied, g.Rename, g.Archive, reason}
	query := `INSERT INTO identity_project_grants(workspace_id,project_id,independent,denied,can_rename,can_archive,change_reason,client_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8)`
	if g.ID != "" {
		query = `UPDATE identity_project_grants SET independent=$3,denied=$4,can_rename=$5,can_archive=$6,change_reason=$7,revision=revision+1
 WHERE workspace_id=$1 AND project_id=$2 AND grant_id::text=$8 AND revision=$9`
		args = append(args, g.ID, g.Revision)
	} else {
		args = append(args, g.ClientID)
	}
	rows, err := tx.Query(ctx, query+" RETURNING "+childGrantColumns, args...)
	if err != nil {
		return ChildGrant{}, err
	}
	return pgx.CollectOneRow(rows, pgx.RowToStructByPos[ChildGrant])
}

const childCreationSQL = `SELECT coalesce(create_subproject,$4) FROM identity_project_grants
 WHERE workspace_id=$1 AND client_id=$2 AND project_id=$3 AND NOT denied AND (derived OR independent)`

func LockChildCreator(ctx context.Context, tx pgx.Tx, g ProjectGrant, fallback bool) (bool, error) {
	var allowed bool
	err := tx.QueryRow(ctx, childCreationSQL+" FOR UPDATE", g.WorkspaceID, g.ClientID, g.ProjectID, fallback).Scan(&allowed)
	return allowed, err
}
