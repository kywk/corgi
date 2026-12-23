package governance

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/whippet/corgi/internal/platform/audit"
)

// Actor kinds follow AdminActor in the OpenAPI contract.
const (
	ActorHuman    = "human"
	ActorConsumer = "consumer"
	ActorSystem   = "system"
)

type Actor struct{ Kind, ID string }

// Recorder appends the changes one actor makes through one operation.
func Recorder(by Actor, operation string) audit.Recorder {
	return func(ctx context.Context, tx pgx.Tx, c audit.Change) error {
		action := operation
		if c.Action != "" {
			action = c.Action
		}
		var details json.RawMessage
		if c.Details != nil {
			var err error
			if details, err = json.Marshal(c.Details); err != nil {
				return err
			}
		}
		return AppendAuditTx(ctx, tx, AuditLog{
			AuditID: uuid.NewString(), WorkspaceID: c.WorkspaceID, ProjectID: c.ProjectID,
			ActorKind: by.Kind, Actor: by.ID, Action: action, Subject: c.Subject, Details: details,
		})
	}
}

func (s Store) AppendAudit(ctx context.Context, a AuditLog) error {
	return appendAudit(ctx, s.Pool, a)
}

func AppendAuditTx(ctx context.Context, tx pgx.Tx, a AuditLog) error { return appendAudit(ctx, tx, a) }

func appendAudit(ctx context.Context, db interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, a AuditLog) error {
	if !named(a.Actor) || !named(a.Action) || !named(a.AuditID) || strings.HasPrefix(a.Action, "publication.") || strings.HasPrefix(a.Action, "review.") {
		return ErrTransition
	}
	if a.ActorKind == "" {
		a.ActorKind = ActorHuman
	}
	_, err := db.Exec(ctx, `INSERT INTO governance_audit_logs(audit_id,workspace_id,project_id,actor_kind,actor,action,subject,details)
 VALUES($1,$2,nullif($3,''),$4,$5,$6,$7,$8)`, a.AuditID, a.WorkspaceID, a.ProjectID, a.ActorKind, a.Actor, a.Action, a.Subject, a.Details)
	return err
}

// AuditLogs returns only workspace-level entries when project is empty.
func (s Store) AuditLogs(ctx context.Context, w, project string, limit int) ([]AuditLog, error) {
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	// IS NOT DISTINCT FROM would hide project_id from the index.
	scope, args := "project_id IS NULL", []any{w, limit}
	if project != "" {
		scope, args = "project_id=$3", append(args, project)
	}
	rows, err := s.Pool.Query(ctx, `SELECT audit_id,workspace_id,coalesce(project_id,''),actor_kind,actor,action,subject,details,created_at FROM governance_audit_logs WHERE workspace_id=$1 AND `+scope+` ORDER BY created_at DESC,audit_id DESC LIMIT $2`, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[AuditLog])
}
