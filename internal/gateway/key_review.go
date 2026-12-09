package gateway

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"slices"
	"time"

	"github.com/lib/pq"
)

const (
	keyReviewReminderDays = 14
	keyReviewOverdue      = "review_overdue"
	keyReviewRevoked      = "review_revoked"
)

type keyReview struct {
	ID         string     `json:"id"`
	ProjectID  string     `json:"project_id"`
	LineageID  string     `json:"lineage_id"`
	DueAt      time.Time  `json:"due_at"`
	Status     string     `json:"status"`
	AttestedBy *string    `json:"attested_by"`
	AttestedAt *time.Time `json:"attested_at"`
	Outcome    *string    `json:"outcome"`
	Note       *string    `json:"note"`

	workspaceIDs []string
}

type keyReviewAttestation struct {
	Outcome string `json:"outcome"`
	Note    string `json:"note"`
}

func (g *Gateway) keyReviewRoutes() {
	g.route("GET /v1/admin/key-reviews", adminAuditRead, "", listKeyReviews,
		workbenchWorkspaceRoute(workbenchAuditRead, RoleAuditor, workbenchKeyReview))
	g.route("POST /v1/admin/projects/{project_id}/key-reviews/{review_id}/attest", adminSession, auditKeyReview, attestKeyReview,
		workbenchWorkspaceRoute(workbenchKeyReview, RoleProjectAdmin))
}

// Rotation preserves the original allowlist. The root remains available for
// authorization and audit even after all members of the lineage are revoked.
const keyReviewRoot = ` FROM gateway_key_reviews r JOIN gateway_keys root
	ON root.id=r.lineage_id AND root.project_id=r.project_id`
const keyReviewStatus = `CASE WHEN r.attested_at IS NOT NULL THEN 'done' WHEN r.due_at<=$1 THEN 'overdue' ELSE 'due' END`
const keyReviewFields = `r.id,r.project_id,r.lineage_id,r.due_at,` + keyReviewStatus + `,
	r.attested_by,r.attested_at,r.outcome,r.note,root.workspace_ids`

// A paused key is still eligible for review and can be explicitly revoked.
const reviewLiveKey = `k.role='project' AND k.revoked_at IS NULL AND (k.expires_at IS NULL OR k.expires_at>$1)`
const reviewLineageKey = `k.project_id=r.project_id AND COALESCE(k.lineage_id,k.id)=r.lineage_id`
const reviewLiveLineage = `EXISTS (SELECT 1 FROM gateway_keys k WHERE ` + reviewLiveKey + ` AND ` + reviewLineageKey + `)`

func scanKeyReview(row scanner) (keyReview, error) {
	var review keyReview
	err := row.Scan(&review.ID, &review.ProjectID, &review.LineageID, &review.DueAt, &review.Status,
		&review.AttestedBy, &review.AttestedAt, &review.Outcome, &review.Note, pq.Array(&review.workspaceIDs))
	asUTC(&review.DueAt)
	asUTC(review.AttestedAt)
	return review, missing(err)
}

// Access to a lineage requires coverage of every workspace in its allowlist.
func keyReviewScopeFilter(grants []Grant, args *[]any) string {
	var projects, workspaces []string
	for _, grant := range grants {
		if grant.Scope == (Scope{}) {
			return "TRUE"
		}
		projects = append(projects, grant.Scope.ProjectID)
		workspaces = append(workspaces, grant.Scope.WorkspaceID)
	}
	*args = append(*args, pq.Array(projects), pq.Array(workspaces))
	return fmt.Sprintf(`NOT EXISTS (
		SELECT 1 FROM unnest(CASE WHEN cardinality(root.workspace_ids)=0 THEN ARRAY[''] ELSE root.workspace_ids END) target(id)
		WHERE NOT EXISTS (SELECT 1 FROM unnest($%d::text[],$%d::text[]) allowed(project_id,workspace_id)
			WHERE allowed.project_id=r.project_id AND (allowed.workspace_id='' OR allowed.workspace_id=target.id))
	)`, len(*args)-1, len(*args))
}

func listKeyReviews(op *operation) (reply, error) {
	q, err := eventQueryValues(op.request.URL.RawQuery, "project_id", "workspace_id", "status")
	if err != nil {
		return reply{}, err
	}
	scope := Scope{ProjectID: q.Get("project_id"), WorkspaceID: q.Get("workspace_id")}
	status := q.Get("status")
	if !scope.valid() || q.Has("workspace_id") && scope.WorkspaceID == "" {
		return reply{}, invalid("workspace_id requires a valid project_id")
	}
	if q.Has("status") && !slices.Contains([]string{"due", "overdue", "done"}, status) {
		return reply{}, invalid("Invalid review status")
	}
	grants := op.adminGrants("")
	if scope.ProjectID != "" {
		inScope := op.projectVisible(scope.ProjectID)
		if scope.WorkspaceID != "" {
			inScope = op.authorize(scope) == nil
		}
		if !inScope {
			return reply{}, errNotFound
		}
		if err := op.requireExistingScope(scope); err != nil {
			return reply{}, err
		}
	}
	args := []any{op.now, scope.ProjectID, scope.WorkspaceID, status}
	allowed := keyReviewScopeFilter(grants, &args)
	rows, err := op.rows(`SELECT `+keyReviewFields+keyReviewRoot+`
		WHERE ($2='' OR r.project_id=$2) AND ($3='' OR $3=ANY(root.workspace_ids))
		AND ($4='' OR (`+keyReviewStatus+`)=$4) AND (r.attested_at IS NOT NULL OR `+reviewLiveLineage+`)
		AND `+allowed+` ORDER BY r.due_at,r.id`, args...)
	if err != nil {
		return reply{}, err
	}
	reviews, err := collect(rows, scanKeyReview)
	return respond(http.StatusOK, map[string][]keyReview{"reviews": reviews}), err
}

