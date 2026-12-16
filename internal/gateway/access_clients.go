package gateway

import (
	"encoding/json"
	"regexp"
	"slices"

	"github.com/lib/pq"
)

const accessClientsPath = "/v1/admin/workspaces/{workspace_id}/access-clients"

func (g *Gateway) accessClientRoutes() {
	g.route("GET "+accessClientsPath, workbenchKeyIssue, "", listAccessClients)
	g.route("PUT "+accessClientsPath+"/{accessClient}", workbenchKeyIssue, "access_client.update", putAccessClient)
}

type accessClientView struct {
	ID      string     `json:"accessClient"`
	Name    string     `json:"name"`
	Enabled bool       `json:"enabled"`
	Grants  []keyGrant `json:"grants"`
}

var managedClientID = regexp.MustCompile(`^ac_[a-zA-Z0-9_-]{1,125}$`)

func listAccessClients(op *operation) (reply, error) {
	w, err := op.keyWorkspace(workbenchKeyIssue, nil)
	if err != nil {
		return reply{}, err
	}
	rows, err := op.rows(`SELECT a.id,a.name,a.enabled,
	COALESCE((SELECT jsonb_agg(jsonb_build_object('projectId',p.project_id,'enabled',p.enabled,
	 'actions',p.actions,'targets',p.targets,'createSubproject',false) ORDER BY p.project_id)
	 FROM gateway_access_client_projects p
     JOIN gateway_projects j ON (j.workspace_id,j.id)=(p.workspace_id,p.project_id) AND NOT j.is_subproject
	 WHERE (p.workspace_id,p.access_client_id)=(a.workspace_id,a.id)),'[]')
	FROM gateway_access_clients a WHERE a.workspace_id=$1 AND NOT a.subproject_local ORDER BY a.id`, w)
	if err != nil {
		return reply{}, err
	}
	items, err := collect(rows, func(row scanner) (accessClientView, error) {
		var v accessClientView
		var grants []byte
		if err := row.Scan(&v.ID, &v.Name, &v.Enabled, &grants); err != nil {
			return v, err
		}
		err := json.Unmarshal(grants, &v.Grants)
		return v, err
	})
	if err != nil {
		return reply{}, err
	}
	items = slices.DeleteFunc(items, func(v accessClientView) bool {
		return !op.coversGrants(workbenchKeyIssue, w, v.Grants)
	})
	return respond(200, map[string]any{"items": items, "revision": op.event.Revision}), nil
}

func putAccessClient(op *operation) (reply, error) {
	var in struct {
		Name     string     `json:"name"`
		Enabled  *bool      `json:"enabled"`
		Grants   []keyGrant `json:"grants"`
		Revision *int64     `json:"revision"`
	}
	if err := decode(op.request, &in, false); err != nil {
		return reply{}, err
	}
	w, err := op.keyWorkspace(workbenchKeyIssue, in.Revision)
	if err != nil {
		return reply{}, err
	}
	id := op.request.PathValue("accessClient")
	if !managedClientID.MatchString(id) || !validLabel(in.Name, 128) || keyLeakSourceCredential.MatchString(in.Name) || in.Enabled == nil || in.Grants == nil {
		return reply{}, invalid("Expected accessClient, name, enabled and grants")
	}
	// A replacement also disables omitted projects. Verify authority on the
	// entire previous set, even when none of those projects are in the body.
	rows, err := op.rows(`SELECT project_id,create_subproject FROM gateway_access_client_projects
	 WHERE workspace_id=$1 AND access_client_id=$2 ORDER BY project_id FOR UPDATE`, w, id)
	if err != nil {
		return reply{}, err
	}
	old, err := collect(rows, func(row scanner) (keyGrant, error) {
		var grant keyGrant
		err := row.Scan(&grant.ProjectID, &grant.CreateSubproject)
		return grant, err
	})
	if err != nil {
		return reply{}, err
	}
	if !op.coversGrants(workbenchKeyIssue, w, old) {
		return reply{}, errNotFound
	}
	k := ProjectKey{WorkspaceID: w, Grants: in.Grants}
	if err := op.validateGrants(&k, false); err != nil {
		return reply{}, err
	}
	err = op.row(`INSERT INTO gateway_access_clients AS a(workspace_id,id,name,enabled)
	VALUES($1,$2,$3,$4) ON CONFLICT(workspace_id,id) DO UPDATE
	SET name=excluded.name,enabled=excluded.enabled,revision=a.revision+1
 WHERE NOT a.subproject_local RETURNING id`, w, id, in.Name, *in.Enabled).Scan(&id)
	if err != nil {
		return reply{}, missing(err)
	}
	keep := make([]string, 0, len(k.Grants))
	for _, g := range k.Grants {
		keep = append(keep, g.ProjectID)
		_, err = op.exec(`INSERT INTO gateway_access_client_projects AS p
		  (workspace_id,access_client_id,project_id,enabled,actions,targets)
		  VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(workspace_id,access_client_id,project_id)
		  DO UPDATE SET enabled=excluded.enabled,actions=excluded.actions,targets=excluded.targets,
		  create_subproject=p.create_subproject AND p.enabled AND excluded.enabled AND $7 AND 'discover'=ANY(excluded.actions),
		  revision=p.revision+1`,
			w, id, g.ProjectID, g.Enabled, pq.Array(g.Actions), pq.Array(g.Targets), *in.Enabled)
		if err != nil {
			return reply{}, err
		}
	}
	_, err = op.exec(`UPDATE gateway_access_client_projects SET enabled=false,create_subproject=false,actions='{}',targets='{}',revision=revision+1
	 WHERE workspace_id=$1 AND access_client_id=$2 AND NOT (project_id=ANY($3::text[]))
	 AND (enabled OR create_subproject OR cardinality(actions)>0 OR cardinality(targets)>0)`, w, id, pq.Array(keep))
	if err != nil {
		return reply{}, err
	}
	// Invalidating a creation grant must also invalidate any outstanding
	// parent policy edits, even after the client regains project access.
	var previous []string
	for _, grant := range old {
		if grant.CreateSubproject {
			previous = append(previous, grant.ProjectID)
		}
	}
	if len(previous) != 0 {
		if _, err := op.exec(`UPDATE gateway_projects p
 SET subproject_policy_revision=p.subproject_policy_revision+1
 FROM gateway_access_client_projects cp
 WHERE (cp.workspace_id,cp.project_id)=(p.workspace_id,p.id)
 AND cp.workspace_id=$1 AND cp.access_client_id=$2 AND cp.project_id=ANY($3::text[])
 AND NOT cp.create_subproject`, w, id, pq.Array(previous)); err != nil {
			return reply{}, err
		}
	}
	if err := op.bumpKeyRevision(w); err != nil {
		return reply{}, err
	}
	op.event.TargetActorID = id
	return respond(200, struct {
		accessClientView
		Revision int64 `json:"revision"`
	}{accessClientView{id, in.Name, *in.Enabled, k.Grants}, op.event.Revision}), nil
}
