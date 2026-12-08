package gateway

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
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

var agentResourceManagerRoles = []Role{RolePlatformAdmin, RoleProjectAdmin}

type agentResourceEndpoint func(*operation, string) (reply, error)

func (g *Gateway) agentResourceRoutes() {
	g.agentResourcePolicyRoutes()
	g.agentResourceRoute("GET /v1/admin/agent-resources", nil, "", listAgentResources)
	g.agentResourceRoute("POST /v1/admin/agent-resources", agentResourceManagerRoles, "agent_resource.create", createAgentResource)
	g.agentResourceRoute("GET /v1/admin/agent-resources/{resource_id}", nil, "", getAgentResource)
	g.agentResourceRoute("POST /v1/admin/agent-resources/{resource_id}/upgrades/preview", agentResourceManagerRoles, "", previewAgentResourceUpgrade)
	g.mux.HandleFunc("POST /v1/admin/agent-resources/{resource_id}/upgrades/apply", routeHandler(g.applyAgentResourceUpgrade))
	g.agentResourceRoute("GET /v1/admin/agent-resources/{resource_id}/draft", agentResourceManagerRoles, "", getAgentResourceDraft)
	g.agentResourceRoute("PUT /v1/admin/agent-resources/{resource_id}/draft", agentResourceManagerRoles, "agent_resource.draft.update", putAgentResourceDraft)
	g.agentResourceRoute("POST /v1/admin/agent-resources/{resource_id}/draft/preflight", agentResourceManagerRoles, "", preflightAgentResourceDraft)
	g.agentResourceRoute("POST /v1/admin/agent-resources/{resource_id}/draft/approve", agentResourceManagerRoles, "agent_resource.draft.approve", approveAgentResourceDraft)
	g.agentResourceRoute("POST /v1/admin/agent-resources/{resource_id}/draft/reject", agentResourceManagerRoles, "agent_resource.draft.reject", rejectAgentResourceDraft)
	g.agentResourceRoute("POST /v1/admin/agent-resources/{resource_id}/publish", agentResourceManagerRoles, "agent_resource.publish", publishAgentResource)
	g.agentResourceRoute("GET /v1/admin/agent-resources/{resource_id}/versions", nil, "", listAgentResourceVersions)
	g.agentResourceRoute("GET /v1/admin/agent-resources/{resource_id}/versions/{revision}", nil, "", getAgentResourceVersion)
	g.agentResourceRoute("POST /v1/admin/agent-resources/{resource_id}/archive", agentResourceManagerRoles, "agent_resource.archive", archiveAgentResource)
	g.agentResourceRoute("GET /v1/admin/agent-resources/{resource_id}/usage", rolesForGate(adminAuditRead), "", listAgentResourceUsage)
	g.agentResourceRoute("POST /v1/admin/agent-resources/{resource_id}/versions/{revision}/revoke", agentResourceManagerRoles, "agent_resource.revoke", revokeAgentResourceVersion)

	g.agentResourceRoute("GET /v1/admin/projects/{project_id}/agent-resources", nil, "", listAgentResources)
	g.agentResourceRoute("POST /v1/admin/projects/{project_id}/agent-resources", agentResourceManagerRoles, "agent_resource.create", createAgentResource)
	g.agentResourceRoute("GET /v1/admin/projects/{project_id}/agent-resources/{resource_id}", nil, "", getAgentResource)
	g.agentResourceRoute("POST /v1/admin/projects/{project_id}/agent-resources/{resource_id}/upgrades/preview", agentResourceManagerRoles, "", previewAgentResourceUpgrade)
	g.mux.HandleFunc("POST /v1/admin/projects/{project_id}/agent-resources/{resource_id}/upgrades/apply", routeHandler(g.applyAgentResourceUpgrade))
	g.agentResourceRoute("GET /v1/admin/projects/{project_id}/agent-resources/{resource_id}/draft", agentResourceManagerRoles, "", getAgentResourceDraft)
	g.agentResourceRoute("PUT /v1/admin/projects/{project_id}/agent-resources/{resource_id}/draft", agentResourceManagerRoles, "agent_resource.draft.update", putAgentResourceDraft)
	g.agentResourceRoute("POST /v1/admin/projects/{project_id}/agent-resources/{resource_id}/draft/preflight", agentResourceManagerRoles, "", preflightAgentResourceDraft)
	g.agentResourceRoute("POST /v1/admin/projects/{project_id}/agent-resources/{resource_id}/draft/approve", agentResourceManagerRoles, "agent_resource.draft.approve", approveAgentResourceDraft)
	g.agentResourceRoute("POST /v1/admin/projects/{project_id}/agent-resources/{resource_id}/draft/reject", agentResourceManagerRoles, "agent_resource.draft.reject", rejectAgentResourceDraft)
	g.agentResourceRoute("POST /v1/admin/projects/{project_id}/agent-resources/{resource_id}/publish", agentResourceManagerRoles, "agent_resource.publish", publishAgentResource)
	g.agentResourceRoute("GET /v1/admin/projects/{project_id}/agent-resources/{resource_id}/versions", nil, "", listAgentResourceVersions)
	g.agentResourceRoute("GET /v1/admin/projects/{project_id}/agent-resources/{resource_id}/versions/{revision}", nil, "", getAgentResourceVersion)
	g.agentResourceRoute("POST /v1/admin/projects/{project_id}/agent-resources/{resource_id}/archive", agentResourceManagerRoles, "agent_resource.archive", archiveAgentResource)
	g.agentResourceRoute("GET /v1/admin/projects/{project_id}/agent-resources/{resource_id}/usage", rolesForGate(adminAuditRead), "", listAgentResourceUsage)
	g.agentResourceRoute("POST /v1/admin/projects/{project_id}/agent-resources/{resource_id}/versions/{revision}/revoke", agentResourceManagerRoles, "agent_resource.revoke", revokeAgentResourceVersion)
}