func attestKeyReview(op *operation) (reply, error) {
	grants := append(op.adminGrants("", RolePlatformAdmin), op.workbenchGrants...)
	if len(grants) == 0 && !op.hasWorkbenchAction(workbenchKeyReview) {
		return reply{}, errForbidden
	}
	args := []any{op.now, op.request.PathValue("project_id"), op.request.PathValue("review_id")}
	allowed := keyReviewScopeFilter(grants, &args)
	review, err := scanKeyReview(op.row(`SELECT `+keyReviewFields+keyReviewRoot+`
		WHERE r.project_id=$2 AND r.id=$3 AND `+allowed, args...))
	if err != nil {
		return reply{}, err
	}
	op.event.ProjectID, op.event.WorkspaceID = review.ProjectID, review.auditWorkspace()
	op.event.ResourceID, op.event.CredentialID = review.ID, review.LineageID

	var body keyReviewAttestation
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if (body.Outcome != "keep" && body.Outcome != "revoke") || !validLabel(body.Note, requestLimit) {
		return reply{}, invalid("A review outcome and note are required")
	}
	if review.AttestedAt != nil {
		return reply{}, errState
	}
	keys, err := op.liveReviewKeys(review)
	if err != nil {
		return reply{}, err
	}
	if len(keys) == 0 {
		return reply{}, errState
	}
	actorID := op.actor.Actor.ID
	if _, err := op.exec(`UPDATE gateway_key_reviews SET attested_by=$2,attested_at=$3,outcome=$4,note=$5 WHERE id=$1`,
		review.ID, actorID, op.now, body.Outcome, body.Note); err != nil {
		return reply{}, err
	}
	review.Status, review.AttestedBy, review.AttestedAt = "done", &actorID, &op.now
	review.Outcome, review.Note = &body.Outcome, &body.Note
	if body.Outcome == "keep" {
		settings, err := op.loadGovernanceSettings()
		if err != nil {
			return reply{}, err
		}
		if err := op.insertKeyReview(review.ProjectID, review.LineageID, op.now, reviewDays(settings, keys[0].Environment)); err != nil {
			return reply{}, err
		}
		op.event.ReasonCode = "review_kept"
		return respond(http.StatusOK, review), nil
	}
	for _, key := range keys {
		if _, err := op.revokeProjectKey(key, keyReviewRevoked); err != nil {
			return reply{}, err
		}
	}
	op.event.ReasonCode = keyReviewRevoked
	return respond(http.StatusOK, review), op.expire()
}

func (review keyReview) auditWorkspace() string {
	if len(review.workspaceIDs) == 1 {
		return review.workspaceIDs[0]
	}
	return ""
}

func (op *operation) liveReviewKeys(review keyReview) ([]ProjectKey, error) {
	rows, err := op.rows(`SELECT `+keyFields+` FROM gateway_keys k WHERE `+reviewLiveKey+`
		AND k.project_id=$2 AND COALESCE(k.lineage_id,k.id)=$3 ORDER BY k.created_at DESC,k.id DESC`,
		op.now, review.ProjectID, review.LineageID)
	if err != nil {
		return nil, err
	}
	return collect(rows, op.scanKey)
}

func reviewDays(settings GovernanceSettings, environment *string) int {
	if environment != nil && *environment == keyEnvironmentNonProd {
		return settings.ReviewNonProdDays
	}
	return settings.ReviewProdDays
}

func (op *operation) insertKeyReview(projectID, lineageID string, from time.Time, days int) error {
	due, err := governanceDeadline(from.UTC(), days)
	if err != nil {
		return err
	}
	id, err := randomID("review-")
	if err != nil {
		return err
	}
	_, err = op.exec(`INSERT INTO gateway_key_reviews (id,project_id,lineage_id,due_at) VALUES ($1,$2,$3,$4)`, id, projectID, lineageID, due)
	return err
}

func (g *Gateway) startKeyReviews(ctx context.Context) {
	g.background.Add(1)
	go func() {
		defer g.background.Done()
		ticker := time.NewTicker(g.heartbeat)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := g.sweepKeyReviews(ctx); err != nil && ctx.Err() == nil {
					log.Printf("gateway: Key review sweep could not commit (%T)", err)
				}
			}
		}
	}()
}

