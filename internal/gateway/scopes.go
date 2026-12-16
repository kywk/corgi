package gateway

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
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
//	op.authorizedProject(action, ws, p)    authorizeScope followed by op.currentProject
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
	Status      string  `json:"status,omitempty"`
	Slug        *string `json:"slug"`
	ID          string  `json:"id"`
	WorkspaceID string  `json:"workspace_id"`
	Name        string  `json:"name"`
}

const projectListAction = workbenchProjectWrite + " or " + workbenchSettingsRead
const workspaceCreateAction = "workspace.create"

func (g *Gateway) scopeRoutes() {
	const w = "/v1/admin/workspaces/{workspace_id}"
	const p = w + "/projects/{project_id}"
	g.route("GET /v1/admin/workspaces", gateSession, "", listWorkspaces)
	g.route("POST /v1/admin/workspaces", gateSession, workspaceCreateAction, createWorkspace)
	g.route("GET "+w, gateSession, "", getWorkspace)
	g.route("PATCH "+w, gateSession, "workspace.update", updateWorkspace)
	g.route("PUT "+w+"/status", gateSession, "workspace.status.update", setWorkspaceStatus)
	g.route("GET "+w+"/projects", projectListAction, "", listProjects)
	g.route("POST "+w+"/projects", workbenchProjectWrite, "project.create", createProject)
	g.route("GET "+p, gateSession, "", getProject)
	g.route("GET "+p+"/setup", workbenchSettingsRead, "", getProjectSetup)
	g.route("PUT "+p+"/setup", workbenchProjectWrite, "project.setup.update", updateProjectSetup)
	g.route("PATCH "+p, gateSession, "project.update", updateProject)
}

// authorizeScope returns 403 when the actor lacks the action anywhere, and 404
// when the scope is missing or outside the actor's assignments.
func (op *operation) authorizeScope(action, workspaceID, projectID string) error {
	return op.authorize(Gate(action), Scope{WorkspaceID: workspaceID, ProjectID: projectID})
}

func (op *operation) authorizedProject(action, workspaceID, projectID string) (Project, error) {
	if err := op.authorizeScope(action, workspaceID, projectID); err != nil {
		return Project{}, err
	}
	return op.currentProject(workspaceID, projectID)
}

// visibleWorkspaces reports whether the actor holds the action globally or, if
// not, the Workspaces on which it holds it.
func (op *operation) visibleWorkspaces(action string) (all bool, ids []string) {
	return op.allowedWorkspaces(Gate(action).actions())
}

// scopeFilterSQL filters Workspace rows, whose Project ID is empty.
func (op *operation) scopeFilterSQL(action, column string, args *[]any) string {
	return op.scopeFilter(Gate(action), args, column, "''")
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
	if err := op.authorizeScope(workbenchWorkspaceWrite, "", ""); err != nil {
		return reply{}, err
	}
	var body struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	w, err := op.createWorkspaceRecord(body.ID, body.Name)
	return respond(http.StatusCreated, w), err
}