func (g *Gateway) agentResourceRoute(pattern string, roles []Role, action string, handle agentResourceEndpoint) {
	g.mux.HandleFunc(pattern, routeHandler(func(r *http.Request) (reply, error) {
		out, err := g.executeAgentResource(r, roles, action, handle)
		var detail *agentResourceError
		if errors.As(err, &detail) {
			return respond(detail.status, map[string]*agentResourceError{"error": detail}), nil
		}
		return out, err
	}))
}

func (g *Gateway) executeAgentResource(r *http.Request, roles []Role, action string, handle agentResourceEndpoint) (reply, error) {
	var workbench []workbenchRouteAccess
	if r.PathValue("project_id") != "" {
		// Both library kinds share the same Workspace roles. The catalog
		// and its attachments stay behind the global platform gate.
		workbench = append(workbench, workbenchProjectRoute(workbenchHarnessWrite, RoleProjectAdmin))
	}
	return g.execute(r, adminScopeRead, action, func(op *operation) (reply, error) {
		projectID := r.PathValue("project_id")
		grant, err := op.agentResourceGrant(projectID, roles...)
		if err != nil {
			return reply{}, err
		}
		scope := Scope{ProjectID: projectID}
		if !scope.valid() {
			return reply{}, invalid("Invalid project_id")
		}
		if err := op.requireExistingScope(scope); err != nil {
			return reply{}, err
		}
		op.event.ProjectID = projectID
		op.actor.Role = grant.Role
		op.actor.Actor.Role = grant.Role
		if op.event.Actor != nil {
			op.event.Actor.Role = grant.Role
		}
		return handle(op, projectID)
	}, workbench...)
}

// agentResourceGrant selects an actual grant covering the entire library.
// A Workspace grant can authorize a reference target outside this API.
func (op *operation) agentResourceGrant(projectID string, roles ...Role) (Grant, error) {
	target := Scope{ProjectID: projectID}
	var allowedRole bool
	for _, grant := range op.adminGrants("", roles...) {
		if projectID == "" && grant.Role == RoleProjectAdmin {
			continue
		}
		allowedRole = true
		if grant.Scope.covers(target) {
			return grant, nil
		}
	}
	if allowedRole || op.hasWorkbenchRouteAction() && (len(roles) == 0 || slices.Contains(roles, RoleProjectAdmin)) {
		return Grant{}, errNotFound
	}
	return Grant{}, errForbidden
}

func agentResourceScope(projectID string) string {
	if projectID == "" {
		return "platform"
	}
	return "project"
}

type storedAgentResource struct {
	AgentResource
	draftVersion int64
	rudyEvidence bool
}

