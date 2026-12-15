package gateway

import (
	"net/http"
	"slices"
	"time"

	"github.com/lib/pq"
)

const (
	keyRequestPending  = "pending"
	keyRequestApproved = "approved"
	keyRequestRejected = "rejected"
	keyRequestExpired  = "expired"
	keyRequestIssued   = "issued"
)

var (
	errSelfKeyApproval = &apiError{http.StatusForbidden, "self_approval_forbidden", "A requester cannot decide their own request"}
	errKeyRequestState = &apiError{http.StatusConflict, "invalid_state", "Operation is invalid in the current state"}
)

type keyRequest struct {
	AccessClient     string     `json:"accessClient,omitempty"`
	ProjectID        string     `json:"-"`
	ID               string     `json:"id"`
	WorkspaceID      string     `json:"workspaceId"`
	Grants           []keyGrant `json:"grants"`
	Revision         int64      `json:"revision"`
	Name             string     `json:"name"`
	Environment      string     `json:"environment"`
	OwnerActorID     string     `json:"owner"`
	OwningTeam       string     `json:"owningTeam"`
	Description      string     `json:"description"`
	ExpiresAt        *time.Time `json:"expiresAt"`
	ReplacesLineage  *string    `json:"replacesLineageId"`
	Status           string     `json:"status"`
	RequestedBy      string     `json:"requestedBy"`
	DecidedBy        *string    `json:"decidedBy"`
	DecidedAt        *time.Time `json:"decidedAt"`
	Reason           *string    `json:"reason"`
	RequestExpiresAt time.Time  `json:"requestExpiresAt"`
	KeyID            *string    `json:"keyId"`
	requesterKind    string
}

const keyRequestFields = `id,workspace_id,name,owner_actor_id,owning_team,description,
	expires_at,replaces_lineage_id,status,requested_by,requester_kind,decided_by,decided_at,reason,request_expires_at,key_id,COALESCE(access_client_id,'')`

func scanKeyRequest(row scanner) (keyRequest, error) {
	r := keyRequest{Environment: keyEnvironmentProd}
	err := row.Scan(&r.ID, &r.WorkspaceID, &r.Name, &r.OwnerActorID, &r.OwningTeam, &r.Description,
		&r.ExpiresAt, &r.ReplacesLineage, &r.Status, &r.RequestedBy, &r.requesterKind, &r.DecidedBy, &r.DecidedAt,
		&r.Reason, &r.RequestExpiresAt, &r.KeyID, &r.AccessClient)
	asUTC(r.ExpiresAt)
	asUTC(r.DecidedAt)
	asUTC(&r.RequestExpiresAt)
	return r, missing(err)
}

func (g *Gateway) keyRequestRoutes() {
	const requests = "/v1/admin/workspaces/{workspace_id}/key-requests"
	g.route("POST "+requests, workbenchKeyIssue, "key.request.submit", submitKeyRequest)
	g.route("GET "+requests, workbenchKeyIssue+" or "+workbenchKeyApprove, "", listKeyRequests)
	g.route("POST "+requests+"/{request_id}/approve", workbenchKeyApprove, "key.request.approve", approveKeyRequest)
	g.route("POST "+requests+"/{request_id}/reject", workbenchKeyApprove, "key.request.reject", rejectKeyRequest)
	g.route("POST "+requests+"/{request_id}/issue", workbenchKeyIssue, "key.request.issue", issueRequestedKey)
}

