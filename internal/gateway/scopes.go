package gateway

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"
)

// Workspace ⊃ Project is the only scope model. Every scoped row is owned by
// (workspace_id, project_id); a Project ID is unique only within its Workspace.
//
// Entry points for other domains:
//
//	op.project(ws, p)                      load a Project by its full scope (404 when the pair does not exist)
//	op.workspaceRecord(ws)                 load a Workspace
//	op.resolveScope(scope)                 verify that a scope exists (Project requires its Workspace)
//	op.authorizeScope(action, ws, p)       authorize a Workbench action on a scope and verify it exists
//	op.authorizedProject(action, ws, p)    authorizeScope followed by op.project
//	op.visibleWorkspaces(action)           Workspaces on which the actor holds the action

const (
	workspaceActive   = "active"
	workspaceArchived = "archived"
)

type WorkspaceRecord struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
}

type workspaceMenu struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type projectMenu struct {
	ID          string `json:"id"`
	WorkspaceID string `json:"workspace_id"`
	Name        string `json:"name"`
}

func (g *Gateway) scopeRoutes() {
	const w = "/v1/admin/workspaces/{workspace_id}"
	const p = w + "/projects/{project_id}"
	g.route("GET /v1/admin/workspaces", adminSession, "", listWorkspaces)
	g.route("POST /v1/admin/workspaces", adminSession, "workspace.create", createWorkspace)
	g.route("GET "+w, adminSession, "", getWorkspace)
	g.route("PATCH "+w, adminSession, "workspace.update", updateWorkspace)
	g.route("PUT "+w+"/status", adminSession, "workspace.status.update", setWorkspaceStatus)
	g.route("GET "+w+"/projects", adminSession, "", listProjects)
	g.route("POST "+w+"/projects", adminSession, "project.create", createProject)
	g.route("GET "+p, adminSession, "", getProject)
	g.route("PATCH "+p, adminSession, "project.update", updateProject)
}

// resolveScope checks that the scope exists. A Project ID is ambiguous without
// its Workspace, so a Project scope must name both.
func (op *operation) resolveScope(scope workbenchScope) (workbenchScope, error) {
	if scope == (workbenchScope{}) {
		return scope, nil
	}
	if !scope.valid() || scope.WorkspaceID == "" {
		return scope, errNotFound
	}
	var found string
	if scope.ProjectID != "" {
		err := op.row(`SELECT id FROM gateway_projects WHERE workspace_id=$1 AND id=$2`,
			scope.WorkspaceID, scope.ProjectID).Scan(&found)
		return scope, missing(err)
	}
	err := op.row(`SELECT id FROM gateway_workspaces WHERE id=$1`, scope.WorkspaceID).Scan(&found)
	return scope, missing(err)
}

// requireExistingScope returns 404 unless the (workspace_id, project_id) pair exists.
func (op *operation) requireExistingScope(scope Scope) error {
	if scope == (Scope{}) {
		return nil
	}
	_, err := op.resolveScope(workbenchScope{WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID})
	return err
}

// authorizeScope returns 403 when the actor lacks the action anywhere, and 404
// when the scope is missing or outside the actor's assignments.
func (op *operation) authorizeScope(action, workspaceID, projectID string) error {
	_, err := decideWorkbench(op.actor.workbenchAssignments, action, workbenchScope{WorkspaceID: workspaceID, ProjectID: projectID},
		op.legacyGlobalWorkbenchAction(action), op.resolveScope)
	return err
}

func (op *operation) authorizedProject(action, workspaceID, projectID string) (Project, error) {
	if err := op.authorizeScope(action, workspaceID, projectID); err != nil {
		return Project{}, err
	}
	return op.project(workspaceID, projectID)
}

// visibleWorkspaces reports whether the actor holds the action globally or, if
// not, the Workspaces on which it holds it.
func (op *operation) visibleWorkspaces(action string) (all bool, ids []string) {
	if op.legacyGlobalWorkbenchAction(action) {
		return true, nil
	}
	for _, a := range op.actor.workbenchAssignments {
		if !a.allows(action) {
			continue
		}
		if a.Scope.WorkspaceID == "" {
			return true, nil
		}
		if !slices.Contains(ids, a.Scope.WorkspaceID) {
			ids = append(ids, a.Scope.WorkspaceID)
		}
	}
	return false, ids
}

