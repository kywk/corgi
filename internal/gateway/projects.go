package gateway

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/lib/pq"
)

type Policy struct {
	WorkspaceIDs       []string `json:"workspace_ids"`
	Capabilities       []string `json:"capabilities"`
	Tools              []string `json:"tools"`
	ResourcePools      []string `json:"resource_pools"`
	ModelIDs           []string `json:"model_ids"`
	MaxConcurrency     int      `json:"max_concurrency"`
	ModelRequestBudget int64    `json:"model_request_budget"`
	RateLimitRPS       *int64   `json:"rate_limit_rps,omitempty"`
}

type Project struct {
	ID                    string     `json:"id"`
	Name                  string     `json:"name"`
	Background            string     `json:"background"`
	PolicyVersion         int64      `json:"policy_version"`
	Limits                Policy     `json:"limits"`
	Policy                Policy     `json:"policy"`
	ModelRequestsUsed     int64      `json:"model_requests_used"`
	ModelRequestsReserved int64      `json:"model_requests_reserved"`
	LegacyVisibilityUntil *time.Time `json:"legacy_visibility_until"`
	projectStatusFields
}

func (p Project) legacyVisibilityActive(now time.Time) bool {
	return p.LegacyVisibilityUntil != nil && p.LegacyVisibilityUntil.After(now)
}

type Workspace struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
	Name      string `json:"name"`
	Enabled   bool   `json:"enabled"`
}

type ProjectKey struct {
	ID           string     `json:"id"`
	LineageID    string     `json:"lineage_id"`
	ProjectID    string     `json:"project_id"`
	Name         string     `json:"name"`
	Role         Role       `json:"role"`
	Purpose      string     `json:"purpose"`
	WorkspaceIDs []string   `json:"workspace_ids"`
	CreatedAt    time.Time  `json:"created_at"`
	ExpiresAt    *time.Time `json:"expires_at"`
	RevokedAt    *time.Time `json:"revoked_at"`
	LastUsedAt   *time.Time `json:"last_used_at"`

	SupersedesKeyID *string    `json:"supersedes_key_id"`
	RevokeAfter     *time.Time `json:"revoke_after"`
	keyMetadata
	keyGovernanceProjection
	suspendedAt *time.Time
}

func (g *Gateway) projectRoutes() {
	g.route("GET /v1/admin/projects", adminScopeRead, "", listProjects, workbenchWorkspaceRoute(workbenchSettingsRead, RoleProjectAdmin))
	g.route("POST /v1/admin/projects", RolePlatformAdmin, "project.create", createProject)
	g.route("GET /v1/admin/projects/{project_id}", RoleProjectAdmin, "", getProject, workbenchProjectRoute(workbenchSettingsRead, RoleProjectAdmin))
	g.route("PATCH /v1/admin/projects/{project_id}", RoleProjectAdmin, "project.update", updateProject, workbenchProjectRoute(workbenchProjectWrite, RoleProjectAdmin))
	g.route("PUT /v1/admin/projects/{project_id}/status", RolePlatformAdmin, "project.status.update", setProjectStatus)
	g.route("PUT /v1/admin/projects/{project_id}/legacy-visibility", RolePlatformAdmin, "project.legacy_visibility", setLegacyVisibility)
	g.route("PUT /v1/admin/projects/{project_id}/policy", RoleProjectAdmin, "policy.update", updatePolicy, workbenchProjectRoute(workbenchProjectWrite, RoleProjectAdmin))
	g.route("GET /v1/admin/projects/{project_id}/workspaces", adminScopeRead, "", listWorkspaces, workbenchWorkspaceRoute(workbenchSettingsRead, RoleProjectAdmin))
	g.route("PUT /v1/admin/projects/{project_id}/workspaces/{workspace_id}", RoleProjectAdmin, "workspace.put", putWorkspace, workbenchWorkspaceRoute(workbenchProjectWrite, RoleProjectAdmin))
	keyAccess := workbenchWorkspaceRoute(workbenchKeyIssue, RoleProjectAdmin)
	g.route("GET /v1/admin/projects/{project_id}/keys", RoleProjectAdmin, "", listKeys, keyAccess)
	g.route("POST /v1/admin/projects/{project_id}/keys", RoleProjectAdmin, "key.issue", issueKey, keyAccess)
	g.route("PATCH /v1/admin/projects/{project_id}/keys/{key_id}", RoleProjectAdmin, "key.metadata.update", updateKeyMetadata, keyAccess)
	g.route("POST /v1/admin/projects/{project_id}/keys/{key_id}/rotate", RoleProjectAdmin, "key.rotate", rotateGovernedKey, keyAccess)
	g.route("DELETE /v1/admin/projects/{project_id}/keys/{key_id}", RoleProjectAdmin, "key.revoke", revokeKey, keyAccess)
	g.keySuspensionRoutes()
	g.keyReviewRoutes()
	g.keyRequestRoutes()
	g.keyLeakRoutes()
	g.route("GET /v1/admin/projects/{project_id}/models", RolePlatformAdmin, "", listModels, workbenchProjectRoute(workbenchProviderRead, RoleProjectAdmin, workbenchSettingsRead))
	g.route("PUT /v1/admin/projects/{project_id}/models/{model_id}", RolePlatformAdmin, "model.put", putModel)
	g.route("GET /v1/admin/audit", adminAuditRead, "", listAudit, workbenchWorkspaceRoute(workbenchAuditRead, RoleAuditor))
	g.governanceSettingsRoutes()
}

