package gateway

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
	"time"
)

type releaseInboxDraft struct {
	Target           ReleaseTarget `json:"target"`
	AgentName        string        `json:"agent_name,omitempty"`
	DraftID          string        `json:"draft_id"`
	DraftVersion     int64         `json:"draft_version"`
	ChangeReasonCode string        `json:"change_reason_code"`
	UpdatedAt        time.Time     `json:"updated_at"`
}

func (d releaseInboxDraft) cursor() string {
	return base64.RawURLEncoding.EncodeToString([]byte(d.UpdatedAt.Format(time.RFC3339Nano) + "|" + d.DraftID))
}

type releaseInboxPosition struct {
	updatedAt time.Time
	draftID   string
}

func decodeReleaseInboxCursor(raw string) (*releaseInboxPosition, error) {
	if len(raw) > 256 {
		return nil, invalid("Invalid release inbox cursor")
	}
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return nil, invalid("Invalid release inbox cursor")
	}
	stamp, id, ok := strings.Cut(string(decoded), "|")
	at, err := time.Parse(time.RFC3339Nano, stamp)
	if !ok || err != nil || at.Year() < 1 || !validID(id) {
		return nil, invalid("Invalid release inbox cursor")
	}
	return &releaseInboxPosition{updatedAt: at.UTC(), draftID: id}, nil
}

type releaseInbox struct {
	Scope              Scope               `json:"scope"`
	ObservedAt         time.Time           `json:"observed_at"`
	AssignmentCount    int64               `json:"assignment_count"`
	PendingReviewCount int64               `json:"pending_review_count"`
	Drafts             []releaseInboxDraft `json:"drafts"`
	NextCursor         string              `json:"next_cursor,omitempty"`
}

func (g *Gateway) getReleaseInbox(r *http.Request) (reply, error) {
	return g.readAdminSnapshot(r, workbenchPublish, getReleaseInbox)
}

func getReleaseInbox(op *operation) (reply, error) {
	query, err := eventQueryValues(op.request.URL.RawQuery, "project_id", "workspace_id", "view", "limit", "cursor")
	if err != nil {
		return reply{}, err
	}
	countsOnly := query.Get("view") == "counts"
	if query.Has("view") && (!countsOnly || query.Has("limit") || query.Has("cursor")) {
		return reply{}, invalid("Invalid release inbox view or pagination")
	}
	limit, err := eventPageLimit(query)
	if err != nil {
		return reply{}, err
	}
	var position *releaseInboxPosition
	if query.Has("cursor") {
		position, err = decodeReleaseInboxCursor(query.Get("cursor"))
		if err != nil {
			return reply{}, err
		}
	}
	scope, err := op.reportScope(query, op.gate)
	if err != nil {
		return reply{}, err
	}
	out, err := op.readReleaseInbox(scope, countsOnly, limit, position)
	return respond(http.StatusOK, out), err
}

