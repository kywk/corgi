package gateway

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

type AgentResource struct {
	ResourceID     string                        `json:"resource_id"`
	Scope          string                        `json:"scope"`
	ProjectID      string                        `json:"project_id,omitempty"`
	Kind           string                        `json:"kind"`
	Slug           string                        `json:"slug"`
	Name           string                        `json:"name"`
	Description    string                        `json:"description"`
	Status         string                        `json:"status"`
	LatestRevision int64                         `json:"latest_revision"`
	CreatedAt      time.Time                     `json:"created_at"`
	Archive        *AgentResourceLifecycleRecord `json:"archive,omitempty"`
}

type AgentResourceLifecycleRecord struct {
	Actor            Actor     `json:"actor"`
	At               time.Time `json:"at"`
	ChangeReasonCode string    `json:"change_reason_code"`
}

type AgentResourceReference struct {
	ResourceID string `json:"resource_id"`
	Revision   int64  `json:"revision"`
}

type AgentResourceVersion struct {
	ResourceID       string                        `json:"resource_id"`
	Revision         int64                         `json:"revision"`
	PreviousRevision int64                         `json:"previous_revision"`
	DraftVersion     int64                         `json:"draft_version"`
	Slug             string                        `json:"slug"`
	Name             string                        `json:"name"`
	Description      string                        `json:"description"`
	Status           string                        `json:"status"`
	ContentFormat    string                        `json:"content_format"`
	TextSHA256       string                        `json:"text_sha256"`
	TextSizeBytes    int                           `json:"text_size_bytes"`
	Author           Actor                         `json:"author"`
	PublishedBy      Actor                         `json:"published_by"`
	PublishedAt      time.Time                     `json:"published_at"`
	ChangeReasonCode string                        `json:"change_reason_code"`
	BodyPurgedAt     *time.Time                    `json:"body_purged_at,omitempty"`
	Settings         *AgentResourceSettings        `json:"settings,omitempty"`
	Review           *AgentResourceReview          `json:"review,omitempty"`
	RudyEvidence     *rudyResourceReleaseEvidence  `json:"rudy_evidence,omitempty"`
	Revocation       *AgentResourceLifecycleRecord `json:"revocation,omitempty"`
}

// AgentResourceVersionLookup also describes the owner and archive state of the
// resource. A fixed version can remain published after its resource is archived.
type AgentResourceVersionLookup struct {
	AgentResourceVersion
	Scope     string
	ProjectID string
	Kind      string
	Archive   *AgentResourceLifecycleRecord
}

// agentResourceManagerGate is the action pair that manages the resource library.
const agentResourceManagerGate Gate = workbenchHarnessWrite + " or " + workbenchSkillWrite

type agentResourceEndpoint func(*operation, string) (reply, error)

