package gateway

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"
)

type ReleaseTarget struct {
	Scope
	AgentID string `json:"agent_id,omitempty"`
}

type ReleaseRevision struct {
	Target               ReleaseTarget     `json:"target"`
	Revision             int64             `json:"revision"`
	PreviousRevision     int64             `json:"previous_revision,omitempty"`
	RestoredFromRevision int64             `json:"restored_from_revision,omitempty"`
	PublishedBy          string            `json:"published_by,omitempty"`
	PublishedAt          time.Time         `json:"published_at"`
	DraftID              string            `json:"draft_id,omitempty"`
	DraftVersion         int64             `json:"draft_version,omitempty"`
	ChangeReasonCode     string            `json:"change_reason_code"`
	Deleted              bool              `json:"deleted"`
	Settings             json.RawMessage   `json:"settings,omitempty"`
	Lifecycle            *AgentLifecycle   `json:"lifecycle,omitempty"`
	Preflight            *ReleasePreflight `json:"preflight,omitempty"`
	Review               *ReleaseReview    `json:"review,omitempty"`
}

func (g *Gateway) releaseRoutes() {
	g.mux.HandleFunc("GET /v1/admin/release-inbox", routeHandler(g.getReleaseInbox))
	g.route("GET /v1/admin/release-governance", workbenchPlatformPolicyWrite, "", getReleaseGovernance)
	g.route("PUT /v1/admin/release-governance", workbenchPlatformPolicyWrite, "release.governance.update", putReleaseGovernance)
	g.route("GET /v1/admin/workspaces/{workspace_id}/projects/{project_id}/release-governance", workbenchPlatformPolicyWrite, "", getReleaseGovernance)
	g.route("PUT /v1/admin/workspaces/{workspace_id}/projects/{project_id}/release-governance", workbenchPlatformPolicyWrite, "release.governance.update", putReleaseGovernance)

	g.route("GET /v1/admin/company-agents/{agent_id}/drafts", workbenchPlatformPolicyWrite, "", listReleaseDrafts)
	g.route("POST /v1/admin/company-agents/{agent_id}/drafts", workbenchPlatformPolicyWrite, "revision.draft.create", createReleaseDraft)
	g.route("GET /v1/admin/company-agents/{agent_id}/drafts/{draft_id}", workbenchPlatformPolicyWrite, "", getReleaseDraft)
	g.route("PATCH /v1/admin/company-agents/{agent_id}/drafts/{draft_id}", workbenchPlatformPolicyWrite, "revision.draft.update", updateReleaseDraft)
	g.route("POST /v1/admin/company-agents/{agent_id}/drafts/{draft_id}/preflight", workbenchPlatformPolicyWrite, "", preflightReleaseDraft)
	g.route("POST /v1/admin/company-agents/{agent_id}/drafts/{draft_id}/approve", workbenchPlatformPolicyWrite, "revision.approve", approveReleaseDraft)
	g.route("POST /v1/admin/company-agents/{agent_id}/drafts/{draft_id}/reject", workbenchPlatformPolicyWrite, "revision.reject", rejectReleaseDraft)
	g.route("POST /v1/admin/company-agents/{agent_id}/drafts/{draft_id}/publish", workbenchPlatformPolicyWrite, "revision.publish", publishReleaseDraft)
	g.route("GET /v1/admin/company-agents/{agent_id}/revisions", workbenchAuditRead, "", listReleaseRevisions)
	g.route("GET /v1/admin/company-agents/{agent_id}/revisions/{revision}", workbenchAuditRead, "", getReleaseRevision)
	g.route("POST /v1/admin/company-agents/{agent_id}/revisions/{revision}/restore", workbenchPlatformPolicyWrite, "revision.draft.create", restoreReleaseDraft)

	g.route("GET /v1/admin/projects/{project_id}/workspaces/{workspace_id}/agents/{agent_id}/drafts", workbenchPublish, "", listReleaseDrafts)
	g.route("POST /v1/admin/projects/{project_id}/workspaces/{workspace_id}/agents/{agent_id}/drafts", workbenchPublish, "revision.draft.create", createReleaseDraft)
	g.route("GET /v1/admin/projects/{project_id}/workspaces/{workspace_id}/agents/{agent_id}/drafts/{draft_id}", workbenchPublish, "", getReleaseDraft)
	g.route("PATCH /v1/admin/projects/{project_id}/workspaces/{workspace_id}/agents/{agent_id}/drafts/{draft_id}", workbenchPublish, "revision.draft.update", updateReleaseDraft)
	g.route("POST /v1/admin/projects/{project_id}/workspaces/{workspace_id}/agents/{agent_id}/drafts/{draft_id}/preflight", workbenchPublish, "", preflightReleaseDraft)
	g.route("POST /v1/admin/projects/{project_id}/workspaces/{workspace_id}/agents/{agent_id}/drafts/{draft_id}/approve", workbenchPublish, "revision.approve", approveReleaseDraft)
	g.route("POST /v1/admin/projects/{project_id}/workspaces/{workspace_id}/agents/{agent_id}/drafts/{draft_id}/reject", workbenchPublish, "revision.reject", rejectReleaseDraft)
	g.route("POST /v1/admin/projects/{project_id}/workspaces/{workspace_id}/agents/{agent_id}/drafts/{draft_id}/publish", workbenchPublish, "revision.publish", publishReleaseDraft)
	g.route("GET /v1/admin/projects/{project_id}/workspaces/{workspace_id}/agents/{agent_id}/revisions", workbenchPublish, "", listReleaseRevisions)
	g.route("GET /v1/admin/projects/{project_id}/workspaces/{workspace_id}/agents/{agent_id}/revisions/{revision}", workbenchPublish, "", getReleaseRevision)
	g.route("POST /v1/admin/projects/{project_id}/workspaces/{workspace_id}/agents/{agent_id}/revisions/{revision}/restore", workbenchPublish, "revision.draft.create", restoreReleaseDraft)
	g.route("GET /v1/admin/projects/{project_id}/workspaces/{workspace_id}/agents/{agent_id}/agent-revisions", workbenchPublish, "", listLinkedCatalogRevisions)
	g.route("GET /v1/admin/projects/{project_id}/workspaces/{workspace_id}/agents/{agent_id}/agent-revisions/{revision}", workbenchPublish, "", getLinkedCatalogRevision)
}