func (op *operation) pendingReleaseDrafts(scope Scope) (string, []any) {
	globalPlatform := op.authorize(workbenchPlatformPolicyWrite, Scope{}) == nil && op.authorize(op.gate, Scope{}) == nil
	args := []any{scope.ProjectID, scope.WorkspaceID, globalPlatform, op.actor.Actor.ID, string(op.gate)}
	visible := op.scopeFilter(op.gate, &args, "d.workspace_id", "d.project_id")
	platform := op.scopeFilter(workbenchPlatformPolicyWrite, &args, "d.workspace_id", "d.project_id")
	// Catalog drafts require a global platform grant. Assignment drafts also
	// depend on current delegation and any Project-level action revocations.
	from := `FROM gateway_release_drafts d
		LEFT JOIN gateway_company_agents a ON a.id=d.agent_id AND a.deleted_at IS NULL
		WHERE ($1='' OR d.project_id=$1) AND ($2='' OR d.workspace_id=$2)
		AND ((d.workspace_id IS NULL AND $3) OR (d.workspace_id IS NOT NULL AND ` + visible + `
			AND NOT EXISTS (SELECT 1 FROM gateway_admin_grant_revocations v WHERE v.actor_id=$4 AND v.permission=$5
				AND v.workspace_id=d.workspace_id AND v.project_id=d.project_id)
			AND a.id IS NOT NULL AND EXISTS (
				SELECT 1 FROM gateway_projects p WHERE p.workspace_id=d.workspace_id AND p.id=d.project_id
			)
			AND (` + platform + ` OR (NOT d.platform_only AND EXISTS (
				SELECT 1 FROM gateway_project_agents s WHERE s.workspace_id=d.workspace_id AND s.project_id=d.project_id
					AND s.agent_id=d.agent_id AND s.allow_project_customization
			)))))
		AND d.published_revision=0
		AND d.preflight @> '{"approval_required":true,"blocked":false}'::jsonb
		AND d.preflight->>'draft_id'=d.id
		AND d.preflight->'draft_version'=to_jsonb(d.version)
		AND d.preflight->'base_revision'=to_jsonb(d.base_revision)
		AND d.preflight->>'preflight_id'<>''
		AND NOT EXISTS (SELECT 1 FROM gateway_release_reviews r WHERE r.draft_id=d.id
			AND r.draft_version=d.version AND r.preflight_id=d.preflight->>'preflight_id')
		AND NOT EXISTS (SELECT 1 FROM gateway_release_revisions r WHERE r.workspace_id IS NOT DISTINCT FROM d.workspace_id
			AND r.project_id IS NOT DISTINCT FROM d.project_id AND r.agent_id=d.agent_id AND r.revision>d.base_revision)`
	return from, args
}

func (op *operation) readReleaseInbox(scope Scope, countsOnly bool, limit int, position *releaseInboxPosition) (releaseInbox, error) {
	out := releaseInbox{Scope: scope, ObservedAt: op.now, Drafts: []releaseInboxDraft{}}
	assignmentArgs := []any{scope.ProjectID, scope.WorkspaceID, op.actor.Actor.ID, string(op.gate)}
	visible := op.scopeFilter(op.gate, &assignmentArgs, "s.workspace_id", "s.project_id")
	if err := op.row(`SELECT count(*) FROM gateway_project_agents s
		JOIN gateway_company_agents a ON a.id=s.agent_id AND a.deleted_at IS NULL
		WHERE ($1='' OR s.project_id=$1) AND ($2='' OR s.workspace_id=$2)
		AND NOT EXISTS (SELECT 1 FROM gateway_admin_grant_revocations v WHERE v.actor_id=$3 AND v.permission=$4
			AND v.workspace_id=s.workspace_id AND v.project_id=s.project_id)
		AND `+visible,
		assignmentArgs...).Scan(&out.AssignmentCount); err != nil {
		return out, err
	}
	from, args := op.pendingReleaseDrafts(scope)
	if err := op.row("SELECT count(*) "+from, args...).Scan(&out.PendingReviewCount); err != nil || countsOnly {
		return out, err
	}
	if position != nil {
		args = append(args, position.updatedAt, position.draftID)
		from += fmt.Sprintf(` AND (d.updated_at,d.id COLLATE "C")<($%d,$%d)`, len(args)-1, len(args))
	}
	args = append(args, limit+1)
	rows, err := op.rows(`SELECT COALESCE(d.project_id,''),COALESCE(d.workspace_id,''),d.agent_id,COALESCE(a.name,''),d.id,d.version,
		d.change_reason_code,d.updated_at `+from+fmt.Sprintf(` ORDER BY d.updated_at DESC,d.id COLLATE "C" DESC LIMIT $%d`, len(args)), args...)
	if err != nil {
		return out, err
	}
	out.Drafts, err = collect(rows, func(row scanner) (releaseInboxDraft, error) {
		var d releaseInboxDraft
		err := row.Scan(&d.Target.ProjectID, &d.Target.WorkspaceID, &d.Target.AgentID, &d.AgentName,
			&d.DraftID, &d.DraftVersion, &d.ChangeReasonCode, &d.UpdatedAt)
		asUTC(&d.UpdatedAt)
		return d, err
	})
	if len(out.Drafts) > limit {
		out.Drafts = out.Drafts[:limit]
		out.NextCursor = out.Drafts[limit-1].cursor()
	}
	return out, err
}