// createWorkspaceRecord is shared by the Workspace API and Rudy confirmation.
// Both entry points require workspace.write at platform scope before calling it.
func (op *operation) createWorkspaceRecord(id, name string) (WorkspaceRecord, error) {
	if !validID(id) || !validLabel(name, 256) {
		return WorkspaceRecord{}, invalid("Invalid workspace id or name")
	}
	op.event.WorkspaceID = id
	w, err := scanWorkspace(op.row(`INSERT INTO gateway_workspaces (id,name) VALUES ($1,$2)
		ON CONFLICT (id) DO NOTHING RETURNING `+workspaceFields, id, name))
	if err == errNotFound {
		return WorkspaceRecord{}, errState
	}
	return w, err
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
	w, err := op.pathWorkspace(workbenchWorkspaceWrite)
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

// Only a superadmin changes a Workspace status, with an explicit reason.
// Its Projects must already be archived, which disables their grants.
func setWorkspaceStatus(op *operation) (reply, error) {
	id := op.request.PathValue("workspace_id")
	if err := op.authorizeScope(workbenchWorkspaceWrite, id, ""); err != nil {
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
		if err := op.row(`SELECT EXISTS (SELECT 1 FROM gateway_projects WHERE workspace_id=$1 AND status<>'archived' AND `+currentProjectFilter+`)`, id).Scan(&open); err != nil {
			return reply{}, err
		}
		if open {
			return reply{}, errState
		}
	}
	w, err = scanWorkspace(op.row(`UPDATE gateway_workspaces SET status=$2 WHERE id=$1 RETURNING `+workspaceFields, id, body.Status))
	return respond(http.StatusOK, w), err
}

const projectFields = `workspace_id,id,name,background,policy_version,limits,policy,model_used,model_reserved,status,status_reason,status_changed_at,created_at,slug,
 (SELECT availability_revision FROM gateway_workspaces WHERE id=gateway_projects.workspace_id),is_subproject`

func scanProject(row scanner) (Project, error) {
	var p Project
	var limits, policy []byte
	if err := row.Scan(&p.WorkspaceID, &p.ID, &p.Name, &p.Background, &p.PolicyVersion, &limits, &policy,
		&p.ModelRequestsUsed, &p.ModelRequestsReserved, &p.Status, &p.StatusReason, &p.StatusChangedAt, &p.CreatedAt, &p.Slug, &p.Revision, &p.subproject); err != nil {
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

// Keep project() available for accepted tasks and other historical records.
const currentProjectFilter = `(NOT is_subproject OR EXISTS (
 SELECT FROM gateway_subprojects s
 JOIN gateway_subproject_epochs e ON (e.project_id,e.epoch,e.workspace_id)=(s.project_id,s.epoch,s.workspace_id)
 WHERE (s.workspace_id,s.project_id)=(gateway_projects.workspace_id,gateway_projects.id) AND e.ended_at IS NULL))`

func (op *operation) currentProject(workspaceID, projectID string) (Project, error) {
	return scanProject(op.row("SELECT "+projectFields+" FROM gateway_projects WHERE workspace_id=$1 AND id=$2 AND "+currentProjectFilter, workspaceID, projectID))
}

// managedProject loads the Project named by the route's path values.
func (op *operation) managedProject() (Project, error) {
	p, err := op.currentProject(op.request.PathValue("workspace_id"), op.request.PathValue("project_id"))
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
	if err := op.authorizeScope(projectListAction, workspaceID, ""); err != nil {
		return reply{}, err
	}
	args := []any{workspaceID}
	filter := op.scopeFilter(projectListAction, &args, "workspace_id", "id")
	from := ` FROM gateway_projects WHERE workspace_id=$1 AND ` + currentProjectFilter + ` AND ` + filter + ` ORDER BY id`
	menu := op.menuView()
	if menu || len(op.assignmentsFor([]string{workbenchProjectWrite}, Scope{WorkspaceID: workspaceID})) == 0 {
		rows, err := op.rows(`SELECT id,workspace_id,name,slug,status`+from, args...)
		if err != nil {
			return reply{}, err
		}
		items, err := collect(rows, func(row scanner) (projectMenu, error) {
			var p projectMenu
			err := row.Scan(&p.ID, &p.WorkspaceID, &p.Name, &p.Slug, &p.Status)
			if menu {
				p.Status = ""
			}
			return p, err
		})
		return respond(http.StatusOK, map[string][]projectMenu{"projects": items}), err
	}
	rows, err := op.rows(`SELECT `+projectFields+from, args...)
	if err != nil {
		return reply{}, err
	}
	items, err := collect(rows, scanProject)
	return respond(http.StatusOK, map[string][]Project{"projects": items}), err
}

// resolveProjectRef is for consumer lookup after identifying the Workspace.
// Management and internal lookups continue to require a canonical ID.
func (op *operation) resolveProjectRef(workspaceID, ref string) (Project, error) {
	return scanProject(op.row("SELECT "+projectFields+" FROM gateway_projects WHERE workspace_id=$1 AND (id=$2 OR slug=$2) AND "+currentProjectFilter, workspaceID, ref))
}

var projectSlugPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

func equalProjectSlugs(a, b *string) bool {
	return a == b || a != nil && b != nil && *a == *b
}

func validProjectSlug(slug *string) bool {
	return slug == nil || (len(*slug) >= 3 && len(*slug) <= 63 && projectSlugPattern.MatchString(*slug))
}

func createProject(op *operation) (reply, error) {
	workspaceID := op.request.PathValue("workspace_id")
	if err := op.authorizeScope(workbenchProjectWrite, workspaceID, ""); err != nil {
		return reply{}, err
	}
	var body struct {
		Slug       *string `json:"slug"`
		Name       string  `json:"name"`
		Background string  `json:"background"`
		Limits     Policy  `json:"limits"`
		Policy     Policy  `json:"policy"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	p := Project{WorkspaceID: workspaceID, Slug: body.Slug, Name: body.Name, Background: body.Background,
		Limits: body.Limits, Policy: body.Policy, PolicyVersion: 1, projectStatusFields: projectStatusFields{Status: projectActive}}
	if err := op.validateNewProject(&p); err != nil {
		return reply{}, err
	}
	return op.insertProject(p)
}

func (op *operation) validateNewProject(p *Project) error {
	if !validProjectSlug(p.Slug) || !validLabel(p.Name, 256) || len(p.Background) > 32768 || strings.ContainsRune(p.Background, 0) {
		return invalid("Invalid project slug, name or background")
	}
	if p.Policy.RateLimitRPS != nil {
		return invalid("rate_limit_rps belongs to Project limits")
	}
	if err := normalizePolicy(&p.Limits); err != nil {
		return err
	}
	if err := normalizePolicy(&p.Policy); err != nil {
		return err
	}
	if !p.Policy.within(p.Limits) {
		return errPolicy
	}
	workspace, err := op.workspaceRecord(p.WorkspaceID)
	if err != nil {
		return err
	}
	if workspace.Status != workspaceActive {
		return errState
	}
	return nil
}

func (op *operation) insertProject(p Project) (reply, error) {
	limits, _ := json.Marshal(p.Limits)
	policy, _ := json.Marshal(p.Policy)
	revision, err := op.advanceAvailability(p.WorkspaceID)
	if err != nil {
		return reply{}, err
	}
	created, err := scanProject(op.row(`INSERT INTO gateway_projects (workspace_id,slug,name,background,policy_version,limits,policy,rps_limit)
		VALUES ($1,$2,$3,$4,1,$5,$6,$7) ON CONFLICT DO NOTHING RETURNING `+projectFields,
		p.WorkspaceID, p.Slug, p.Name, p.Background, limits, policy, projectRateLimit(p.Limits)))
	if err == errNotFound {
		return reply{}, errState
	}
	if err != nil {
		return reply{}, err
	}
	op.event.PreviousRevision, op.event.Revision = revision-1, revision
	op.event.WorkspaceID, op.event.ProjectID, op.event.PolicyVersion = created.WorkspaceID, created.ID, created.PolicyVersion
	return respond(http.StatusCreated, created), op.recordPolicy(created)
}

func getProject(op *operation) (reply, error) {
	p, err := op.pathProject(workbenchSettingsRead)
	return respond(http.StatusOK, p), err
}

func updateProject(op *operation) (reply, error) {
	p, err := op.lockAvailabilityProject(workbenchProjectWrite, nil)
	if err != nil {
		return reply{}, err
	}
	if err := p.checkWritable(); err != nil {
		return reply{}, err
	}
	var body struct {
		Slug       json.RawMessage `json:"slug"`
		Name       *string         `json:"name"`
		Background *string         `json:"background"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	oldSlug := p.Slug
	if body.Slug != nil {
		if !op.namedReleaseActor() {
			return reply{}, errForbidden
		}
		p.Slug = nil
		if json.Unmarshal(body.Slug, &p.Slug) != nil || !validProjectSlug(p.Slug) {
			return reply{}, invalid("Invalid project slug")
		}
	}
	oldName, oldBackground := p.Name, p.Background
	if body.Name != nil {
		p.Name = *body.Name
	}
	if body.Background != nil {
		p.Background = *body.Background
	}
	if !validLabel(p.Name, 256) || len(p.Background) > 32768 || strings.ContainsRune(p.Background, 0) {
		return reply{}, invalid("Invalid project name or background")
	}
	slugChanged := !equalProjectSlugs(oldSlug, p.Slug)
	if !slugChanged && p.Name == oldName && p.Background == oldBackground {
		op.event.Action = ""
		return respond(http.StatusOK, p), nil
	}
	_, err = op.exec(`UPDATE gateway_projects SET name=$3,background=$4,slug=$5 WHERE workspace_id=$1 AND id=$2`,
		p.WorkspaceID, p.ID, p.Name, p.Background, p.Slug)
	var conflict *pq.Error
	if errors.As(err, &conflict) && conflict.Constraint == "gateway_project_slug" {
		return reply{}, errState
	}
	if err == nil && slugChanged {
		change, _ := json.Marshal(map[string]*string{"before": oldSlug, "after": p.Slug})
		op.event.ReasonCode = "slug_changed"
		err = op.recordAvailabilityChange(&p, p.ID, string(change))
	}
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