func (op *operation) releaseTarget(gate Gate) (ReleaseTarget, error) {
	if op.workbenchPathScope().ProjectID != "" {
		return op.workbenchReleaseTarget()
	}
	target := ReleaseTarget{
		Scope:   Scope{WorkspaceID: op.request.PathValue("workspace_id"), ProjectID: op.request.PathValue("project_id")},
		AgentID: op.request.PathValue("agent_id"),
	}
	if !target.Scope.valid() || !validID(target.AgentID) {
		return target, invalid("Invalid release target")
	}
	if err := op.authorize(gate, target.Scope); err != nil {
		return target, err
	}
	if target.ProjectID != "" {
		var id string
		if err := op.row(`SELECT id FROM gateway_workspaces WHERE project_id=$1 AND id=$2`,
			target.ProjectID, target.WorkspaceID).Scan(&id); err != nil {
			return target, missing(err)
		}
	}
	op.event.ProjectID, op.event.WorkspaceID, op.event.AgentID = target.ProjectID, target.WorkspaceID, target.AgentID
	return target, nil
}

func (op *operation) namedReleaseActor() bool {
	return op.actor.Actor.Kind == "human" && op.actor.Actor.ID != ""
}

var errReleaseGoverned = &apiError{http.StatusConflict, "invalid_state", "Release governance requires a draft"}

func (op *operation) releaseEnforced(target ReleaseTarget) (bool, error) {
	if target.AgentID == workbenchPublicationSubject {
		return true, nil
	}
	var enforced bool
	err := op.row("SELECT gateway_release_enforced($1,$2)", target.ProjectID, target.AgentID).Scan(&enforced)
	return enforced, err
}

func (op *operation) requireLegacyReleaseWrite(target ReleaseTarget) error {
	enforced, err := op.releaseEnforced(target)
	if err != nil {
		return err
	}
	if enforced {
		return errReleaseGoverned
	}
	_, err = op.exec("SELECT set_config('gateway.release_actor',$1,true)", op.actor.Actor.ID)
	return err
}

type releaseGovernance struct {
	ProjectID      string `json:"project_id,omitempty"`
	Enabled        bool   `json:"enabled"`
	GlobalEnabled  bool   `json:"global_enabled"`
	ProjectEnabled bool   `json:"project_enabled"`
}

func (op *operation) releaseGovernanceScope() (Scope, error) {
	if op.request.PathValue("project_id") == "" {
		return Scope{}, nil
	}
	p, err := op.pathProject(workbenchPlatformPolicyWrite)
	if err == nil && op.request.Method == http.MethodPut {
		err = p.checkWritable()
	}
	return Scope{WorkspaceID: p.WorkspaceID, ProjectID: p.ID}, err
}

func (op *operation) releaseGovernance(scope Scope) (releaseGovernance, error) {
	out := releaseGovernance{ProjectID: scope.ProjectID}
	err := op.row(`SELECT COALESCE(bool_or(enabled) FILTER (WHERE workspace_id='' AND project_id=''),false),
		COALESCE(bool_or(enabled) FILTER (WHERE workspace_id=$1 AND project_id=$2 AND project_id<>''),false)
		FROM gateway_release_governance WHERE (workspace_id='' AND project_id='') OR (workspace_id=$1 AND project_id=$2)`,
		scope.WorkspaceID, scope.ProjectID).
		Scan(&out.GlobalEnabled, &out.ProjectEnabled)
	out.Enabled = out.GlobalEnabled || out.ProjectEnabled
	return out, err
}