func (g *Gateway) agentResourceRoutes() {
	g.agentResourcePolicyRoutes()
	g.agentResourceRoute("GET /v1/admin/agent-resources", gateSession, "", listAgentResources)
	g.agentResourceRoute("POST /v1/admin/agent-resources", agentResourceManagerGate, "agent_resource.create", createAgentResource)
	g.agentResourceRoute("GET /v1/admin/agent-resources/{resource_id}", gateSession, "", getAgentResource)
	g.agentResourceRoute("POST /v1/admin/agent-resources/{resource_id}/upgrades/preview", agentResourceManagerGate, "", previewAgentResourceUpgrade)
	g.mux.HandleFunc("POST /v1/admin/agent-resources/{resource_id}/upgrades/apply", routeHandler(g.applyAgentResourceUpgrade))
	g.agentResourceRoute("GET /v1/admin/agent-resources/{resource_id}/draft", agentResourceManagerGate, "", getAgentResourceDraft)
	g.agentResourceRoute("PUT /v1/admin/agent-resources/{resource_id}/draft", agentResourceManagerGate, "agent_resource.draft.update", putAgentResourceDraft)
	g.agentResourceRoute("POST /v1/admin/agent-resources/{resource_id}/draft/preflight", agentResourceManagerGate, "", preflightAgentResourceDraft)
	g.agentResourceRoute("POST /v1/admin/agent-resources/{resource_id}/draft/approve", agentResourceManagerGate, "agent_resource.draft.approve", approveAgentResourceDraft)
	g.agentResourceRoute("POST /v1/admin/agent-resources/{resource_id}/draft/reject", agentResourceManagerGate, "agent_resource.draft.reject", rejectAgentResourceDraft)
	g.agentResourceRoute("POST /v1/admin/agent-resources/{resource_id}/publish", agentResourceManagerGate, "agent_resource.publish", publishAgentResource)
	g.agentResourceRoute("GET /v1/admin/agent-resources/{resource_id}/versions", gateSession, "", listAgentResourceVersions)
	g.agentResourceRoute("GET /v1/admin/agent-resources/{resource_id}/versions/{revision}", gateSession, "", getAgentResourceVersion)
	g.agentResourceRoute("POST /v1/admin/agent-resources/{resource_id}/archive", agentResourceManagerGate, "agent_resource.archive", archiveAgentResource)
	g.agentResourceRoute("GET /v1/admin/agent-resources/{resource_id}/usage", workbenchAuditRead, "", listAgentResourceUsage)
	g.agentResourceRoute("POST /v1/admin/agent-resources/{resource_id}/versions/{revision}/revoke", agentResourceManagerGate, "agent_resource.revoke", revokeAgentResourceVersion)

	g.agentResourceRoute("GET /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agent-resources", gateSession, "", listAgentResources)
	g.agentResourceRoute("POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agent-resources", agentResourceManagerGate, "agent_resource.create", createAgentResource)
	g.agentResourceRoute("GET /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agent-resources/{resource_id}", gateSession, "", getAgentResource)
	g.agentResourceRoute("POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agent-resources/{resource_id}/upgrades/preview", agentResourceManagerGate, "", previewAgentResourceUpgrade)
	g.mux.HandleFunc("POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agent-resources/{resource_id}/upgrades/apply", routeHandler(g.applyAgentResourceUpgrade))
	g.agentResourceRoute("GET /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agent-resources/{resource_id}/draft", agentResourceManagerGate, "", getAgentResourceDraft)
	g.agentResourceRoute("PUT /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agent-resources/{resource_id}/draft", agentResourceManagerGate, "agent_resource.draft.update", putAgentResourceDraft)
	g.agentResourceRoute("POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agent-resources/{resource_id}/draft/preflight", agentResourceManagerGate, "", preflightAgentResourceDraft)
	g.agentResourceRoute("POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agent-resources/{resource_id}/draft/approve", agentResourceManagerGate, "agent_resource.draft.approve", approveAgentResourceDraft)
	g.agentResourceRoute("POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agent-resources/{resource_id}/draft/reject", agentResourceManagerGate, "agent_resource.draft.reject", rejectAgentResourceDraft)
	g.agentResourceRoute("POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agent-resources/{resource_id}/publish", agentResourceManagerGate, "agent_resource.publish", publishAgentResource)
	g.agentResourceRoute("GET /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agent-resources/{resource_id}/versions", gateSession, "", listAgentResourceVersions)
	g.agentResourceRoute("GET /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agent-resources/{resource_id}/versions/{revision}", gateSession, "", getAgentResourceVersion)
	g.agentResourceRoute("POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agent-resources/{resource_id}/archive", agentResourceManagerGate, "agent_resource.archive", archiveAgentResource)
	g.agentResourceRoute("GET /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agent-resources/{resource_id}/usage", workbenchAuditRead, "", listAgentResourceUsage)
	g.agentResourceRoute("POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agent-resources/{resource_id}/versions/{revision}/revoke", agentResourceManagerGate, "agent_resource.revoke", revokeAgentResourceVersion)
}