// scopeFilterSQL restricts a query to the Workspaces returned by visibleWorkspaces.
func (op *operation) scopeFilterSQL(action, column string, args *[]any) string {
	all, ids := op.visibleWorkspaces(action)
	if all {
		return "TRUE"
	}
	if len(ids) == 0 {
		return "FALSE"
	}
	*args = append(*args, pq.Array(ids))
	return column + "=ANY($" + strconv.Itoa(len(*args)) + "::text[])"
}

func (op *operation) workspaceRecord(id string) (WorkspaceRecord, error) {
	return scanWorkspace(op.row(`SELECT `+workspaceFields+` FROM gateway_workspaces WHERE id=$1`, id))
}

const workspaceFields = `id,name,status,created_at`

func scanWorkspace(row scanner) (WorkspaceRecord, error) {
	var w WorkspaceRecord
	err := row.Scan(&w.ID, &w.Name, &w.Status, &w.CreatedAt)
	asUTC(&w.CreatedAt)
	return w, missing(err)
}

func (op *operation) menuView() bool {
	return op.request.URL.Query().Get("view") == "menu"
}

func listWorkspaces(op *operation) (reply, error) {
	args := []any{}
	filter := op.scopeFilterSQL(workbenchSettingsRead, "id", &args)
	if op.menuView() {
		rows, err := op.rows(`SELECT id,name FROM gateway_workspaces WHERE `+filter+` ORDER BY id`, args...)
		if err != nil {
			return reply{}, err
		}
		items, err := collect(rows, func(row scanner) (workspaceMenu, error) {
			var w workspaceMenu
			return w, row.Scan(&w.ID, &w.Name)
		})
		return respond(http.StatusOK, map[string][]workspaceMenu{"workspaces": items}), err
	}
	rows, err := op.rows(`SELECT `+workspaceFields+` FROM gateway_workspaces WHERE `+filter+` ORDER BY id`, args...)
	if err != nil {
		return reply{}, err
	}
	items, err := collect(rows, scanWorkspace)
	return respond(http.StatusOK, map[string][]WorkspaceRecord{"workspaces": items}), err
}

func createWorkspace(op *operation) (reply, error) {
	if err := op.authorizeScope(workbenchProjectWrite, "", ""); err != nil {
		return reply{}, err
	}
	var body struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if !validID(body.ID) || !validLabel(body.Name, 256) {
		return reply{}, invalid("Invalid workspace id or name")
	}
	op.event.WorkspaceID = body.ID
	w, err := scanWorkspace(op.row(`INSERT INTO gateway_workspaces (id,name) VALUES ($1,$2)
		ON CONFLICT (id) DO NOTHING RETURNING `+workspaceFields, body.ID, body.Name))
	if err == errNotFound {
		return reply{}, errState
	}
	return respond(http.StatusCreated, w), err
}

func (op *operation) pathWorkspace(action string) (WorkspaceRecord, error) {
	id := op.request.PathValue("workspace_id")
	if err := op.authorizeScope(action, id, ""); err != nil {
		return WorkspaceRecord{}, err
	}
	op.event.WorkspaceID = id
	return op.workspaceRecord(id)
}

func getWorkspace(op *operation) (reply, error) {
	w, err := op.pathWorkspace(workbenchSettingsRead)
	return respond(http.StatusOK, w), err
}

