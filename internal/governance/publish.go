package governance

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/whippet/corgi/internal/platform/database"
)

// Store receives authenticated administrator IDs from the authorization layer.
type Store struct{ Pool *pgxpool.Pool }

const (
	ActionPublish = "publish"
	ActionEnable  = "enable"
	ActionDisable = "disable"
)

type Target struct {
	WorkspaceID, ProjectID, Alias string
	Revision                      int64
}

type DualReview struct {
	Target
	ReviewID, Action, RequestedBy, ReviewedBy, Status string
	RequestedAt                                       time.Time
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

func validAction(action string) bool {
	return action == ActionPublish || action == ActionEnable || action == ActionDisable
}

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

// serving is the revision a target points at and whether consumers reach it.
type serving struct {
	Revision int64
	Enabled  bool
}

// accepts reports whether an action still applies. Publishing may move a
// target forward to a newer revision, enabled or not. The other actions only
// concern the revision the target already points at.
func (s serving) accepts(action string, revision int64) bool {
	switch action {
	case ActionPublish:
		return revision > s.Revision || revision == s.Revision && !s.Enabled
	case ActionEnable:
		return revision == s.Revision && !s.Enabled
	case ActionDisable:
		return revision == s.Revision && s.Enabled
	}
	return false
}

// Serialize reviews and lifecycle transitions on one target. Read retirement
// after acquiring the row lock so a concurrent commit is visible.
func (s Store) change(ctx context.Context, t Target, actor string, fn func(pgx.Tx, serving) error) error {
	if !named(actor) {
		return ErrReview
	}
	return database.WithTx(ctx, s.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		var now serving
		err := tx.QueryRow(ctx, `SELECT version,enabled FROM catalog_published_targets WHERE workspace_id=$1 AND project_id=$2 AND alias=$3 FOR UPDATE`, t.WorkspaceID, t.ProjectID, t.Alias).Scan(&now.Revision, &now.Enabled)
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
		return fn(tx, now)
	})
}

func (s Store) Submit(ctx context.Context, t Target, id, actor string) error {
	return s.SubmitAction(ctx, t, Submission{ID: id, Actor: actor, Action: ActionPublish})
}

// Submission is one review request. Reason is shown to the second reviewer.
type Submission struct{ ID, Actor, Action, Reason string }

// Decision is the second person's answer to a pending review.
type Decision struct {
	ID, Actor, Reason string
	Approve           bool
}

func (s Store) SubmitAction(ctx context.Context, t Target, in Submission) error {
	action := in.Action
	if action == "" {
		action = ActionPublish
	}
	if !validAction(action) {
		return ErrTransition
	}
	if !named(in.ID) {
		return ErrReview
	}
	return s.change(ctx, t, in.Actor, func(tx pgx.Tx, now serving) error {
		if !now.accepts(action, t.Revision) {
			return ErrTransition
		}
		tag, err := tx.Exec(ctx, `INSERT INTO governance_publish_reviews(workspace_id,project_id,alias,revision,action,review_id,requested_by,reason)
 SELECT $1,$2,$3,$4,$5,$6,$7,$8 WHERE EXISTS(
  SELECT FROM catalog_publication_versions WHERE workspace_id=$1 AND project_id=$2 AND alias=$3 AND revision=$4)
 AND NOT EXISTS(
  SELECT FROM governance_publish_reviews WHERE workspace_id=$1 AND project_id=$2 AND alias=$3 AND revision=$4
  AND (status='pending' OR ($5='publish' AND action='publish' AND status='approved')))`,
			t.WorkspaceID, t.ProjectID, t.Alias, t.Revision, action, in.ID, in.Actor, in.Reason)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrTransition
		}
		return record(ctx, tx, t, in.Actor, "review.submitted", in.ID)
	})
}

// Review records the decision. Approving a publication points the target at the
// reviewed revision in the same transaction. A request that no longer applies
// can still be rejected, so it never stays pending.
func (s Store) Review(ctx context.Context, t Target, in Decision) error {
	id, actor := in.ID, in.Actor
	return s.change(ctx, t, actor, func(tx pgx.Tx, now serving) error {
		r := DualReview{Target: t, ReviewID: id}
		err := tx.QueryRow(ctx, `SELECT requested_by,status,action FROM governance_publish_reviews
 WHERE workspace_id=$1 AND project_id=$2 AND alias=$3 AND revision=$4 AND review_id=$5 FOR UPDATE`,
			t.WorkspaceID, t.ProjectID, t.Alias, t.Revision, id).Scan(&r.RequestedBy, &r.Status, &r.Action)
		if err != nil {
			return err
		}
		r, err = r.Decide(actor, in.Approve)
		if err != nil {
			return err
		}
		if in.Approve && !now.accepts(r.Action, t.Revision) {
			return ErrTransition
		}
		if _, err = tx.Exec(ctx, "UPDATE governance_publish_reviews SET status=$2,reviewed_by=$3,decision_reason=$4,reviewed_at=now() WHERE review_id=$1", id, r.Status, actor, in.Reason); err != nil {
			return err
		}
		if err = record(ctx, tx, t, actor, "review."+r.Status, id); err != nil {
			return err
		}
		if !in.Approve {
			return nil
		}
		nextEnabled := r.Action != ActionDisable
		if _, err = tx.Exec(ctx, "UPDATE catalog_published_targets SET enabled=$4,version=$5 WHERE workspace_id=$1 AND project_id=$2 AND alias=$3", t.WorkspaceID, t.ProjectID, t.Alias, nextEnabled, t.Revision); err != nil {
			return err
		}
		pubAction := "publication.enabled"
		if !nextEnabled {
			pubAction = "publication.disabled"
		}
		return record(ctx, tx, t, actor, pubAction, id)
	})
}

func (s Store) Transition(ctx context.Context, t Target, actor string, next State) error {
	return s.change(ctx, t, actor, func(tx pgx.Tx, now serving) error {
		if now.Revision != t.Revision {
			return pgx.ErrNoRows
		}
		switch next {
		case Enabled:
			var approved bool
			err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM governance_publish_reviews WHERE workspace_id=$1 AND project_id=$2 AND alias=$3 AND revision=$4 AND status='approved')`, t.WorkspaceID, t.ProjectID, t.Alias, t.Revision).Scan(&approved)
			if err != nil {
				return err
			}
			if !approved {
				return ErrTransition
			}
			if now.Enabled {
				return nil
			}
		case Disabled:
			if !now.Enabled {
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
	return appendAudit(ctx, s.Pool, a)
}
func AppendAuditTx(ctx context.Context, tx pgx.Tx, a AuditLog) error { return appendAudit(ctx, tx, a) }
func appendAudit(ctx context.Context, db interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, a AuditLog) error {
	if !named(a.Actor) || !named(a.Action) || !named(a.AuditID) || strings.HasPrefix(a.Action, "publication.") || strings.HasPrefix(a.Action, "review.") {
		return ErrTransition
	}
	_, err := db.Exec(ctx, `INSERT INTO governance_audit_logs(audit_id,workspace_id,project_id,actor,action,subject,details) VALUES($1,$2,nullif($3,''),$4,$5,$6,$7)`, a.AuditID, a.WorkspaceID, a.ProjectID, a.Actor, a.Action, a.Subject, a.Details)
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
	rows, err := s.Pool.Query(ctx, `SELECT audit_id,workspace_id,coalesce(project_id,''),actor,action,subject,details,created_at FROM governance_audit_logs WHERE workspace_id=$1 AND `+scope+` ORDER BY created_at DESC,audit_id DESC LIMIT $2`, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[AuditLog])
}