func (g *Gateway) agentResourceRoute(pattern string, gate Gate, action string, handle agentResourceEndpoint) {
	g.mux.HandleFunc(pattern, routeHandler(func(r *http.Request) (reply, error) {
		out, err := g.executeAgentResource(r, gate, action, handle)
		var detail *agentResourceError
		if errors.As(err, &detail) {
			return respond(detail.status, map[string]*agentResourceError{"error": detail}), nil
		}
		return out, err
	}))
}

func (g *Gateway) executeAgentResource(r *http.Request, gate Gate, action string, handle agentResourceEndpoint) (reply, error) {
	return g.execute(r, gate, action, func(op *operation) (reply, error) {
		projectID := r.PathValue("project_id")
		// The platform catalog needs a global assignment; a Project library
		// needs one covering its Workspace.
		scope := Scope{WorkspaceID: r.PathValue("workspace_id"), ProjectID: projectID}
		if !scope.valid() {
			return reply{}, invalid("Invalid workspace_id or project_id")
		}
		if projectID != "" {
			p, err := op.pathProject(string(gate))
			if err != nil {
				return reply{}, err
			}
			if err := op.checkProjectManagement(p); err != nil {
				return reply{}, err
			}
		} else if err := op.authorize(gate, scope); err != nil {
			return reply{}, err
		}
		return handle(op, projectID)
	})
}

func agentResourceScope(projectID string) string {
	if projectID == "" {
		return "platform"
	}
	return "project"
}

type storedAgentResource struct {
	AgentResource
	workspaceID  string
	draftVersion int64
	rudyEvidence bool
}

func (r storedAgentResource) ownerScope() Scope {
	return Scope{WorkspaceID: r.workspaceID, ProjectID: r.ProjectID}
}

const agentResourceOwner = `COALESCE(r.project_id,'')`
const agentResourceWorkspace = `COALESCE(r.workspace_id,'')`
const agentResourceSlug = `COALESCE(v.settings->>'slug',d.settings->>'slug')`
const agentResourceName = `COALESCE(v.settings->>'name',d.settings->>'name')`
const agentResourceFields = `r.id,` + agentResourceWorkspace + `,` + agentResourceOwner + `,r.kind,` + agentResourceSlug + `,` + agentResourceName + `,
	COALESCE(v.settings->>'description',d.settings->>'description'),COALESCE(r.latest_revision,0),r.created_at,r.archive,r.draft_version,
	r.rudy_evidence_required`
const agentResourceData = ` FROM gateway_agent_resources r
	LEFT JOIN gateway_agent_resource_versions v ON v.resource_id=r.id AND v.revision=r.latest_revision
	LEFT JOIN gateway_agent_resource_drafts d ON d.resource_id=r.id AND r.latest_revision IS NULL`

func scanAgentResource(row scanner) (storedAgentResource, error) {
	var r storedAgentResource
	var archive []byte
	if err := row.Scan(&r.ResourceID, &r.workspaceID, &r.ProjectID, &r.Kind, &r.Slug, &r.Name, &r.Description,
		&r.LatestRevision, &r.CreatedAt, &archive, &r.draftVersion, &r.rudyEvidence); err != nil {
		return r, missing(err)
	}
	asUTC(&r.CreatedAt)
	r.Scope, r.Status = agentResourceScope(r.ProjectID), "active"
	if len(archive) != 0 {
		r.Status = "archived"
		return r, json.Unmarshal(archive, &r.Archive)
	}
	return r, nil
}

