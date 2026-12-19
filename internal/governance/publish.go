package governance

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/whippet/corgi/internal/platform/database"
)

// Store receives authenticated administrator IDs from the authorization layer.
type Store struct{ Pool *pgxpool.Pool }

type Target struct {
	WorkspaceID, ProjectID, Alias string
	Revision                      int64
}

type DualReview struct {
	Target
	ReviewID, RequestedBy, ReviewedBy, Status string
}

type AuditLog struct {
	AuditID, WorkspaceID, ProjectID, Actor, Action, Subject string
	Details                                                 json.RawMessage
	CreatedAt                                               time.Time
}

type State string

const (
	Enabled  State = "enabled"
	Disabled State = "disabled"
	Retired  State = "retired"
)

var ErrReview = errors.New("review requires two distinct named administrators")
var ErrTransition = errors.New("invalid publication transition")

func named(id string) bool { return strings.TrimSpace(id) != "" && strings.TrimSpace(id) == id }

func (r DualReview) Decide(actor string, approve bool) (DualReview, error) {
	if !named(actor) || !named(r.RequestedBy) || actor == r.RequestedBy {
		return r, ErrReview
	}
	if r.Status != "pending" || r.ReviewedBy != "" {
		return r, ErrTransition
	}
	r.ReviewedBy = actor
	r.Status = "rejected"
	if approve {
		r.Status = "approved"
	}
	return r, nil
}

// Serialize reviews and lifecycle transitions on one target. Read retirement
// after acquiring the row lock so a concurrent commit is visible.
func (s Store) change(ctx context.Context, t Target, actor string, fn func(pgx.Tx, bool) error) error {
	if !named(actor) {
		return ErrReview
	}
	return database.WithTx(ctx, s.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		var enabled bool
		err := tx.QueryRow(ctx, `SELECT enabled FROM catalog_published_targets WHERE workspace_id=$1 AND project_id=$2 AND alias=$3 AND version=$4 FOR UPDATE`, t.WorkspaceID, t.ProjectID, t.Alias, t.Revision).Scan(&enabled)
		if err != nil {
			return err
		}
		var retired, admin bool
		err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM governance_audit_logs WHERE workspace_id=$1 AND project_id=$2 AND subject=$3 AND action='publication.retired'),
 EXISTS(SELECT FROM identity_admin_users WHERE user_id=$4 AND enabled AND btrim(login)<>'')`, t.WorkspaceID, t.ProjectID, t.Alias, actor).Scan(&retired, &admin)
		if err != nil {
			return err
		}
		if retired {
			return ErrTransition
		}
		if !admin {
			return ErrReview
		}
		return fn(tx, enabled)
	})
}

func (s Store) Submit(ctx context.Context, t Target, id, actor string) error {
	if !named(id) {
		return ErrReview
	}
	return s.change(ctx, t, actor, func(tx pgx.Tx, _ bool) error {
		tag, err := tx.Exec(ctx, `INSERT INTO governance_publish_reviews(workspace_id,project_id,alias,revision,review_id,requested_by)
 SELECT $1,$2,$3,$4,$5,$6 WHERE NOT EXISTS(SELECT FROM governance_publish_reviews WHERE workspace_id=$1 AND project_id=$2 AND alias=$3 AND revision=$4 AND status IN ('pending','approved'))`, t.WorkspaceID, t.ProjectID, t.Alias, t.Revision, id, actor)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrTransition
		}
		return record(ctx, tx, t, actor, "review.submitted", id)
	})
}

func (s Store) Review(ctx context.Context, t Target, id, actor string, approve bool) error {
	return s.change(ctx, t, actor, func(tx pgx.Tx, _ bool) error {
		r := DualReview{Target: t, ReviewID: id}
		err := tx.QueryRow(ctx, `SELECT requested_by,status FROM governance_publish_reviews WHERE workspace_id=$1 AND project_id=$2 AND alias=$3 AND revision=$4 AND review_id=$5 FOR UPDATE`, t.WorkspaceID, t.ProjectID, t.Alias, t.Revision, id).Scan(&r.RequestedBy, &r.Status)
		if err != nil {
			return err
		}
		r, err = r.Decide(actor, approve)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "UPDATE governance_publish_reviews SET status=$2,reviewed_by=$3,reviewed_at=now() WHERE review_id=$1", id, r.Status, actor)
		if err != nil {
			return err
		}
		return record(ctx, tx, t, actor, "review."+r.Status, id)
	})
}

func (s Store) Transition(ctx context.Context, t Target, actor string, next State) error {
	return s.change(ctx, t, actor, func(tx pgx.Tx, on bool) error {
		switch next {
		case Enabled:
			var approved bool
			err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM governance_publish_reviews WHERE workspace_id=$1 AND project_id=$2 AND alias=$3 AND revision=$4 AND status='approved')`, t.WorkspaceID, t.ProjectID, t.Alias, t.Revision).Scan(&approved)
			if err != nil {
				return err
			}
			if on || !approved {
				return ErrTransition
			}
		case Disabled:
			if !on {
				return ErrTransition
			}
		case Retired:
		default:
			return ErrTransition
		}
		_, err := tx.Exec(ctx, "UPDATE catalog_published_targets SET enabled=$4 WHERE workspace_id=$1 AND project_id=$2 AND alias=$3", t.WorkspaceID, t.ProjectID, t.Alias, next == Enabled)
		if err != nil {
			return err
		}
		return record(ctx, tx, t, actor, "publication."+string(next), "")
	})
}

func record(ctx context.Context, tx pgx.Tx, t Target, actor, action, id string) error {
	_, err := tx.Exec(ctx, `INSERT INTO governance_audit_logs(audit_id,workspace_id,project_id,actor,action,subject,details)
 VALUES(gen_random_uuid()::text,$1,$2,$3,$4,$5,jsonb_build_object('revision',$6::bigint,'reviewId',$7::text))`, t.WorkspaceID, t.ProjectID, actor, action, t.Alias, t.Revision, id)
	return err
}

func (s Store) AppendAudit(ctx context.Context, a AuditLog) error {
	if !named(a.Actor) || !named(a.Action) || !named(a.AuditID) || strings.HasPrefix(a.Action, "publication.") || strings.HasPrefix(a.Action, "review.") {
		return ErrTransition
	}
	_, err := s.Pool.Exec(ctx, `INSERT INTO governance_audit_logs(audit_id,workspace_id,project_id,actor,action,subject,details) VALUES($1,$2,nullif($3,''),$4,$5,$6,$7)`, a.AuditID, a.WorkspaceID, a.ProjectID, a.Actor, a.Action, a.Subject, a.Details)
	return err
}

// AuditLogs returns only workspace-level entries when project is empty.
func (s Store) AuditLogs(ctx context.Context, w, project string, limit int) ([]AuditLog, error) {
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	rows, err := s.Pool.Query(ctx, `SELECT audit_id,workspace_id,coalesce(project_id,''),actor,action,subject,details,created_at FROM governance_audit_logs WHERE workspace_id=$1 AND project_id IS NOT DISTINCT FROM nullif($2,'') ORDER BY created_at DESC,audit_id DESC LIMIT $3`, w, project, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[AuditLog])
}