func normalizePolicy(p *Policy) error {
	if p.MaxConcurrency < 0 || p.ModelRequestBudget < 0 || projectRateLimit(*p) < 0 {
		return invalid("Policy quotas must be non-negative")
	}
	for _, values := range []*[]string{&p.WorkspaceIDs, &p.Capabilities, &p.Tools, &p.ResourcePools, &p.ModelIDs} {
		normalized, err := ids(*values)
		if err != nil {
			return err
		}
		*values = normalized
	}
	return nil
}

func (p Policy) within(ceiling Policy) bool {
	return subset(p.WorkspaceIDs, ceiling.WorkspaceIDs) && subset(p.Capabilities, ceiling.Capabilities) &&
		subset(p.Tools, ceiling.Tools) && subset(p.ResourcePools, ceiling.ResourcePools) &&
		subset(p.ModelIDs, ceiling.ModelIDs) && p.MaxConcurrency <= ceiling.MaxConcurrency &&
		p.ModelRequestBudget <= ceiling.ModelRequestBudget
}

const projectFields = `id,name,background,policy_version,limits,policy,model_used,model_reserved,legacy_visibility_until,status,status_reason,status_changed_at`

func scanProject(row scanner) (Project, error) {
	var p Project
	var limits, policy []byte
	if err := row.Scan(&p.ID, &p.Name, &p.Background, &p.PolicyVersion, &limits, &policy,
		&p.ModelRequestsUsed, &p.ModelRequestsReserved, &p.LegacyVisibilityUntil, &p.Status, &p.StatusReason, &p.StatusChangedAt); err != nil {
		return p, missing(err)
	}
	asUTC(p.LegacyVisibilityUntil)
	asUTC(p.StatusChangedAt)
	if err := json.Unmarshal(limits, &p.Limits); err != nil {
		return p, err
	}
	return p, json.Unmarshal(policy, &p.Policy)
}

func (op *operation) project(id string) (Project, error) {
	return scanProject(op.row("SELECT "+projectFields+" FROM gateway_projects WHERE id=$1", id))
}

func (op *operation) managedProject() (Project, error) {
	id := op.request.PathValue("project_id")
	p, err := op.project(id)
	if err == nil {
		op.event.ProjectID, op.event.PolicyVersion = p.ID, p.PolicyVersion
		err = op.checkProjectManagement(p)
	}
	return p, err
}

type projectMenu struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (op *operation) menuOnly() bool {
	return op.request.URL.Query().Get("view") == "menu" ||
		len(op.adminGrants("", RolePlatformAdmin, RoleProjectAdmin)) == 0
}

func listProjects(op *operation) (reply, error) {
	id, err := op.projectFilter()
	if err != nil {
		return reply{}, err
	}
	args := []any{id}
	allowed := op.scopeFilter("p.id", "", &args)
	filter := " FROM gateway_projects p WHERE ($1='' OR p.id=$1) AND " + allowed + " ORDER BY p.id"
	if op.menuOnly() {
		rows, err := op.rows("SELECT id,name"+filter, args...)
		if err != nil {
			return reply{}, err
		}
		items, err := collect(rows, func(row scanner) (projectMenu, error) {
			var p projectMenu
			err := row.Scan(&p.ID, &p.Name)
			return p, err
		})
		return respond(200, map[string][]projectMenu{"projects": items}), err
	}
	rows, err := op.rows("SELECT "+projectFields+filter, args...)
	if err != nil {
		return reply{}, err
	}
	projects, err := collect(rows, func(row scanner) (any, error) {
		project, err := scanProject(row)
		if err != nil || op.authorize(Scope{ProjectID: project.ID}, RolePlatformAdmin, RoleProjectAdmin) == nil {
			return project, err
		}
		return projectMenu{project.ID, project.Name}, nil
	})
	return respond(200, map[string][]any{"projects": projects}), err
}

