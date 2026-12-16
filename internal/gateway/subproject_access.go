package gateway

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// Normalize missing scopes rejected by authorizeAdminPath before the handler.
func (g *Gateway) subprojectAdminHandler(gate Gate, action string, handle endpoint) http.HandlerFunc {
	return routeHandler(func(r *http.Request) (reply, error) {
		out, err := g.execute(r, gate, action, handle)
		if err == errNotFound || (gate == workbenchSettingsRead && err == errForbidden) {
			return reply{}, errProjectInaccessible
		}
		return out, err
	})
}

func (g *Gateway) subprojectAccessRoutes() {
	const path = "/v1/admin/workspaces/{workspace_id}/projects/{project_id}/subproject-access"
	g.mux.HandleFunc("GET "+path, g.subprojectAdminHandler(workbenchSettingsRead, "", spAccessList))
	g.mux.HandleFunc("GET "+path+"/impact", g.subprojectAdminHandler(workbenchSettingsRead, "", spAccessImpact))
	g.mux.HandleFunc("POST "+path, g.subprojectAdminHandler(workbenchProjectWrite, "subproject.access.create", spAccessWrite))
	g.mux.HandleFunc("PATCH "+path+"/{grantId}", g.subprojectAdminHandler(workbenchProjectWrite, "subproject.access.update", spAccessWrite))
}

type spAccessImpactItem struct {
	Project     string `json:"projectId"`
	Derived     bool   `json:"derived"`
	Independent bool   `json:"independent"`
	Denied      bool   `json:"denied"`
}

type spAccessGrant struct {
	spAccessImpactItem
	ID       string `json:"grantId"`
	Source   string `json:"sourceWorkspaceId"`
	Client   string `json:"accessClient"`
	Rename   bool   `json:"rename"`
	Archive  bool   `json:"archive"`
	Revision int64  `json:"revision"`
}

const spAccessFields = `a.grant_id,a.source_workspace_id,a.access_client_id,a.project_id,
 a.derived,a.independent,a.denied,a.can_rename,a.can_archive,a.revision`

func scanSpAccess(row scanner) (spAccessGrant, error) {
	var g spAccessGrant
	err := row.Scan(&g.ID, &g.Source, &g.Client, &g.Project, &g.Derived, &g.Independent, &g.Denied, &g.Rename, &g.Archive, &g.Revision)
	return g, err
}

func spAccessList(op *operation) (reply, error) {
	if !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
	if _, err := eventQueryValues(op.request.URL.RawQuery); err != nil {
		return reply{}, err
	}
	w, p := op.request.PathValue("workspace_id"), op.request.PathValue("project_id")
	rows, err := op.rows(`SELECT `+spAccessFields+`
 FROM gateway_subproject_access a JOIN gateway_subprojects s USING(project_id)
 WHERE s.workspace_id=$1 AND a.source_workspace_id=s.parent_workspace_id AND s.project_id=$2
 ORDER BY a.access_client_id`, w, p)
	if err != nil {
		return reply{}, err
	}
	grants, err := collect(rows, scanSpAccess)
	if err != nil {
		return reply{}, err
	}
	// Every child has an immutable creator grant.
	if len(grants) == 0 {
		return reply{}, errProjectInaccessible
	}
	return respond(http.StatusOK, map[string]any{"grants": grants}), nil
}

func spAccessImpact(op *operation) (reply, error) {
	if !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
	q, err := eventQueryValues(op.request.URL.RawQuery, "accessClient")
	if err != nil {
		return reply{}, err
	}
	client := q.Get("accessClient")
	if !clientReferencePattern.MatchString(client) {
		return reply{}, invalid("Invalid accessClient")
	}
	w, p := op.request.PathValue("workspace_id"), op.request.PathValue("project_id")
	var exists bool
	err = op.row(`SELECT EXISTS(SELECT FROM gateway_access_client_projects c
 JOIN gateway_projects p ON (p.workspace_id,p.id)=(c.workspace_id,c.project_id)
 WHERE c.workspace_id=$1 AND c.project_id=$2 AND c.access_client_id=$3 AND NOT p.is_subproject)`, w, p, client).Scan(&exists)
	if err != nil {
		return reply{}, err
	}
	if !exists {
		return reply{}, errProjectInaccessible
	}
	args := []any{w, p, client}
	visible := op.scopeFilter(op.gate, &args, "s.workspace_id", "s.project_id")
	rows, err := op.rows(`SELECT s.project_id,a.derived,a.independent,a.denied
 FROM gateway_subprojects s JOIN gateway_subproject_access a USING(project_id)
 WHERE s.parent_workspace_id=$1 AND s.parent_project_id=$2
 AND a.source_workspace_id=$1 AND a.access_client_id=$3 AND `+visible+` ORDER BY s.project_id`, args...)
	if err != nil {
		return reply{}, err
	}
	items, err := collect(rows, func(row scanner) (spAccessImpactItem, error) {
		var i spAccessImpactItem
		err := row.Scan(&i.Project, &i.Derived, &i.Independent, &i.Denied)
		return i, err
	})
	if err != nil {
		return reply{}, err
	}
	return respond(http.StatusOK, map[string]any{"results": items}), nil
}