func getReleaseGovernance(op *operation) (reply, error) {
	scope, err := op.releaseGovernanceScope()
	if err != nil {
		return reply{}, err
	}
	out, err := op.releaseGovernance(scope)
	return respond(http.StatusOK, out), err
}

func putReleaseGovernance(op *operation) (reply, error) {
	if !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
	scope, err := op.releaseGovernanceScope()
	if err != nil {
		return reply{}, err
	}
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if body.Enabled == nil {
		return reply{}, invalid("enabled is required")
	}
	op.event.ReasonCode = "disabled"
	if *body.Enabled {
		op.event.ReasonCode = "enabled"
	}
	if _, err := op.exec(`INSERT INTO gateway_release_governance AS g (workspace_id,project_id,enabled)
		VALUES ($1,$2,$3) ON CONFLICT (workspace_id,project_id) DO UPDATE SET enabled=excluded.enabled,version=g.version+1
		WHERE g.enabled IS DISTINCT FROM excluded.enabled`, scope.WorkspaceID, scope.ProjectID, *body.Enabled); err != nil {
		return reply{}, err
	}
	out, err := op.releaseGovernance(scope)
	return respond(http.StatusOK, out), err
}

const releaseRevisionFields = `r.project_id,r.workspace_id,r.agent_id,r.revision,r.published_at,r.published_by,
	r.change_reason_code,r.settings,r.draft_id,r.draft_version,r.restored_from_revision,r.preflight,r.review`

func scanReleaseRevision(row scanner) (ReleaseRevision, error) {
	var v ReleaseRevision
	var settings, preflight, review []byte
	err := row.Scan(&v.Target.ProjectID, &v.Target.WorkspaceID, &v.Target.AgentID, &v.Revision,
		&v.PublishedAt, &v.PublishedBy, &v.ChangeReasonCode, &settings, &v.DraftID, &v.DraftVersion,
		&v.RestoredFromRevision, &preflight, &review)
	if err != nil {
		return v, err
	}
	if v.Revision > 1 {
		v.PreviousRevision = v.Revision - 1
	}
	v.Settings, v.Deleted = settings, settings == nil
	asUTC(&v.PublishedAt)
	if preflight != nil {
		if err := json.Unmarshal(preflight, &v.Preflight); err != nil {
			return v, err
		}
	}
	if review != nil {
		err = json.Unmarshal(review, &v.Review)
	}
	return v, err
}

func (op *operation) latestReleaseRevision(target ReleaseTarget) (ReleaseRevision, error) {
	v, err := scanReleaseRevision(op.row("SELECT "+releaseRevisionFields+` FROM gateway_release_revisions r
		WHERE r.project_id=$1 AND r.workspace_id=$2 AND r.agent_id=$3 ORDER BY r.revision DESC LIMIT 1`,
		target.ProjectID, target.WorkspaceID, target.AgentID))
	if errors.Is(err, sql.ErrNoRows) {
		return ReleaseRevision{Target: target, Deleted: true}, nil
	}
	return v, err
}

func (op *operation) canReadReleaseSettings(target ReleaseTarget) bool {
	if target.AgentID == workbenchPublicationSubject {
		return op.authorize(workbenchProjectWrite, target.Scope) == nil
	}
	if op.authorize(workbenchPlatformPolicyWrite, target.Scope) == nil {
		return true
	}
	if target.ProjectID == "" || op.authorize(workbenchProjectWrite, target.Scope) != nil {
		return false
	}
	assignment, err := op.workspaceAgent(target.ProjectID, target.WorkspaceID, target.AgentID)
	return err == nil && assignment.AllowProjectCustomization
}

func (op *operation) releaseHistoryTarget() (ReleaseTarget, error) {
	if op.request.PathValue("project_id") == "" && op.workbenchPathScope().ProjectID == "" {
		return op.releaseTarget(workbenchPublish + " or " + workbenchAuditRead)
	}
	return op.releaseTarget(workbenchPublish + " or " + workbenchAuditRead)
}

func (op *operation) releaseHistoryWhere(target ReleaseTarget, linked bool, args *[]any) string {
	if linked {
		allowed := op.scopeFilter(op.gate, args, "link.workspace_id", "link.project_id")
		return `FROM gateway_release_catalog_scopes link JOIN gateway_release_revisions r
			ON r.project_id='' AND r.workspace_id='' AND r.agent_id=link.agent_id AND r.revision=link.revision
			WHERE link.project_id=$1 AND link.workspace_id=$2 AND link.agent_id=$3 AND ` + allowed
	}
	allowed := op.scopeFilter(op.gate, args, "r.workspace_id", "r.project_id")
	return `FROM gateway_release_revisions r WHERE r.project_id=$1 AND r.workspace_id=$2 AND r.agent_id=$3 AND ` + allowed
}