const agentResourceOwner = `COALESCE(r.project_id,'')`
const agentResourceSlug = `COALESCE(v.settings->>'slug',d.settings->>'slug')`
const agentResourceName = `COALESCE(v.settings->>'name',d.settings->>'name')`
const agentResourceFields = `r.id,` + agentResourceOwner + `,r.kind,` + agentResourceSlug + `,` + agentResourceName + `,
	COALESCE(v.settings->>'description',d.settings->>'description'),COALESCE(r.latest_revision,0),r.created_at,r.archive,r.draft_version,
	r.rudy_evidence_required`
const agentResourceData = ` FROM gateway_agent_resources r
	LEFT JOIN gateway_agent_resource_versions v ON v.resource_id=r.id AND v.revision=r.latest_revision
	LEFT JOIN gateway_agent_resource_drafts d ON d.resource_id=r.id AND r.latest_revision IS NULL`

func scanAgentResource(row scanner) (storedAgentResource, error) {
	var r storedAgentResource
	var archive []byte
	if err := row.Scan(&r.ResourceID, &r.ProjectID, &r.Kind, &r.Slug, &r.Name, &r.Description,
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
	query := `SELECT ` + agentResourceFields + agentResourceData + ` WHERE r.id=$1 AND ` + agentResourceOwner + `=$2`
	if lock {
		query += ` FOR UPDATE OF r`
	}
	r, err := scanAgentResource(op.row(query, id, projectID))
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
	filter := base64.RawURLEncoding.EncodeToString(jsonHash([4]string{projectID, kind, status, keyword}))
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
	rows, err := op.rows(`SELECT `+agentResourceFields+agentResourceData+` WHERE `+agentResourceOwner+`=$1
		AND ($2='' OR r.kind=$2)
		AND ($3='' OR ($3='active')=(r.archive IS NULL))
		AND ($4='' OR strpos(lower(`+agentResourceSlug+`),lower($4))>0 OR strpos(lower(`+agentResourceName+`),lower($4))>0)
		AND ($5::timestamptz IS NULL OR r.created_at<$5 OR (r.created_at=$5 AND r.id>$6))
		ORDER BY r.created_at DESC,r.id LIMIT $7`, projectID, kind, status, keyword, at, after, limit+1)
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

func (op *operation) lookupAgentResourceVersion(projectID string, ref AgentResourceReference, includePlatform, includeSettings bool) (AgentResourceVersionLookup, error) {
	if !validID(ref.ResourceID) || ref.Revision < 1 {
		return AgentResourceVersionLookup{}, invalid("Invalid resource reference")
	}
	return scanAgentResourceVersion(op.row(`SELECT `+agentResourceVersionFields+`CASE WHEN $5 AND v.body_purged_at IS NULL THEN v.settings END`+agentResourceVersionData+`
		WHERE r.id=$1 AND v.revision=$2 AND (`+agentResourceOwner+`=$3 OR ($4 AND r.project_id IS NULL))`,
		ref.ResourceID, ref.Revision, projectID, includePlatform, includeSettings))
}

// resolveAgentResourceVersion reads a fixed platform or same-Project version in
// the caller's transaction. The caller authorizes the target and decides whether
// an archived or revoked version is usable for its specific operation.
func (op *operation) resolveAgentResourceVersion(target Scope, ref AgentResourceReference) (AgentResourceVersionLookup, error) {
	if !target.valid() {
		return AgentResourceVersionLookup{}, invalid("Invalid resource target scope")
	}
	return op.lookupAgentResourceVersion(target.ProjectID, ref, true, true)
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
	_, manageErr := op.agentResourceGrant(projectID, agentResourceManagerRoles...)
	v, err := op.lookupAgentResourceVersion(projectID, AgentResourceReference{r.ResourceID, revision}, false, manageErr == nil)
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
		WHERE r.id=$1 AND `+agentResourceOwner+`=$2 AND ($3::bigint=0 OR v.revision<$3)
		ORDER BY v.revision DESC LIMIT $4`, r.ResourceID, projectID, before, limit+1)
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
		if _, err := op.lookupAgentResourceVersion(projectID, AgentResourceReference{r.ResourceID, revision}, false, false); err != nil {
			return reply{}, err
		}
	}
	return readAgentResourceUsage(op, r.AgentResource, revision, limit, query.Get("cursor"))
}