func (g *Gateway) sweepKeyReviews(ctx context.Context) error {
	// The Gateway transaction lock serializes sweeps and attestations across instances.
	tx, now, err := g.transaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	op := operation{ctx: ctx, tx: tx, now: now, gateway: g}
	settings, err := op.loadGovernanceSettings()
	if err != nil {
		return err
	}
	if err := op.seedKeyReviews(settings); err != nil {
		return err
	}
	if err := op.processKeyReviews(settings.ReviewGraceDays); err != nil {
		return err
	}
	return op.commit()
}

func (op *operation) seedKeyReviews(settings GovernanceSettings) error {
	rows, err := op.rows(`SELECT live.project_id,live.lineage_id,root.created_at,live.environment FROM (
		SELECT DISTINCT ON (k.project_id,COALESCE(k.lineage_id,k.id))
			k.project_id,COALESCE(k.lineage_id,k.id) AS lineage_id,k.environment
		FROM gateway_keys k WHERE `+reviewLiveKey+`
		AND NOT EXISTS (SELECT 1 FROM gateway_key_reviews r WHERE `+reviewLineageKey+`)
		ORDER BY k.project_id,COALESCE(k.lineage_id,k.id),k.created_at DESC,k.id DESC
	) live JOIN gateway_keys root ON root.id=live.lineage_id AND root.project_id=live.project_id`, op.now)
	if err != nil {
		return err
	}
	type lineage struct {
		projectID   string
		id          string
		createdAt   time.Time
		environment *string
	}
	lineages, err := collect(rows, func(row scanner) (lineage, error) {
		var l lineage
		err := row.Scan(&l.projectID, &l.id, &l.createdAt, &l.environment)
		return l, err
	})
	if err != nil {
		return err
	}
	for _, l := range lineages {
		if err := op.insertKeyReview(l.projectID, l.id, l.createdAt, reviewDays(settings, l.environment)); err != nil {
			return err
		}
	}
	return nil
}

func (op *operation) processKeyReviews(graceDays int) error {
	reminderThrough := op.now.AddDate(0, 0, keyReviewReminderDays)
	// Cap the subtraction beyond the supported timestamp range to avoid overflow.
	graceCutoff := op.now.AddDate(0, 0, -min(graceDays, 366*10000))
	rows, err := op.rows(`SELECT `+keyReviewFields+keyReviewRoot+` WHERE r.attested_at IS NULL
		AND ((r.reminded_at IS NULL AND r.due_at>$1 AND r.due_at<=$2) OR (r.overdue_at IS NULL AND r.due_at<=$3))
		AND `+reviewLiveLineage+` ORDER BY r.due_at,r.id`, op.now, reminderThrough, graceCutoff)
	if err != nil {
		return err
	}
	reviews, err := collect(rows, scanKeyReview)
	if err != nil {
		return err
	}
	for _, review := range reviews {
		if err := op.advanceKeyReview(review); err != nil {
			return err
		}
	}
	return nil
}

func (op *operation) advanceKeyReview(review keyReview) error {
	typ, reason := "review.due", "review_due"
	update := `UPDATE gateway_key_reviews SET reminded_at=$2 WHERE id=$1`
	actor := &Actor{Kind: "system", ID: "gateway"}
	if review.Status == "overdue" {
		keys, err := op.liveReviewKeys(review)
		if err != nil {
			return err
		}
		for _, key := range keys {
			_, changed, err := op.suspendProjectKey(key.ProjectID, key.ID, keyReviewOverdue, "")
			if err != nil {
				return err
			}
			if changed {
				if err := op.audit(AuditEvent{At: op.now, Action: workbenchKeySuspend, Outcome: "ok", ReasonCode: keyReviewOverdue,
					ProjectID: key.ProjectID, WorkspaceID: review.auditWorkspace(), CredentialID: key.ID, Actor: actor}); err != nil {
					return err
				}
			}
		}
		typ, reason = "review.overdue", keyReviewOverdue
		update = `UPDATE gateway_key_reviews SET overdue_at=$2 WHERE id=$1`
	}
	if _, err := op.exec(update, review.ID, op.now); err != nil {
		return err
	}
	if err := op.emit(governanceEvent{
		Type: typ, ProjectID: review.ProjectID, WorkspaceIDs: review.workspaceIDs,
		Subject: eventSubject{Kind: auditKeyReview, ID: review.ID, LineageID: review.LineageID},
		Data:    map[string]string{"review_id": review.ID, "due_at": review.DueAt.Format(time.RFC3339Nano)},
	}); err != nil {
		return err
	}
	return op.audit(AuditEvent{At: op.now, Action: auditKeyReview, Outcome: "ok", ReasonCode: reason,
		ProjectID: review.ProjectID, WorkspaceID: review.auditWorkspace(), ResourceID: review.ID, CredentialID: review.LineageID, Actor: actor})
}