func releasePageLimit(op *operation) (int, error) {
	if raw := op.request.URL.Query().Get("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil || limit < 1 || limit > 200 {
			return 0, invalid("Invalid release history limit")
		}
		return limit, nil
	}
	return 50, nil
}

func releaseRevisionNumber(raw string) (int64, error) {
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 1 {
		return 0, invalid("Invalid revision")
	}
	return n, nil
}

func listReleaseRevisions(op *operation) (reply, error)       { return op.listReleaseHistory(false) }
func listLinkedCatalogRevisions(op *operation) (reply, error) { return op.listReleaseHistory(true) }
func getReleaseRevision(op *operation) (reply, error)         { return op.getReleaseHistory(false) }
func getLinkedCatalogRevision(op *operation) (reply, error)   { return op.getReleaseHistory(true) }

func (op *operation) listReleaseHistory(linked bool) (reply, error) {
	target, err := op.releaseHistoryTarget()
	if err != nil {
		return reply{}, err
	}
	limit, err := releasePageLimit(op)
	if err != nil {
		return reply{}, err
	}
	var before int64
	if raw := op.request.URL.Query().Get("before_revision"); raw != "" {
		before, err = releaseRevisionNumber(raw)
		if err != nil {
			return reply{}, err
		}
	}
	args := []any{target.ProjectID, target.WorkspaceID, target.AgentID, before, limit + 1}
	filter := op.releaseHistoryWhere(target, linked, &args)
	rows, err := op.rows("SELECT "+releaseRevisionFields+" "+filter+
		" AND ($4::bigint=0 OR r.revision<$4) ORDER BY r.revision DESC LIMIT $5", args...)
	if err != nil {
		return reply{}, err
	}
	revisions, err := collect(rows, scanReleaseRevision)
	if err != nil {
		return reply{}, err
	}
	var next int64
	if len(revisions) > limit {
		revisions = revisions[:limit]
		next = revisions[limit-1].Revision
	}
	enforced, err := op.releaseEnforced(target)
	if err != nil {
		return reply{}, err
	}
	projectionTarget := target
	if linked {
		projectionTarget.Scope = Scope{}
	}
	full := op.canReadReleaseSettings(projectionTarget)
	lifecycle := projectionTarget.ProjectID == "" && op.canReadAgentLifecycle()
	for i := range revisions {
		projectReleaseRevision(&revisions[i], full, lifecycle, target.Scope, linked)
		if err := op.projectWorkbenchPublicationRead(&revisions[i]); err != nil {
			return reply{}, err
		}
	}
	return respond(http.StatusOK, struct {
		Revisions         []ReleaseRevision `json:"revisions"`
		GovernanceEnabled bool              `json:"governance_enabled"`
		Next              int64             `json:"next_before_revision,omitempty"`
	}{revisions, enforced, next}), nil
}

func (op *operation) getReleaseHistory(linked bool) (reply, error) {
	target, err := op.releaseHistoryTarget()
	if err != nil {
		return reply{}, err
	}
	n, err := releaseRevisionNumber(op.request.PathValue("revision"))
	if err != nil {
		return reply{}, err
	}
	args := []any{target.ProjectID, target.WorkspaceID, target.AgentID, n}
	filter := op.releaseHistoryWhere(target, linked, &args)
	v, err := scanReleaseRevision(op.row("SELECT "+releaseRevisionFields+" "+filter+" AND r.revision=$4", args...))
	if err != nil {
		return reply{}, missing(err)
	}
	projectReleaseRevision(&v, op.canReadReleaseSettings(v.Target), v.Target.ProjectID == "" && op.canReadAgentLifecycle(), target.Scope, linked)
	if err := op.projectWorkbenchPublicationRead(&v); err != nil {
		return reply{}, err
	}
	return respond(http.StatusOK, v), nil
}

func projectReleaseRevision(v *ReleaseRevision, full, lifecycleRead bool, scope Scope, linked bool) {
	if v.Target.ProjectID == "" {
		var lifecycle *AgentLifecycle
		v.Settings, lifecycle = projectLifecycleSettings(v.Settings, lifecycleRead)
		v.Preflight = projectLifecyclePreflight(v.Preflight, lifecycleRead)
		if !full {
			v.Lifecycle = lifecycle
		}
	}
	if !full {
		v.Settings = nil
	}
	if v.Preflight != nil {
		v.Preflight.projectHistory(full, lifecycleRead, scope, linked)
	}
}