type spAccessChange struct {
	source, client, reason               string
	revision                             int64
	independent, denied, rename, archive bool
}

func decodeSpAccess(r *http.Request) (spAccessChange, error) {
	var in spAccessChange
	var raw json.RawMessage
	if err := decode(r, &raw, false); err != nil {
		return in, err
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	tree, err := jsonTree(d, 0)
	obj, ok := tree.(crObject)
	bad := invalid("Invalid subproject access fields")
	if err != nil || !ok || r.URL.RawQuery != "" {
		return in, bad
	}
	if r.Method == http.MethodPost {
		in.source, in.client = regString(obj, "sourceWorkspaceId"), regString(obj, "accessClient")
		if !validID(in.source) || !clientReferencePattern.MatchString(in.client) {
			return in, bad
		}
		delete(obj, "sourceWorkspaceId")
		delete(obj, "accessClient")
	}
	rev, _ := obj["revision"].(json.Number)
	in.revision, err = rev.Int64()
	in.reason = strings.TrimSpace(regString(obj, "reason"))
	if len(obj) != 6 || err != nil || in.revision < 1 || in.revision > 9007199254740991 || !validLabel(in.reason, requestLimit) || keyLeakSourceCredential.MatchString(in.reason) {
		return in, bad
	}
	for key, dst := range map[string]*bool{"independent": &in.independent, "denied": &in.denied, "rename": &in.rename, "archive": &in.archive} {
		*dst, ok = obj[key].(bool)
		if !ok {
			return in, bad
		}
	}
	return in, nil
}

func spAccessWrite(op *operation) (reply, error) {
	w, p, id := op.request.PathValue("workspace_id"), op.request.PathValue("project_id"), op.request.PathValue("grantId")
	op.event.WorkspaceID, op.event.ProjectID = w, p
	if !spAdminCanWrite(op, w) {
		return reply{}, errForbidden
	}
	in, err := decodeSpAccess(op.request)
	if err != nil {
		return reply{}, err
	}
	op.event.RequestID, err = randomID("req-")
	if err != nil {
		return reply{}, err
	}
	op.event.Reason = in.reason
	if id != "" {
		if !validID(id) {
			return reply{}, errProjectInaccessible
		}
		// Read immutable identity only. Lock the grant after the source and projects.
		err = op.row(`SELECT a.source_workspace_id,a.access_client_id
 FROM gateway_subproject_access a JOIN gateway_subprojects s USING(project_id)
 WHERE s.workspace_id=$1 AND s.project_id=$2 AND a.grant_id=$3
 AND a.source_workspace_id=s.parent_workspace_id`, w, p, id).Scan(&in.source, &in.client)
		if err != nil {
			return reply{}, spAccessError(err)
		}
		op.event.ResourceID = id
	}
	op.event.TargetActorID = in.client
	// History remains readable by an authorized original principal. Allow
	// administrators to cut off that access without reopening an archived child.
	denyOnly := id != "" && in.denied && !in.independent && !in.rename && !in.archive
	parent, revision, err := op.lockSpAccess(w, p, in.source, in.client, denyOnly)
	if err != nil {
		return reply{}, spAccessError(err)
	}
	op.event.Reason = fmt.Sprintf("source=%s parent=%s independent=%t denied=%t rename=%t archive=%t %s",
		in.source, parent, in.independent, in.denied, in.rename, in.archive, in.reason)
	grant, err := op.saveSpAccess(w, p, id, revision, in)
	if err != nil {
		return reply{}, err
	}
	if grant.Independent && !grant.Denied {
		if err = op.ensureSubprojectMapping(in.source, in.client, p); err != nil {
			return reply{}, err
		}
	}
	op.event.ResourceID = grant.ID
	op.event.PreviousRevision, op.event.Revision = grant.Revision-1, grant.Revision
	out := respond(http.StatusOK, grant)
	out.headers = map[string]string{"X-Request-ID": op.event.RequestID}
	return out, nil
}

func spAccessError(err error) error {
	if err == sql.ErrNoRows {
		return errProjectInaccessible
	}
	return err
}

// Lock both ends in transfer order. Lifecycle changes also advance the
// current workspace's availability revision.
func (op *operation) lockSpWorkspaces(source, local string, write bool) error {
	lock := " FOR SHARE"
	if write {
		lock = " FOR UPDATE"
	}
	var active bool
	err := op.row(`SELECT bool_and(status='active') AND count(*)=CASE WHEN $1=$2 THEN 1 ELSE 2 END
 FROM (SELECT status FROM gateway_workspaces WHERE id IN ($1,$2) ORDER BY id`+lock+`) locked`, source, local).Scan(&active)
	if err != nil {
		return err
	}
	if !active {
		return errState
	}
	return nil
}

// A disabled parent grant still identifies the source for an independent
// grant. Never select a client by its name in the current workspace.
func (op *operation) lockSpAccess(w, p, source, client string, denyOnly bool) (string, int64, error) {
	var exists bool
	err := op.row(`SELECT EXISTS(SELECT FROM gateway_subprojects
 WHERE workspace_id=$1 AND project_id=$2 AND parent_workspace_id=$3)`, w, p, source).Scan(&exists)
	if err != nil {
		return "", 0, err
	}
	if !exists {
		return "", 0, errProjectInaccessible
	}
	if err = op.lockSpWorkspaces(source, w, false); err != nil {
		return "", 0, err
	}
	var parent string
	err = op.row(`SELECT s.parent_project_id FROM gateway_subprojects s
 JOIN gateway_projects parent ON (parent.workspace_id,parent.id)=(s.parent_workspace_id,s.parent_project_id)
 JOIN gateway_access_client_projects cp ON (cp.workspace_id,cp.project_id)=(parent.workspace_id,parent.id)
 JOIN gateway_access_clients c ON (c.workspace_id,c.id)=(cp.workspace_id,cp.access_client_id)
 WHERE s.workspace_id=$1 AND s.parent_workspace_id=$4 AND s.project_id=$2 AND cp.access_client_id=$3
 AND NOT c.subproject_local FOR SHARE OF c,parent,cp`, w, p, client, source).Scan(&parent)
	if err != nil {
		return "", 0, err
	}
	if source == w && op.revokedAction(op.gate.actions(), Scope{WorkspaceID: w, ProjectID: parent}) {
		return "", 0, errProjectInaccessible
	}
	var revision int64
	var archived bool
	err = op.row(`SELECT s.revision,s.archived_at IS NOT NULL OR p.status='archived'
 FROM gateway_subprojects s JOIN gateway_projects p ON (p.workspace_id,p.id)=(s.workspace_id,s.project_id)
 WHERE s.workspace_id=$1 AND s.project_id=$2 AND s.parent_workspace_id=$4 AND s.parent_project_id=$3
 FOR UPDATE OF s,p`, w, p, parent, source).Scan(&revision, &archived)
	if err != nil {
		return "", 0, err
	}
	if archived && !denyOnly {
		return "", 0, errState
	}
	return parent, revision, nil
}

func (op *operation) saveSpAccess(w, p, id string, childRevision int64, in spAccessChange) (spAccessGrant, error) {
	var zero spAccessGrant
	conflict := &apiError{409, "revision_conflict", "Subproject access revision changed"}
	if id == "" {
		if childRevision != in.revision {
			return zero, conflict
		}
		// The creator already has a derived grant. New grants cannot confer rename.
		if in.rename {
			return zero, invalid("Only the creator may rename a subproject")
		}
		grant, err := scanSpAccess(op.row(`INSERT INTO gateway_subproject_access AS a
 (source_workspace_id,access_client_id,project_id,independent,denied,can_archive)
 VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT (source_workspace_id,access_client_id,project_id) DO NOTHING
 RETURNING `+spAccessFields, in.source, in.client, p, in.independent, in.denied, in.archive))
		if err == sql.ErrNoRows {
			return zero, conflict
		}
		if err != nil {
			return zero, err
		}
		_, err = op.exec(`UPDATE gateway_subprojects SET revision=revision+1 WHERE workspace_id=$1 AND project_id=$2`, w, p)
		return grant, err
	}
	var derived bool
	var current int64
	err := op.row(`SELECT derived,revision FROM gateway_subproject_access
 WHERE source_workspace_id=$1 AND project_id=$2 AND grant_id=$3 FOR UPDATE`, in.source, p, id).Scan(&derived, &current)
	if err != nil {
		return zero, spAccessError(err)
	}
	if current != in.revision {
		return zero, conflict
	}
	if in.rename && !derived {
		return zero, invalid("Only the creator may rename a subproject")
	}
	return scanSpAccess(op.row(`UPDATE gateway_subproject_access AS a SET independent=$4,denied=$5,
 can_rename=$6,can_archive=$7,revision=revision+1
 WHERE source_workspace_id=$1 AND project_id=$2 AND grant_id=$3 RETURNING `+spAccessFields,
		in.source, p, id, in.independent, in.denied, in.rename, in.archive))
}