func (op *operation) requestedAgentResource(projectID string, lock bool) (storedAgentResource, error) {
	id := op.request.PathValue("resource_id")
	if !validID(id) {
		return storedAgentResource{}, invalid("Invalid resource_id")
	}
	query := `SELECT ` + agentResourceFields + agentResourceData + ` WHERE r.id=$1 AND ` + agentResourceWorkspace + `=$2 AND ` + agentResourceOwner + `=$3`
	if lock {
		query += ` FOR UPDATE OF r`
	}
	r, err := scanAgentResource(op.row(query, id, op.request.PathValue("workspace_id"), projectID))
	if err == nil && op.event.Action != "" {
		op.event.ResourceID = r.ResourceID
	}
	return r, err
}

func getAgentResource(op *operation, projectID string) (reply, error) {
	r, err := op.requestedAgentResource(projectID, false)
	return respond(http.StatusOK, r.AgentResource), err
}

type agentResourcePage struct {
	Resources  []AgentResource `json:"resources"`
	NextCursor string          `json:"next_cursor,omitempty"`
}

type agentResourceCursor struct {
	At         time.Time `json:"at"`
	ResourceID string    `json:"id"`
	Filter     string    `json:"filter"`
}

func validAgentResourceKind(kind string) bool { return kind == "harness" || kind == "skill" }

func listAgentResources(op *operation, projectID string) (reply, error) {
	query, err := eventQueryValues(op.request.URL.RawQuery, "kind", "status", "q", "limit", "cursor")
	if err != nil {
		return reply{}, err
	}
	limit, err := eventPageLimit(query)
	if err != nil {
		return reply{}, err
	}
	kind, status, keyword := query.Get("kind"), query.Get("status"), strings.TrimSpace(query.Get("q"))
	if query.Has("kind") && !validAgentResourceKind(kind) || query.Has("status") && status != "active" && status != "archived" {
		return reply{}, invalid("Invalid resource kind or status filter")
	}
	if query.Has("q") && (keyword == "" || len(keyword) > 128 || !utf8.ValidString(keyword) || strings.ContainsRune(keyword, 0)) {
		return reply{}, invalid("Invalid resource search")
	}
	workspaceID := op.request.PathValue("workspace_id")
	filter := base64.RawURLEncoding.EncodeToString(jsonHash([5]string{workspaceID, projectID, kind, status, keyword}))
	var at *time.Time
	var after string
	if raw := query.Get("cursor"); raw != "" {
		if len(raw) > 256 {
			return reply{}, invalid("Invalid resource cursor")
		}
		var cursor agentResourceCursor
		data, err := base64.RawURLEncoding.DecodeString(raw)
		if err != nil || json.Unmarshal(data, &cursor) != nil || cursor.At.IsZero() ||
			!validID(cursor.ResourceID) || cursor.Filter != filter {
			return reply{}, invalid("Invalid resource cursor")
		}
		at, after = &cursor.At, cursor.ResourceID
	}
	rows, err := op.rows(`SELECT `+agentResourceFields+agentResourceData+` WHERE `+agentResourceWorkspace+`=$1 AND `+agentResourceOwner+`=$2
		AND ($3='' OR r.kind=$3)
		AND ($4='' OR ($4='active')=(r.archive IS NULL))
		AND ($5='' OR strpos(lower(`+agentResourceSlug+`),lower($5))>0 OR strpos(lower(`+agentResourceName+`),lower($5))>0)
		AND ($6::timestamptz IS NULL OR r.created_at<$6 OR (r.created_at=$6 AND r.id>$7))
		ORDER BY r.created_at DESC,r.id LIMIT $8`, workspaceID, projectID, kind, status, keyword, at, after, limit+1)
	if err != nil {
		return reply{}, err
	}
	items, err := collect(rows, func(row scanner) (AgentResource, error) {
		r, err := scanAgentResource(row)
		return r.AgentResource, err
	})
	if err != nil {
		return reply{}, err
	}
	page := agentResourcePage{Resources: items}
	if len(items) > limit {
		page.Resources = items[:limit]
		last := items[limit-1]
		data, err := json.Marshal(agentResourceCursor{last.CreatedAt, last.ResourceID, filter})
		if err != nil {
			return reply{}, err
		}
		page.NextCursor = base64.RawURLEncoding.EncodeToString(data)
	}
	return respond(http.StatusOK, page), nil
}