func createProject(op *operation) (reply, error) {
	var body struct {
		ID         string `json:"id"`
		Name       string `json:"name"`
		Background string `json:"background"`
		Limits     Policy `json:"limits"`
		Policy     Policy `json:"policy"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	p := Project{ID: body.ID, Name: body.Name, Background: body.Background,
		Limits: body.Limits, Policy: body.Policy, PolicyVersion: 1, projectStatusFields: projectStatusFields{Status: projectActive}}
	if !validID(p.ID) || !validLabel(p.Name, 256) || len(p.Background) > 32768 || strings.ContainsRune(p.Background, 0) {
		return reply{}, invalid("Invalid project id, name or background")
	}
	if p.Policy.RateLimitRPS != nil {
		return reply{}, invalid("rate_limit_rps belongs to Project limits")
	}
	if err := normalizePolicy(&p.Limits); err != nil {
		return reply{}, err
	}
	if err := normalizePolicy(&p.Policy); err != nil {
		return reply{}, err
	}
	if !p.Policy.within(p.Limits) {
		return reply{}, errPolicy
	}
	limits, _ := json.Marshal(p.Limits)
	policy, _ := json.Marshal(p.Policy)
	result, err := op.exec(`INSERT INTO gateway_projects (id,name,background,policy_version,limits,policy)
		VALUES ($1,$2,$3,1,$4,$5) ON CONFLICT (id) DO NOTHING`, p.ID, p.Name, p.Background, limits, policy)
	if err != nil {
		return reply{}, err
	}
	if count, _ := result.RowsAffected(); count == 0 {
		return reply{}, errState
	}
	op.event.ProjectID, op.event.PolicyVersion = p.ID, p.PolicyVersion
	if err := op.initializeProjectResourcePolicy(p.ID); err != nil {
		return reply{}, err
	}
	return respond(201, p), op.recordPolicy(p)
}

func getProject(op *operation) (reply, error) {
	p, err := op.managedProject()
	return respond(200, p), err
}

const maxLegacyVisibility = 180 * 24 * time.Hour

func setLegacyVisibility(op *operation) (reply, error) {
	if _, err := op.managedProject(); err != nil {
		return reply{}, err
	}
	var body struct {
		Until json.RawMessage `json:"until"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	var until *time.Time
	if len(body.Until) == 0 || json.Unmarshal(body.Until, &until) != nil {
		return reply{}, invalid("until must be an RFC 3339 timestamp or null")
	}
	if until != nil {
		value := until.UTC().Truncate(time.Microsecond)
		if !value.After(op.now) || until.After(op.now.Add(maxLegacyVisibility)) {
			return reply{}, invalid("until must be in the next 180 days")
		}
		until = &value
	}
	p, err := scanProject(op.row(`UPDATE gateway_projects SET legacy_visibility_until=$2 WHERE id=$1
		RETURNING `+projectFields, op.request.PathValue("project_id"), until))
	if err != nil {
		return reply{}, err
	}
	op.event.ProjectID, op.event.PolicyVersion = p.ID, p.PolicyVersion
	op.event.ReasonCode = "legacy_visibility_disabled"
	if until != nil {
		op.event.ReasonCode = "legacy_visibility_enabled"
	}
	return respond(200, p), nil
}

func updateProject(op *operation) (reply, error) {
	p, err := op.managedProject()
	if err != nil {
		return reply{}, err
	}
	var body struct {
		Name       *string `json:"name"`
		Background *string `json:"background"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if body.Name != nil {
		p.Name = *body.Name
	}
	if body.Background != nil {
		p.Background = *body.Background
	}
	if !validLabel(p.Name, 256) || len(p.Background) > 32768 || strings.ContainsRune(p.Background, 0) {
		return reply{}, invalid("Invalid project name or background")
	}
	_, err = op.exec(`UPDATE gateway_projects SET name=$2,background=$3 WHERE id=$1`, p.ID, p.Name, p.Background)
	return respond(200, p), err
}

func updatePolicy(op *operation) (reply, error) {
	p, err := op.managedProject()
	if err != nil {
		return reply{}, err
	}
	var body struct {
		ExpectedVersion int64   `json:"expected_version"`
		Policy          *Policy `json:"policy"`
		Limits          *Policy `json:"limits"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if body.ExpectedVersion <= 0 || body.Policy == nil {
		return reply{}, invalid("expected_version and policy are required")
	}
	if body.Policy.RateLimitRPS != nil {
		return reply{}, invalid("rate_limit_rps belongs to Project limits")
	}
	if body.ExpectedVersion != p.PolicyVersion {
		return reply{}, errVersion
	}
	if body.Limits != nil {
		if op.actor.Role != RolePlatformAdmin {
			return reply{}, errForbidden
		}
		if body.Limits.RateLimitRPS == nil {
			body.Limits.RateLimitRPS = p.Limits.RateLimitRPS
		}
		p.Limits = *body.Limits
	}
	p.Policy = *body.Policy
	if err := normalizePolicy(&p.Policy); err != nil {
		return reply{}, err
	}
	if err := normalizePolicy(&p.Limits); err != nil {
		return reply{}, err
	}
	if !p.Policy.within(p.Limits) {
		return reply{}, errPolicy
	}
	p.PolicyVersion++
	limits, _ := json.Marshal(p.Limits)
	policy, _ := json.Marshal(p.Policy)
	if _, err := op.exec(`UPDATE gateway_projects SET policy_version=$2,limits=$3,policy=$4 WHERE id=$1`,
		p.ID, p.PolicyVersion, limits, policy); err != nil {
		return reply{}, err
	}
	op.event.PolicyVersion = p.PolicyVersion
	if err := op.recordPolicy(p); err != nil {
		return reply{}, err
	}
	return respond(200, p), op.expire()
}

func (op *operation) recordPolicy(p Project) error {
	limits, _ := json.Marshal(p.Limits)
	policy, _ := json.Marshal(p.Policy)
	_, err := op.exec(`INSERT INTO gateway_policy_versions (project_id,version,limits,policy)
		VALUES ($1,$2,$3,$4)`, p.ID, p.PolicyVersion, limits, policy)
	return err
}

func scanWorkspace(row scanner) (Workspace, error) {
	var w Workspace
	err := row.Scan(&w.ID, &w.ProjectID, &w.Name, &w.Enabled)
	return w, missing(err)
}

type workspaceMenu struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
	Name      string `json:"name"`
}

func listWorkspaces(op *operation) (reply, error) {
	projectID := op.request.PathValue("project_id")
	if !op.projectVisible(projectID) {
		return reply{}, errNotFound
	}
	var found string
	if err := op.row("SELECT id FROM gateway_projects WHERE id=$1", projectID).Scan(&found); err != nil {
		return reply{}, missing(err)
	}
	args := []any{projectID}
	allowed := op.scopeFilter("w.project_id", "w.id", &args)
	filter := " FROM gateway_workspaces w WHERE w.project_id=$1 AND " + allowed + " ORDER BY w.id"
	if op.menuOnly() {
		rows, err := op.rows("SELECT id,project_id,name"+filter, args...)
		if err != nil {
			return reply{}, err
		}
		items, err := collect(rows, func(row scanner) (workspaceMenu, error) {
			var w workspaceMenu
			err := row.Scan(&w.ID, &w.ProjectID, &w.Name)
			return w, err
		})
		return respond(200, map[string][]workspaceMenu{"workspaces": items}), err
	}
	rows, err := op.rows("SELECT id,project_id,name,enabled"+filter, args...)
	if err != nil {
		return reply{}, err
	}
	workspaces, err := collect(rows, func(row scanner) (any, error) {
		w, err := scanWorkspace(row)
		if err != nil || op.authorize(Scope{w.ProjectID, w.ID}, RolePlatformAdmin, RoleProjectAdmin) == nil {
			return w, err
		}
		return workspaceMenu{w.ID, w.ProjectID, w.Name}, nil
	})
	return respond(200, map[string][]any{"workspaces": workspaces}), err
}

func putWorkspace(op *operation) (reply, error) {
	p, err := op.managedProject()
	if err != nil {
		return reply{}, err
	}
	id := op.request.PathValue("workspace_id")
	var body struct {
		Name    string `json:"name"`
		Enabled *bool  `json:"enabled"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if !validID(id) || !validLabel(body.Name, 256) || body.Enabled == nil {
		return reply{}, invalid("Invalid workspace id, name or enabled state")
	}
	if op.actor.Role != RolePlatformAdmin && !slices.Contains(p.Limits.WorkspaceIDs, id) {
		return reply{}, errNotFound
	}
	op.event.WorkspaceID = id
	createOnly := op.request.Header.Get("If-None-Match") == "*"
	w, err := scanWorkspace(op.row(`INSERT INTO gateway_workspaces (id,project_id,name,enabled) VALUES ($1,$2,$3,$4)
		ON CONFLICT (project_id,id) DO UPDATE SET name=excluded.name,enabled=excluded.enabled
		WHERE NOT $5 RETURNING id,project_id,name,enabled`, id, p.ID, body.Name, *body.Enabled, createOnly))
	if createOnly && err == errNotFound {
		return reply{}, errAlreadyExists
	}
	if err != nil {
		return reply{}, err
	}
	return respond(200, w), op.expire()
}

func (op *operation) workspace(id string, cleanup bool) (Project, error) {
	if !slices.Contains(op.actor.WorkspaceIDs, id) {
		return Project{}, errNotFound
	}
	p, err := op.project(op.actor.ProjectID)
	if err != nil {
		return p, err
	}
	var enabled bool
	if err := op.row(`SELECT enabled FROM gateway_workspaces WHERE project_id=$1 AND id=$2`, p.ID, id).Scan(&enabled); err != nil {
		return p, missing(err)
	}
	if !cleanup && (!enabled || !slices.Contains(p.Policy.WorkspaceIDs, id)) {
		return p, errNotFound
	}
	op.event.WorkspaceID, op.event.PolicyVersion = id, p.PolicyVersion
	return p, nil
}

const keyFields = `id,COALESCE(lineage_id,id),project_id,name,role,purpose,workspace_ids,created_at,expires_at,revoked_at,last_used_at,supersedes_key_id,revoke_after` + keyMetadataFields + `,suspended_at,suspended_reason,rate_limit_rps,max_concurrency,handover_state`

func scanKey(row scanner) (ProjectKey, error) {
	var k ProjectKey
	err := row.Scan(&k.ID, &k.LineageID, &k.ProjectID, &k.Name, &k.Role, &k.Purpose, pq.Array(&k.WorkspaceIDs),
		&k.CreatedAt, &k.ExpiresAt, &k.RevokedAt, &k.LastUsedAt, &k.SupersedesKeyID, &k.RevokeAfter,
		&k.Environment, &k.OwnerActorID, &k.OwningTeam, &k.Description, &k.suspendedAt, &k.SuspendedReason,
		&k.RateLimitRPS, &k.MaxConcurrency, &k.HandoverState)
	asUTC(&k.CreatedAt)
	asUTC(k.ExpiresAt)
	asUTC(k.RevokedAt)
	asUTC(k.LastUsedAt)
	asUTC(k.RevokeAfter)
	return k, missing(err)
}

func listKeys(op *operation) (reply, error) {
	p, err := op.managedProject()
	if err != nil {
		return reply{}, err
	}
	rows, err := op.rows("SELECT "+keyFields+" FROM gateway_keys WHERE project_id=$1 ORDER BY created_at,id", p.ID)
	if err != nil {
		return reply{}, err
	}
	keys, err := collect(rows, op.scanKey)
	if err == nil && op.authorize(Scope{ProjectID: p.ID}) != nil {
		keys = slices.DeleteFunc(keys, func(key ProjectKey) bool { return op.authorizeKeyWorkspaces(key) != nil })
	}
	return respond(200, map[string][]ProjectKey{"keys": keys}), err
}

func issueKey(op *operation) (reply, error) {
	p, err := op.managedProject()
	if err != nil {
		return reply{}, err
	}
	var body struct {
		Name         string     `json:"name"`
		Role         Role       `json:"role"`
		WorkspaceIDs []string   `json:"workspace_ids"`
		ExpiresAt    *time.Time `json:"expires_at"`
		keyMetadataInput
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if body.Role == "" {
		body.Role = RoleProject
	}
	if !validLabel(body.Name, 256) || (body.Role != RoleProject && body.Role != RoleProjectAdmin) {
		return reply{}, invalid("Invalid key name or role")
	}
	if body.Role == RoleProjectAdmin && op.authorize(Scope{ProjectID: p.ID}, RolePlatformAdmin) != nil {
		return reply{}, errForbidden
	}
	workspaces, err := ids(body.WorkspaceIDs)
	if err != nil {
		return reply{}, err
	}
	key := ProjectKey{ProjectID: p.ID, Name: body.Name, Role: body.Role, WorkspaceIDs: workspaces}
	if err := op.authorizeKeyWorkspaces(key); err != nil {
		return reply{}, err
	}
	return op.issueKeyWithMetadata(p, key, body.keyMetadataInput, body.ExpiresAt)
}

func (op *operation) authorizeKeyWorkspaces(key ProjectKey) error {
	if op.authorize(Scope{ProjectID: key.ProjectID}) == nil {
		return nil
	}
	if key.Role != RoleProject || len(key.WorkspaceIDs) != 1 {
		return errNotFound
	}
	// Each confirmed legacy pair represents one canonical consumer Project.
	if !slices.ContainsFunc(op.workbenchGrants, func(grant Grant) bool {
		return grant.Scope.covers(Scope{key.ProjectID, key.WorkspaceIDs[0]})
	}) {
		return errNotFound
	}
	return nil
}

func (op *operation) manageKey() (Project, ProjectKey, error) {
	p, err := op.managedProject()
	if err != nil {
		return p, ProjectKey{}, err
	}
	key, err := op.scanKey(op.row("SELECT "+keyFields+" FROM gateway_keys WHERE project_id=$1 AND id=$2",
		p.ID, op.request.PathValue("key_id")))
	if err == nil {
		err = op.authorizeKeyWorkspaces(key)
	}
	if err == nil && key.Role == RoleProjectAdmin && op.authorize(Scope{ProjectID: p.ID}, RolePlatformAdmin) != nil {
		err = errForbidden
	}
	if err == nil {
		err = p.checkWritable()
	}
	return p, key, err
}

func (op *operation) saveKey(p Project, key ProjectKey, expiry *time.Time) (reply, error) {
	if err := p.checkWritable(); err != nil {
		return reply{}, err
	}
	if key.SupersedesKeyID != nil && !key.keyMetadata.complete() {
		return reply{}, &apiError{409, "metadata_required", "Credential metadata is required"}
	}
	if !subset(key.WorkspaceIDs, p.Limits.WorkspaceIDs) {
		return reply{}, errPolicy
	}
	if (key.Role == RoleProject && len(key.WorkspaceIDs) == 0) ||
		(key.Role == RoleProjectAdmin && len(key.WorkspaceIDs) != 0) {
		return reply{}, invalid("Consumer keys require workspace_ids and admin keys use project scope")
	}
	var count int
	if err := op.row(`SELECT count(*) FROM gateway_workspaces WHERE project_id=$1 AND id=ANY($2)`,
		p.ID, pq.Array(key.WorkspaceIDs)).Scan(&count); err != nil {
		return reply{}, err
	}
	if count != len(key.WorkspaceIDs) {
		return reply{}, errNotFound
	}
	expiresAt, err := credentialExpiry(op.now, expiry)
	if err != nil {
		return reply{}, err
	}
	id, err := randomID("key-")
	if err != nil {
		return reply{}, err
	}
	if key.LineageID == "" {
		key.LineageID = id
	}
	token, err := newProjectKeyToken()
	if err != nil {
		return reply{}, err
	}
	key, err = op.scanKey(op.row(`INSERT INTO gateway_keys (id,project_id,name,role,workspace_ids,token_hash,created_at,expires_at,lineage_id,supersedes_key_id,token_format,
		environment,owner_actor_id,owning_team,description,rate_limit_rps,max_concurrency)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17) RETURNING `+keyFields, id, key.ProjectID, key.Name, key.Role,
		pq.Array(key.WorkspaceIDs), tokenHash(token), op.now, expiresAt, key.LineageID, key.SupersedesKeyID, projectKeyFormatV2,
		key.Environment, key.OwnerActorID, key.OwningTeam, key.Description, key.RateLimitRPS, key.MaxConcurrency))
	if err != nil {
		return reply{}, err
	}
	op.event.CredentialID = key.ID
	return respond(201, struct {
		Key   ProjectKey `json:"key"`
		Token string     `json:"token"`
	}{key, token}), nil
}

func revokeKey(op *operation) (reply, error) {
	_, key, err := op.manageKey()
	if err != nil {
		return reply{}, err
	}
	if _, err := op.revokeProjectKey(key, "revoked"); err != nil {
		return reply{}, err
	}
	op.event.CredentialID, op.event.ReasonCode = key.ID, "revoked"
	return respond(204, nil), op.expire()
}

func nilID(id string) any {
	if id == "" {
		return nil
	}
	return id
}
