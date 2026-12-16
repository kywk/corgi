package gateway

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
)

func (g *Gateway) subprojectAdminRoutes() {
	const bindings = "/v1/admin/workspaces/{workspace_id}/subproject-bindings"
	g.mux.HandleFunc("POST "+bindings+"/preview", g.spBindingHandler("", spBindingPreview))
	g.mux.HandleFunc("POST "+bindings+"/apply", g.spBindingHandler("subproject.bindings.apply", spBindingApply))
	const parent = "/v1/admin/workspaces/{workspace_id}/projects/{project_id}"
	const transfers = "/v1/admin/workspaces/{workspace_id}/transfers"
	g.mux.HandleFunc("GET "+transfers, g.spTransferHandler("", spTransferList))
	g.mux.HandleFunc("GET "+parent+"/transfers", g.spTransferHandler("", spTransferPreview))
	// Authorize the Workspace first. An immediate acceptance can be retried
	// after the child has already left this Workspace's management scope.
	g.mux.HandleFunc("POST "+parent+"/transfers", g.spTransferHandler("request", spTransferRequest))
	g.mux.HandleFunc("POST "+transfers+"/{transferId}/accept", g.spTransferHandler("accept", spTransferDecision("accepted")))
	g.mux.HandleFunc("POST "+transfers+"/{transferId}/reject", g.spTransferHandler("reject", spTransferDecision("rejected")))
	g.mux.HandleFunc("POST "+transfers+"/{transferId}/cancel", g.spTransferHandler("cancel", spTransferDecision("cancelled")))
	g.route("GET "+parent+"/subprojects", workbenchSettingsRead, "", spAdminList)
	g.route("PATCH "+parent+"/subproject-policy", workbenchProjectWrite, "subproject.policy.update", spAdminPatch)
	g.route("PATCH "+accessClientsPath+"/{id}/subproject-policy", workbenchProjectWrite, "subproject.rate.update", spAdminPatch)
}

type spAdminChange struct {
	revision int64
	limit    *int64
	client   clientReference
	create   *bool
	rate     int64
}

// Decode only the exact fields for this route. A repeated or null permission
// must never be interpreted as an omitted field or an explicit revocation.
func spAdminDecode(r *http.Request, rate bool) (spAdminChange, error) {
	var in spAdminChange
	var raw json.RawMessage
	if err := decode(r, &raw, false); err != nil {
		return in, err
	}
	fields := map[string]any{"revision": &in.revision}
	if rate {
		fields["rateLimit"] = &in.rate
	} else {
		fields["limit"], fields["accessClient"], fields["createSubproject"] = &in.limit, &in.client, &in.create
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	_, _ = d.Token() // decode already validated a complete object.
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		if err != nil || !ok || fields[name] == nil || d.Decode(fields[name]) != nil {
			return in, invalid("Invalid subproject policy field")
		}
		delete(fields, name)
	}
	if in.revision < 1 {
		return in, invalid("A positive revision is required")
	}
	if rate {
		if in.rate < 1 {
			return in, invalid("A positive rateLimit is required")
		}
	} else {
		if fields["limit"] == nil && (in.limit == nil || *in.limit < 1) {
			return in, invalid("A positive limit is required")
		}
		if (fields["createSubproject"] == nil && in.create == nil) || (in.client != "") != (in.create != nil) || (in.limit == nil && in.create == nil) {
			return in, invalid("Provide limit or both accessClient and createSubproject")
		}
	}
	return in, nil
}

func spAdminCanWrite(op *operation, w string) bool {
	if !op.namedReleaseActor() {
		return false
	}
	for _, a := range op.assignmentsFor(op.gate.actions(), Scope{WorkspaceID: w}) {
		if a.Role == workbenchWorkspaceAdmin && a.Scope.WorkspaceID == w && a.RevokedAt == nil {
			return true
		}
	}
	return false
}