const agentResourceVersionFields = agentResourceOwner + `,r.kind,r.archive,v.resource_id,v.revision,
	COALESCE(v.previous_revision,0),v.draft_version,v.settings->>'slug',v.settings->>'name',v.settings->>'description',
	v.settings->>'content_format',v.text_sha256,v.text_size_bytes,v.author,v.published_by,v.published_at,
	v.change_reason_code,v.review,x.revocation,v.body_purged_at,v.rudy_evidence,`
const agentResourceVersionData = ` FROM gateway_agent_resource_versions v
	JOIN gateway_agent_resources r ON r.id=v.resource_id
	LEFT JOIN gateway_agent_resource_revocations x ON x.resource_id=v.resource_id AND x.revision=v.revision`

func scanAgentResourceVersion(row scanner) (AgentResourceVersionLookup, error) {
	var v AgentResourceVersionLookup
	var archive, author, publisher, settings, review, revocation, evidence []byte
	if err := row.Scan(&v.ProjectID, &v.Kind, &archive, &v.ResourceID, &v.Revision, &v.PreviousRevision,
		&v.DraftVersion, &v.Slug, &v.Name, &v.Description, &v.ContentFormat, &v.TextSHA256, &v.TextSizeBytes,
		&author, &publisher, &v.PublishedAt, &v.ChangeReasonCode, &review, &revocation, &v.BodyPurgedAt, &evidence, &settings); err != nil {
		return v, missing(err)
	}
	v.Scope, v.Status = agentResourceScope(v.ProjectID), "published"
	asUTC(&v.PublishedAt)
	asUTC(v.BodyPurgedAt)
	for _, column := range []struct {
		data   []byte
		target any
	}{
		{author, &v.Author}, {publisher, &v.PublishedBy}, {settings, &v.Settings},
		{review, &v.Review}, {archive, &v.Archive}, {revocation, &v.Revocation}, {evidence, &v.RudyEvidence},
	} {
		if len(column.data) != 0 {
			if err := json.Unmarshal(column.data, column.target); err != nil {
				return v, err
			}
		}
	}
	if v.Revocation != nil {
		v.Status = "revoked"
	}
	return v, nil
}

func (op *operation) lookupAgentResourceVersion(scope Scope, ref AgentResourceReference, includeSettings bool) (AgentResourceVersionLookup, error) {
	if !validID(ref.ResourceID) || ref.Revision < 1 {
		return AgentResourceVersionLookup{}, invalid("Invalid resource reference")
	}
	return scanAgentResourceVersion(op.row(`SELECT `+agentResourceVersionFields+`CASE WHEN $5 AND v.body_purged_at IS NULL THEN v.settings END`+agentResourceVersionData+`
		WHERE r.id=$1 AND v.revision=$2 AND `+agentResourceWorkspace+`=$3 AND `+agentResourceOwner+`=$4`,
		ref.ResourceID, ref.Revision, scope.WorkspaceID, scope.ProjectID, includeSettings))
}

// resolveAgentResourceVersion reads a fixed platform or same-Project version in
// the caller's transaction. The caller authorizes the target and decides whether
// an archived or revoked version is usable for its specific operation.
func (op *operation) resolveAgentResourceVersion(target Scope, ref AgentResourceReference) (AgentResourceVersionLookup, error) {
	if !target.valid() || !validID(ref.ResourceID) || ref.Revision < 1 {
		return AgentResourceVersionLookup{}, invalid("Invalid resource scope or reference")
	}
	return scanAgentResourceVersion(op.row(`SELECT `+agentResourceVersionFields+
		`CASE WHEN v.body_purged_at IS NULL THEN v.settings END`+agentResourceVersionData+`
		WHERE r.id=$1 AND v.revision=$2 AND (r.workspace_id IS NULL OR (r.workspace_id=$3 AND r.project_id=$4))`,
		ref.ResourceID, ref.Revision, target.WorkspaceID, target.ProjectID))
}