func updateWorkspace(op *operation) (reply, error) {
	w, err := op.pathWorkspace(workbenchProjectWrite)
	if err != nil {
		return reply{}, err
	}
	var body struct {
		Name *string `json:"name"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if body.Name != nil {
		w.Name = *body.Name
	}
	if !validLabel(w.Name, 256) {
		return reply{}, invalid("Invalid workspace name")
	}
	if w.Status == workspaceArchived {
		return reply{}, errState
	}
	_, err = op.exec(`UPDATE gateway_workspaces SET name=$2 WHERE id=$1`, w.ID, w.Name)
	return respond(http.StatusOK, w), err
}

// Archiving a Workspace needs a platform-level grant and an explicit reason.
// Its Projects must already be archived, which revokes their Keys.
func setWorkspaceStatus(op *operation) (reply, error) {
	id := op.request.PathValue("workspace_id")
	if err := op.authorizeScope(workbenchProjectWrite, "", ""); err != nil {
		return reply{}, err
	}
	if err := op.authorizeScope(workbenchProjectWrite, id, ""); err != nil {
		return reply{}, err
	}
	var body struct {
		Status string `json:"status"`
		Reason string `json:"reason"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	body.Reason = strings.TrimSpace(body.Reason)
	if body.Reason == "" || strings.ContainsRune(body.Reason, 0) || len(body.Reason) > 1024 {
		return reply{}, invalid("A reason is required")
	}
	if body.Status != workspaceActive && body.Status != workspaceArchived {
		return reply{}, invalid("Invalid Workspace status")
	}
	op.event.WorkspaceID = id
	op.event.ReasonCode, op.event.Reason = body.Status, body.Reason
	w, err := op.workspaceRecord(id)
	if err != nil {
		return reply{}, err
	}
	if w.Status == body.Status {
		op.event.Action = ""
		return respond(http.StatusOK, w), nil
	}
	if body.Status == workspaceArchived {
		var open bool
		if err := op.row(`SELECT EXISTS (SELECT 1 FROM gateway_projects WHERE workspace_id=$1 AND status<>'archived')`, id).Scan(&open); err != nil {
			return reply{}, err
		}
		if open {
			return reply{}, errState
		}
	}
	w, err = scanWorkspace(op.row(`UPDATE gateway_workspaces SET status=$2 WHERE id=$1 RETURNING `+workspaceFields, id, body.Status))
	return respond(http.StatusOK, w), err
}

const projectFields = `workspace_id,id,name,background,policy_version,limits,policy,model_used,model_reserved,status,status_reason,status_changed_at,created_at`

func scanProject(row scanner) (Project, error) {
	var p Project
	var limits, policy []byte
	if err := row.Scan(&p.WorkspaceID, &p.ID, &p.Name, &p.Background, &p.PolicyVersion, &limits, &policy,
		&p.ModelRequestsUsed, &p.ModelRequestsReserved, &p.Status, &p.StatusReason, &p.StatusChangedAt, &p.CreatedAt); err != nil {
		return p, missing(err)
	}
	asUTC(p.StatusChangedAt)
	asUTC(&p.CreatedAt)
	if err := json.Unmarshal(limits, &p.Limits); err != nil {
		return p, err
	}
	return p, json.Unmarshal(policy, &p.Policy)
}

// project loads a Project by its full scope. It does not authorize.
func (op *operation) project(workspaceID, projectID string) (Project, error) {
	return scanProject(op.row("SELECT "+projectFields+" FROM gateway_projects WHERE workspace_id=$1 AND id=$2",
		workspaceID, projectID))
}

// managedProject loads the Project named by the route's path values.
func (op *operation) managedProject() (Project, error) {
	p, err := op.project(op.request.PathValue("workspace_id"), op.request.PathValue("project_id"))
	if err == nil {
		op.event.WorkspaceID, op.event.ProjectID, op.event.PolicyVersion = p.WorkspaceID, p.ID, p.PolicyVersion
		err = op.checkProjectManagement(p)
	}
	return p, err
}

// pathProject authorizes the action on the route's scope and loads its Project.
func (op *operation) pathProject(action string) (Project, error) {
	p, err := op.authorizedProject(action, op.request.PathValue("workspace_id"), op.request.PathValue("project_id"))
	if err == nil {
		op.event.WorkspaceID, op.event.ProjectID, op.event.PolicyVersion = p.WorkspaceID, p.ID, p.PolicyVersion
	}
	return p, err
}

func listProjects(op *operation) (reply, error) {
	workspaceID := op.request.PathValue("workspace_id")
	if err := op.authorizeScope(workbenchSettingsRead, workspaceID, ""); err != nil {
		return reply{}, err
	}
	if op.menuView() {
		rows, err := op.rows(`SELECT id,workspace_id,name FROM gateway_projects WHERE workspace_id=$1 ORDER BY id`, workspaceID)
		if err != nil {
			return reply{}, err
		}
		items, err := collect(rows, func(row scanner) (projectMenu, error) {
			var p projectMenu
			return p, row.Scan(&p.ID, &p.WorkspaceID, &p.Name)
		})
		return respond(http.StatusOK, map[string][]projectMenu{"projects": items}), err
	}
	rows, err := op.rows(`SELECT `+projectFields+` FROM gateway_projects WHERE workspace_id=$1 ORDER BY id`, workspaceID)
	if err != nil {
		return reply{}, err
	}
	items, err := collect(rows, scanProject)
	return respond(http.StatusOK, map[string][]Project{"projects": items}), err
}

func createProject(op *operation) (reply, error) {
	workspaceID := op.request.PathValue("workspace_id")
	if err := op.authorizeScope(workbenchProjectWrite, workspaceID, ""); err != nil {
		return reply{}, err
	}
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
	p := Project{WorkspaceID: workspaceID, ID: body.ID, Name: body.Name, Background: body.Background,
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
	workspace, err := op.workspaceRecord(workspaceID)
	if err != nil {
		return reply{}, err
	}
	if workspace.Status != workspaceActive {
		return reply{}, errState
	}
	limits, _ := json.Marshal(p.Limits)
	policy, _ := json.Marshal(p.Policy)
	created, err := scanProject(op.row(`INSERT INTO gateway_projects (workspace_id,id,name,background,policy_version,limits,policy)
		VALUES ($1,$2,$3,$4,1,$5,$6) ON CONFLICT (workspace_id,id) DO NOTHING RETURNING `+projectFields,
		p.WorkspaceID, p.ID, p.Name, p.Background, limits, policy))
	if err == errNotFound {
		return reply{}, errState
	}
	if err != nil {
		return reply{}, err
	}
	op.event.WorkspaceID, op.event.ProjectID, op.event.PolicyVersion = created.WorkspaceID, created.ID, created.PolicyVersion
	return respond(http.StatusCreated, created), op.recordPolicy(created)
}

func getProject(op *operation) (reply, error) {
	p, err := op.pathProject(workbenchSettingsRead)
	return respond(http.StatusOK, p), err
}

func updateProject(op *operation) (reply, error) {
	p, err := op.pathProject(workbenchProjectWrite)
	if err != nil {
		return reply{}, err
	}
	if err := p.checkWritable(); err != nil {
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
	_, err = op.exec(`UPDATE gateway_projects SET name=$3,background=$4 WHERE workspace_id=$1 AND id=$2`,
		p.WorkspaceID, p.ID, p.Name, p.Background)
	return respond(http.StatusOK, p), err
}

func (op *operation) recordPolicy(p Project) error {
	limits, _ := json.Marshal(p.Limits)
	policy, _ := json.Marshal(p.Policy)
	_, err := op.exec(`INSERT INTO gateway_policy_versions (workspace_id,project_id,version,limits,policy)
		VALUES ($1,$2,$3,$4,$5)`, p.WorkspaceID, p.ID, p.PolicyVersion, limits, policy)
	return err
}

func validWorkbenchScope(scope Scope) bool {
	return validID(scope.ProjectID) && validID(scope.WorkspaceID)
}

// WorkbenchConsumerIdentity is supplied by trusted code after verifying a
// credential and its user. Scope is the canonical pair fixed by the Key
// SourceKeyID.
type WorkbenchConsumerIdentity struct {
	Scope       Scope
	SourceKeyID string
	UserID      string
}

// workbenchConsumerScope verifies that the Key is live and belongs to the
// identity's Project, then loads that Project. Ticket 06 replaces the
// dispatch callers with the Key's own (workspace_id, project_id).
func (op *operation) workbenchConsumerScope(identity WorkbenchConsumerIdentity) (Scope, Project, error) {
	if !validID(identity.SourceKeyID) || !validID(identity.UserID) {
		return Scope{}, Project{}, errUnauthenticated
	}
	if !validWorkbenchScope(identity.Scope) {
		return Scope{}, Project{}, errNotFound
	}
	var live bool
	if err := op.row(`SELECT EXISTS (SELECT 1 FROM gateway_keys WHERE id=$1 AND workspace_id=$2 AND project_id=$3
		AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>$4))`,
		identity.SourceKeyID, identity.Scope.WorkspaceID, identity.Scope.ProjectID, op.now).Scan(&live); err != nil {
		return Scope{}, Project{}, err
	}
	if !live {
		return Scope{}, Project{}, errUnauthenticated
	}
	op.actor.Identity = Identity{Role: RoleProject, ProjectID: identity.Scope.WorkspaceID,
		WorkspaceIDs: []string{identity.Scope.ProjectID}, UserID: identity.UserID}
	p, err := op.project(identity.Scope.WorkspaceID, identity.Scope.ProjectID)
	return identity.Scope, p, err
}