func spAdminPatch(op *operation) (reply, error) {
	w, p := op.request.PathValue("workspace_id"), op.request.PathValue("project_id")
	op.event.WorkspaceID, op.event.ProjectID = w, p
	if !spAdminCanWrite(op, w) {
		return reply{}, errForbidden
	}
	if _, err := eventQueryValues(op.request.URL.RawQuery); err != nil {
		return reply{}, err
	}
	in, err := spAdminDecode(op.request, p == "")
	if err != nil {
		return reply{}, err
	}
	if p == "" {
		id := op.request.PathValue("id")
		if !managedClientID.MatchString(id) {
			return reply{}, invalid("Invalid accessClient")
		}
		in.client = clientReference(id)
	}
	op.event.ResourceID = string(in.client)
	var active bool
	if err := op.row("SELECT status='active' FROM gateway_workspaces WHERE id=$1 FOR SHARE", w).Scan(&active); err != nil {
		return reply{}, missing(err)
	}
	if !active {
		return reply{}, errState
	}
	// Match creation lock order: source client before parent.
	var enabled bool
	var current int64
	if in.client != "" {
		err = op.row(`SELECT enabled,subproject_policy_revision FROM gateway_access_clients
 WHERE workspace_id=$1 AND id=$2 AND NOT subproject_local FOR UPDATE`, w, in.client).Scan(&enabled, &current)
		if err != nil {
			return reply{}, missing(err)
		}
	}
	if p != "" {
		var child, archived bool
		err = op.row(`SELECT is_subproject,status='archived',subproject_policy_revision FROM gateway_projects
 WHERE workspace_id=$1 AND id=$2 FOR UPDATE`, w, p).Scan(&child, &archived, &current)
		if err != nil {
			return reply{}, missing(err)
		}
		if child || archived {
			return reply{}, errState
		}
	}
	if current != in.revision {
		return reply{}, &apiError{409, "revision_conflict", "Subproject policy revision changed"}
	}
	if p == "" {
		if err = spAdminCheckGrants(op, w, string(in.client)); err != nil {
			return reply{}, err
		}
		err = op.row(`UPDATE gateway_access_clients SET subproject_rate_limit=$3,subproject_policy_revision=subproject_policy_revision+1
 WHERE workspace_id=$1 AND id=$2 RETURNING subproject_policy_revision`, w, in.client, in.rate).Scan(&op.event.Revision)
		op.event.Reason = fmt.Sprintf("rateLimit=%d", in.rate)
	} else {
		if in.create != nil {
			if *in.create && !enabled {
				return reply{}, errState
			}
			var allowed bool
			err = op.row(`UPDATE gateway_access_client_projects SET create_subproject=$4
 WHERE workspace_id=$1 AND project_id=$2 AND access_client_id=$3
 AND (NOT $4 OR (enabled AND 'discover'=ANY(actions))) RETURNING create_subproject`, w, p, in.client, *in.create).Scan(&allowed)
			if err == sql.ErrNoRows {
				return reply{}, errNotFound
			}
			if err != nil {
				return reply{}, err
			}
			op.event.Reason = fmt.Sprintf("createSubproject=%t", allowed)
		}
		var limit int64
		err = op.row(`UPDATE gateway_projects SET subproject_limit=coalesce($3,subproject_limit),subproject_policy_revision=subproject_policy_revision+1
 WHERE workspace_id=$1 AND id=$2 RETURNING subproject_policy_revision,subproject_limit`, w, p, in.limit).Scan(&op.event.Revision, &limit)
		op.event.Reason = fmt.Sprintf("limit=%d %s", limit, op.event.Reason)
	}
	if err != nil {
		return reply{}, err
	}
	op.event.PreviousRevision = current
	// audit writes through this same transaction. currval is connection-local.
	if err = op.audit(op.event); err != nil {
		return reply{}, err
	}
	op.event.Action = "" // The route still handles failed requests through its savepoint.
	var auditID string
	if err = op.row("SELECT currval(pg_get_serial_sequence('gateway_audit','id'))::text").Scan(&auditID); err != nil {
		return reply{}, err
	}
	return respond(http.StatusOK, map[string]any{"revision": op.event.Revision, "auditId": auditID}), nil
}

// A client-wide change also affects projects outside the current project page.
func spAdminCheckGrants(op *operation, w, id string) error {
	rows, err := op.rows("SELECT project_id FROM gateway_access_client_projects WHERE workspace_id=$1 AND access_client_id=$2", w, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return err
		}
		if op.revokedAction(op.gate.actions(), Scope{WorkspaceID: w, ProjectID: p}) {
			return errNotFound
		}
	}
	return rows.Err()
}