func getAgentResourceVersion(op *operation, projectID string) (reply, error) {
	r, err := op.requestedAgentResource(projectID, false)
	if err != nil {
		return reply{}, err
	}
	revision, err := releaseRevisionNumber(op.request.PathValue("revision"))
	if err != nil {
		return reply{}, err
	}
	manageErr := op.authorize(agentResourceManagerGate, Scope{WorkspaceID: op.request.PathValue("workspace_id"), ProjectID: projectID})
	v, err := op.lookupAgentResourceVersion(r.ownerScope(), AgentResourceReference{r.ResourceID, revision}, manageErr == nil)
	return respond(http.StatusOK, v.AgentResourceVersion), err
}

type agentResourceVersionPage struct {
	Versions           []AgentResourceVersion `json:"versions"`
	NextBeforeRevision int64                  `json:"next_before_revision,omitempty"`
}

func listAgentResourceVersions(op *operation, projectID string) (reply, error) {
	r, err := op.requestedAgentResource(projectID, false)
	if err != nil {
		return reply{}, err
	}
	query, err := eventQueryValues(op.request.URL.RawQuery, "limit", "before_revision")
	if err != nil {
		return reply{}, err
	}
	limit, err := eventPageLimit(query)
	if err != nil {
		return reply{}, err
	}
	var before int64
	if query.Has("before_revision") {
		before, err = releaseRevisionNumber(query.Get("before_revision"))
		if err != nil {
			return reply{}, err
		}
	}
	rows, err := op.rows(`SELECT `+agentResourceVersionFields+`NULL::jsonb`+agentResourceVersionData+`
		WHERE r.id=$1 AND ($2::bigint=0 OR v.revision<$2)
		ORDER BY v.revision DESC LIMIT $3`, r.ResourceID, before, limit+1)
	if err != nil {
		return reply{}, err
	}
	items, err := collect(rows, func(row scanner) (AgentResourceVersion, error) {
		v, err := scanAgentResourceVersion(row)
		return v.AgentResourceVersion, err
	})
	if err != nil {
		return reply{}, err
	}
	page := agentResourceVersionPage{Versions: items}
	if len(items) > limit {
		page.Versions, page.NextBeforeRevision = items[:limit], items[limit-1].Revision
	}
	return respond(http.StatusOK, page), nil
}

type agentResourceUsage struct {
	Ref            AgentResourceReference `json:"ref"`
	Target         ReleaseTarget          `json:"target"`
	TargetRevision int64                  `json:"target_revision"`
	Fields         []string               `json:"fields"`
}

type agentResourceUsagePage struct {
	Usage      []agentResourceUsage `json:"usage"`
	Total      int64                `json:"total"`
	NextCursor string               `json:"next_cursor,omitempty"`
}

func listAgentResourceUsage(op *operation, projectID string) (reply, error) {
	r, err := op.requestedAgentResource(projectID, false)
	if err != nil {
		return reply{}, err
	}
	query, err := eventQueryValues(op.request.URL.RawQuery, "revision", "limit", "cursor")
	if err != nil {
		return reply{}, err
	}
	limit, err := eventPageLimit(query)
	if err != nil {
		return reply{}, err
	}
	var revision int64
	if query.Has("revision") {
		revision, err = releaseRevisionNumber(query.Get("revision"))
		if err != nil {
			return reply{}, err
		}
		if _, err := op.lookupAgentResourceVersion(r.ownerScope(), AgentResourceReference{r.ResourceID, revision}, false); err != nil {
			return reply{}, err
		}
	}
	return readAgentResourceUsage(op, r.AgentResource, revision, limit, query.Get("cursor"))
}