func submitKeyRequest(op *operation) (reply, error) {
	var body struct {
		AccessClient    clientReference `json:"accessClient"`
		Revision        *int64          `json:"revision"`
		Name            string          `json:"name"`
		Environment     string          `json:"environment"`
		OwnerActorID    string          `json:"owner"`
		OwningTeam      string          `json:"owningTeam"`
		Description     string          `json:"description"`
		ExpiresAt       *time.Time      `json:"expiresAt"`
		ReplacesLineage *string         `json:"replacesLineageId"`
		Grants          []keyGrant      `json:"grants"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	w, err := op.keyWorkspace(workbenchKeyIssue, body.Revision)
	if err != nil {
		return reply{}, err
	}
	if keyLeakSourceCredential.MatchString(body.Name+body.Description+body.OwnerActorID+body.OwningTeam) || body.Environment != "" && body.Environment != "prod" || !validLabel(body.Name, 256) || !validLabel(body.Description, 256) || !validID(body.OwnerActorID) || !validID(body.OwningTeam) {
		return reply{}, invalid("Invalid production key request")
	}
	if _, err := credentialExpiry(op.now, body.ExpiresAt); err != nil {
		return reply{}, err
	}
	if body.ReplacesLineage != nil {
		old, err := op.lineage(w, *body.ReplacesLineage)
		if err != nil {
			return reply{}, err
		}
		if !op.coversGrants(workbenchKeyIssue, w, old.Grants) {
			return reply{}, errNotFound
		}
		// Promotion creates a new lineage within the original Client.
		if body.AccessClient != "" && string(body.AccessClient) != old.AccessClient {
			return reply{}, errConflict
		}
		body.AccessClient = clientReference(old.AccessClient)
	}
	k := ProjectKey{WorkspaceID: w, AccessClient: string(body.AccessClient), Grants: body.Grants}
	if err := op.validateGrants(&k, true); err != nil {
		return reply{}, err
	}
	deadline, err := op.keyRequestDeadline()
	if err != nil {
		return reply{}, err
	}
	id, err := randomID("request-")
	if err != nil {
		return reply{}, err
	}
	r, err := scanKeyRequest(op.row(`INSERT INTO gateway_key_requests (id,workspace_id,name,
		owner_actor_id,owning_team,description,expires_at,replaces_lineage_id,status,requested_by,requester_kind,requested_at,request_expires_at,access_client_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'pending',$9,$10,$11,$12,NULLIF($13,'')) RETURNING `+keyRequestFields,
		id, w, body.Name, body.OwnerActorID, body.OwningTeam, body.Description, body.ExpiresAt, body.ReplacesLineage,
		op.actor.Actor.ID, op.actor.Actor.Kind, op.now, deadline, k.AccessClient))
	if err != nil {
		return reply{}, err
	}
	for _, g := range k.Grants {
		if _, err := op.exec(`INSERT INTO gateway_key_request_grants(workspace_id,request_id,project_id,enabled,actions,targets,create_subproject) VALUES($1,$2,$3,$4,$5,$6,$7)`, w, id, g.ProjectID, g.Enabled, pq.Array(g.Actions), pq.Array(g.Targets), g.CreateSubproject); err != nil {
			return reply{}, err
		}
	}
	r.Grants = k.Grants
	if err := op.bumpKeyRevision(w); err != nil {
		return reply{}, err
	}
	r.Revision = op.event.Revision
	r.auditScope(&op.event)
	return respond(http.StatusCreated, r), op.emitKeyRequest(r, "key.pending_approval")
}

func listKeyRequests(op *operation) (reply, error) {
	q, err := eventQueryValues(op.request.URL.RawQuery, "status")
	if err != nil {
		return reply{}, err
	}
	status := q.Get("status")
	if q.Has("status") && !slices.Contains([]string{keyRequestPending, keyRequestApproved, keyRequestRejected, keyRequestExpired, keyRequestIssued}, status) {
		return reply{}, invalid("Invalid key request filters")
	}
	w, err := op.keyWorkspace(string(op.gate), nil)
	if err != nil {
		return reply{}, err
	}
	if err := op.expireWorkspaceRequests(w); err != nil {
		return reply{}, err
	}
	rows, err := op.rows("SELECT "+keyRequestFields+" FROM gateway_key_requests WHERE workspace_id=$1 AND ($2='' OR status=$2) ORDER BY requested_at DESC,id", w, status)
	if err != nil {
		return reply{}, err
	}
	requests, err := collect(rows, scanKeyRequest)
	if err != nil {
		return reply{}, err
	}
	if err := op.requestGrants(w, requests); err != nil {
		return reply{}, err
	}
	requests = slices.DeleteFunc(requests, func(r keyRequest) bool { return !op.coversGrants(string(op.gate), w, r.Grants) })
	return respond(200, map[string]any{"items": requests, "revision": op.event.Revision}), nil
}

func (op *operation) requestGrants(w string, requests []keyRequest) error {
	if len(requests) == 0 {
		return nil
	}
	ids := make([]string, len(requests))
	index := make(map[string]*keyRequest, len(requests))
	for i := range requests {
		r := &requests[i]
		ids[i] = r.ID
		index[r.ID] = r
		r.Revision = op.event.Revision
	}
	rows, err := op.rows(`SELECT request_id,project_id,enabled,actions,targets,create_subproject
 FROM gateway_key_request_grants WHERE workspace_id=$1 AND request_id=ANY($2) ORDER BY request_id,project_id`, w, pq.Array(ids))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var g keyGrant
		if err := rows.Scan(&id, &g.ProjectID, &g.Enabled, pq.Array(&g.Actions), pq.Array(&g.Targets), &g.CreateSubproject); err != nil {
			return err
		}
		index[id].Grants = append(index[id].Grants, g)
	}
	return rows.Err()
}

func (op *operation) loadKeyRequest(w string) (keyRequest, error) {
	r, err := scanKeyRequest(op.row("SELECT "+keyRequestFields+" FROM gateway_key_requests WHERE workspace_id=$1 AND id=$2 FOR UPDATE", w, op.request.PathValue("request_id")))
	if err != nil {
		return r, err
	}
	requests := []keyRequest{r}
	if err := op.requestGrants(w, requests); err != nil {
		return keyRequest{}, err
	}
	if !op.coversGrants(string(op.gate), w, requests[0].Grants) {
		return keyRequest{}, errNotFound
	}
	return requests[0], nil
}

func approveKeyRequest(op *operation) (reply, error) {
	return op.decideKeyRequest(keyRequestApproved)
}

func rejectKeyRequest(op *operation) (reply, error) {
	return op.decideKeyRequest(keyRequestRejected)
}

func (op *operation) decideKeyRequest(status string) (reply, error) {
	var body struct {
		Revision *int64 `json:"revision"`
		Note     string `json:"note"`
		Reason   string `json:"reason"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	w, err := op.keyWorkspace(workbenchKeyApprove, body.Revision)
	if err != nil {
		return reply{}, err
	}
	r, err := op.loadKeyRequest(w)
	if err != nil {
		return reply{}, err
	}
	r.auditScope(&op.event)
	if r.RequestedBy == op.actor.Actor.ID {
		return reply{}, errSelfKeyApproval
	}

	if r.Status != keyRequestPending || !r.RequestExpiresAt.After(op.now) {
		return reply{}, errKeyRequestState
	}
	deadline := r.RequestExpiresAt
	var reason *string
	if status == keyRequestApproved {
		if r.AccessClient != "" {
			if err := op.checkCredentialClient(workbenchKeyApprove, w, r.AccessClient, r.Grants); err != nil {
				return reply{}, err
			}
		}
		if body.Note != "" {
			if keyLeakSourceCredential.MatchString(body.Note) || !validLabel(body.Note, 1024) {
				return reply{}, invalid("Invalid note")
			}
			reason = &body.Note
		}
		deadline, err = op.keyRequestDeadline()
		if err != nil {
			return reply{}, err
		}
	} else {
		if keyLeakSourceCredential.MatchString(body.Reason) || !validLabel(body.Reason, 1024) {
			return reply{}, invalid("A reason is required")
		}
		reason = &body.Reason
	}
	grants := r.Grants
	r, err = scanKeyRequest(op.row(`UPDATE gateway_key_requests SET status=$2,decided_by=$3,decided_at=$4,
		reason=$5,request_expires_at=$6 WHERE id=$1 RETURNING `+keyRequestFields,
		r.ID, status, op.actor.Actor.ID, op.now, reason, deadline))
	if err != nil {
		return reply{}, err
	}
	if err := op.bumpKeyRevision(w); err != nil {
		return reply{}, err
	}
	r.Grants = grants
	r.Revision = op.event.Revision
	return respond(http.StatusOK, r), op.emitKeyRequest(r, "key.request_decided")
}

func issueRequestedKey(op *operation) (reply, error) {
	var body struct {
		Revision *int64 `json:"revision"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	w, err := op.keyWorkspace(workbenchKeyIssue, body.Revision)
	if err != nil {
		return reply{}, err
	}
	r, err := op.loadKeyRequest(w)
	if err != nil {
		return reply{}, err
	}
	if r.RequestedBy != op.actor.Actor.ID || r.requesterKind != op.actor.Actor.Kind {
		return reply{}, errNotFound
	}
	r.auditScope(&op.event)
	if r.Status != keyRequestApproved || !r.RequestExpiresAt.After(op.now) || r.ExpiresAt != nil && !r.ExpiresAt.After(op.now) {
		return reply{}, errKeyRequestState
	}
	key := ProjectKey{WorkspaceID: w, AccessClient: r.AccessClient, Grants: r.Grants, Name: r.Name,
		keyMetadata: keyMetadata{Environment: r.Environment, OwnerActorID: r.OwnerActorID, OwningTeam: r.OwningTeam, Description: &r.Description}}
	out, err := op.saveKey(key, r.ExpiresAt)
	if err != nil {
		return reply{}, err
	}
	_, err = op.exec(`UPDATE gateway_key_requests SET status='issued',key_id=$2,access_client_id=(SELECT access_client_id FROM gateway_key_lineages WHERE workspace_id=$3 AND lineage_id=$4) WHERE id=$1`, r.ID, op.event.CredentialID, w, op.event.ResourceID)
	return out, err
}

func (op *operation) keyRequestDeadline() (time.Time, error) {
	settings, err := op.loadGovernanceSettings()
	if err != nil {
		return time.Time{}, err
	}
	return governanceDeadline(op.now, settings.RequestTTLDays)
}

func (r keyRequest) auditScope(event *AuditEvent) {
	event.WorkspaceID, event.RequestID = r.WorkspaceID, r.ID
}

func (op *operation) emitKeyRequest(r keyRequest, eventType string) error {
	return op.emit(governanceEvent{Type: eventType, Scope: Scope{WorkspaceID: r.WorkspaceID},
		Subject: eventSubject{Kind: "key_request", ID: r.ID},
		Data:    map[string]string{"request_id": r.ID, "status": r.Status}})
}

func (op *operation) expireKeyRequests() error { return op.expireWorkspaceRequests("") }

func (op *operation) expireWorkspaceRequests(w string) error {
	rows, err := op.rows(`UPDATE gateway_key_requests SET status='expired'
		WHERE status IN ('pending','approved') AND request_expires_at <= $1 AND ($2='' OR workspace_id=$2) RETURNING id,workspace_id`, op.now, w)
	if err != nil {
		return err
	}
	expired, err := collect(rows, func(row scanner) (keyRequest, error) {
		r := keyRequest{Status: keyRequestExpired}
		err := row.Scan(&r.ID, &r.WorkspaceID)
		return r, err
	})
	if err != nil {
		return err
	}
	for _, r := range expired {
		event := AuditEvent{At: op.now, Action: "key.request.expire", Outcome: "ok", ReasonCode: keyRequestExpired}
		r.auditScope(&event)
		if err := op.audit(event); err != nil {
			return err
		}
		if err := op.emitKeyRequest(r, "key.request_decided"); err != nil {
			return err
		}
	}
	return nil
}
