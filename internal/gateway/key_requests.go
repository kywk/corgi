package gateway

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"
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
	ID               string     `json:"id"`
	WorkspaceID      string     `json:"workspace_id"`
	ProjectID        string     `json:"project_id"`
	Name             string     `json:"name"`
	Environment      string     `json:"environment"`
	OwnerActorID     string     `json:"owner_actor_id"`
	OwningTeam       string     `json:"owning_team"`
	Description      string     `json:"description"`
	ExpiresAt        *time.Time `json:"expires_at"`
	ReplacesLineage  *string    `json:"replaces_lineage_id"`
	Status           string     `json:"status"`
	RequestedBy      string     `json:"requested_by"`
	DecidedBy        *string    `json:"decided_by"`
	DecidedAt        *time.Time `json:"decided_at"`
	Reason           *string    `json:"reason"`
	RequestExpiresAt time.Time  `json:"request_expires_at"`
	KeyID            *string    `json:"key_id"`
	requesterKind    string
}

const keyRequestFields = `id,workspace_id,project_id,name,owner_actor_id,owning_team,description,
	expires_at,replaces_lineage_id,status,requested_by,requester_kind,decided_by,decided_at,reason,request_expires_at,key_id`

func scanKeyRequest(row scanner) (keyRequest, error) {
	r := keyRequest{Environment: keyEnvironmentProd}
	err := row.Scan(&r.ID, &r.WorkspaceID, &r.ProjectID, &r.Name, &r.OwnerActorID, &r.OwningTeam, &r.Description,
		&r.ExpiresAt, &r.ReplacesLineage, &r.Status, &r.RequestedBy, &r.requesterKind, &r.DecidedBy, &r.DecidedAt,
		&r.Reason, &r.RequestExpiresAt, &r.KeyID)
	asUTC(r.ExpiresAt)
	asUTC(r.DecidedAt)
	asUTC(&r.RequestExpiresAt)
	return r, missing(err)
}

func (g *Gateway) keyRequestRoutes() {
	const requests = "/v1/admin/workspaces/{workspace_id}/projects/{project_id}/key-requests"
	g.route("POST "+requests, workbenchKeyIssue, "key.request.submit", submitKeyRequest)
	g.route("GET /v1/admin/key-requests", workbenchKeyIssue+" or "+workbenchKeyApprove, "", listKeyRequests)
	g.route("POST "+requests+"/{request_id}/approve", gateSession, "key.request.approve", approveKeyRequest)
	g.route("POST "+requests+"/{request_id}/reject", gateSession, "key.request.reject", rejectKeyRequest)
	g.route("POST "+requests+"/{request_id}/issue", workbenchKeyIssue, "key.request.issue", issueRequestedKey)
}

type keyRequestInput struct {
	Name            string          `json:"name"`
	OwnerActorID    string          `json:"owner_actor_id"`
	OwningTeam      string          `json:"owning_team"`
	Description     string          `json:"description"`
	ExpiresAt       json.RawMessage `json:"expires_at"`
	ReplacesLineage json.RawMessage `json:"replaces_lineage_id"`
}

func submitKeyRequest(op *operation) (reply, error) {
	p, err := op.pathProject(workbenchKeyIssue)
	if err != nil {
		return reply{}, err
	}
	if err := p.checkWritable(); err != nil {
		return reply{}, err
	}
	var body keyRequestInput
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if !validLabel(body.Name, 256) || !validLabel(body.Description, 256) || !validID(body.OwnerActorID) || !validID(body.OwningTeam) {
		return reply{}, invalid("A valid name, description, owner_actor_id and owning_team are required")
	}
	var expires *time.Time
	if body.ExpiresAt != nil {
		var raw string
		if json.Unmarshal(body.ExpiresAt, &raw) != nil || !strings.HasSuffix(raw, "Z") {
			return reply{}, invalid("expires_at must be a UTC RFC 3339 timestamp")
		}
		at, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return reply{}, invalid("expires_at must be a UTC RFC 3339 timestamp")
		}
		at, err = credentialExpiry(op.now, &at)
		if err != nil {
			return reply{}, err
		}
		expires = &at
	}
	var replaces *string
	if body.ReplacesLineage != nil {
		var lineage string
		if json.Unmarshal(body.ReplacesLineage, &lineage) != nil || !validID(lineage) {
			return reply{}, invalid("Invalid replaces_lineage_id")
		}
		var exists bool
		if err := op.row(`SELECT EXISTS (SELECT 1 FROM gateway_keys
			WHERE workspace_id=$1 AND project_id=$2 AND id=$3 AND lineage_id=id)`,
			p.WorkspaceID, p.ID, lineage).Scan(&exists); err != nil {
			return reply{}, err
		}
		if !exists {
			return reply{}, errNotFound
		}
		replaces = &lineage
	}
	deadline, err := op.keyRequestDeadline()
	if err != nil {
		return reply{}, err
	}
	id, err := randomID("request-")
	if err != nil {
		return reply{}, err
	}
	r, err := scanKeyRequest(op.row(`INSERT INTO gateway_key_requests (id,workspace_id,project_id,name,
		owner_actor_id,owning_team,description,expires_at,replaces_lineage_id,status,requested_by,requester_kind,requested_at,request_expires_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'pending',$10,$11,$12,$13) RETURNING `+keyRequestFields,
		id, p.WorkspaceID, p.ID, body.Name, body.OwnerActorID, body.OwningTeam, body.Description, expires, replaces,
		op.actor.Actor.ID, op.actor.Actor.Kind, op.now, deadline))
	if err != nil {
		return reply{}, err
	}
	r.auditScope(&op.event)
	return respond(http.StatusCreated, r), op.emitKeyRequest(r, "key.pending_approval")
}

func listKeyRequests(op *operation) (reply, error) {
	q, err := eventQueryValues(op.request.URL.RawQuery, "project_id", "workspace_id", "status")
	if err != nil {
		return reply{}, err
	}
	status := q.Get("status")
	if q.Has("status") && !slices.Contains([]string{keyRequestPending, keyRequestApproved, keyRequestRejected, keyRequestExpired, keyRequestIssued}, status) {
		return reply{}, invalid("Invalid key request filters")
	}
	scope, err := op.reportScope(q, op.gate)
	if err != nil {
		return reply{}, err
	}
	if err := op.expireKeyRequests(); err != nil {
		return reply{}, err
	}
	args := []any{scope.WorkspaceID, scope.ProjectID, status}
	allowed := op.scopeFilter(op.gate, &args, "workspace_id", "project_id")
	rows, err := op.rows(`SELECT `+keyRequestFields+` FROM gateway_key_requests
		WHERE ($1='' OR workspace_id=$1) AND ($2='' OR project_id=$2) AND ($3='' OR status=$3)
		AND `+allowed+` ORDER BY requested_at DESC,id`, args...)
	if err != nil {
		return reply{}, err
	}
	requests, err := collect(rows, scanKeyRequest)
	return respond(http.StatusOK, map[string][]keyRequest{"requests": requests}), err
}

func (op *operation) loadKeyRequest(p Project) (keyRequest, error) {
	return scanKeyRequest(op.row(`SELECT `+keyRequestFields+` FROM gateway_key_requests
		WHERE workspace_id=$1 AND project_id=$2 AND id=$3 FOR UPDATE`,
		p.WorkspaceID, p.ID, op.request.PathValue("request_id")))
}

func approveKeyRequest(op *operation) (reply, error) {
	return op.decideKeyRequest(keyRequestApproved)
}

func rejectKeyRequest(op *operation) (reply, error) {
	return op.decideKeyRequest(keyRequestRejected)
}

func (op *operation) decideKeyRequest(status string) (reply, error) {
	p, err := op.pathProject(workbenchKeyApprove)
	if err == errForbidden {
		var self bool
		if queryErr := op.row(`SELECT EXISTS(SELECT 1 FROM gateway_key_requests
			WHERE workspace_id=$1 AND project_id=$2 AND id=$3 AND requested_by=$4)`,
			op.request.PathValue("workspace_id"), op.request.PathValue("project_id"),
			op.request.PathValue("request_id"), op.actor.Actor.ID).Scan(&self); queryErr != nil {
			return reply{}, queryErr
		}
		if self {
			return reply{}, errSelfKeyApproval
		}
	}
	if err != nil {
		return reply{}, err
	}
	r, err := op.loadKeyRequest(p)
	if err != nil {
		return reply{}, err
	}
	r.auditScope(&op.event)
	if r.RequestedBy == op.actor.Actor.ID {
		return reply{}, errSelfKeyApproval
	}
	if err := p.checkWritable(); err != nil {
		return reply{}, err
	}
	if r.Status != keyRequestPending || !r.RequestExpiresAt.After(op.now) {
		return reply{}, errKeyRequestState
	}
	deadline := r.RequestExpiresAt
	var reason *string
	if status == keyRequestApproved {
		var body struct {
			Note json.RawMessage `json:"note"`
		}
		if err := decode(op.request, &body, true); err != nil {
			return reply{}, err
		}
		if body.Note != nil {
			var note string
			if json.Unmarshal(body.Note, &note) != nil || note == "" || strings.ContainsRune(note, 0) {
				return reply{}, invalid("Invalid note")
			}
			reason = &note
		}
		deadline, err = op.keyRequestDeadline()
		if err != nil {
			return reply{}, err
		}
	} else {
		var body struct {
			Reason string `json:"reason"`
		}
		if err := decode(op.request, &body, false); err != nil {
			return reply{}, err
		}
		if body.Reason == "" || strings.ContainsRune(body.Reason, 0) {
			return reply{}, invalid("A reason is required")
		}
		reason = &body.Reason
	}
	r, err = scanKeyRequest(op.row(`UPDATE gateway_key_requests SET status=$2,decided_by=$3,decided_at=$4,
		reason=$5,request_expires_at=$6 WHERE id=$1 RETURNING `+keyRequestFields,
		r.ID, status, op.actor.Actor.ID, op.now, reason, deadline))
	if err != nil {
		return reply{}, err
	}
	return respond(http.StatusOK, r), op.emitKeyRequest(r, "key.request_decided")
}

func issueRequestedKey(op *operation) (reply, error) {
	p, err := op.pathProject(workbenchKeyIssue)
	if err != nil {
		return reply{}, err
	}
	r, err := op.loadKeyRequest(p)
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
	key := ProjectKey{WorkspaceID: p.WorkspaceID, ProjectID: p.ID, Name: r.Name,
		keyMetadata: keyMetadata{Environment: r.Environment, OwnerActorID: r.OwnerActorID, OwningTeam: r.OwningTeam, Description: &r.Description}}
	out, err := op.saveKey(p, key, r.ExpiresAt)
	if err != nil {
		return reply{}, err
	}
	_, err = op.exec(`UPDATE gateway_key_requests SET status='issued',key_id=$2 WHERE id=$1`, r.ID, op.event.CredentialID)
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
	event.WorkspaceID, event.ProjectID, event.RequestID = r.WorkspaceID, r.ProjectID, r.ID
}

func (op *operation) emitKeyRequest(r keyRequest, eventType string) error {
	return op.emit(governanceEvent{Type: eventType, ProjectID: r.ProjectID, WorkspaceIDs: []string{r.WorkspaceID},
		Subject: eventSubject{Kind: "key_request", ID: r.ID},
		Data:    map[string]string{"request_id": r.ID, "status": r.Status}})
}

func (op *operation) expireKeyRequests() error {
	rows, err := op.rows(`UPDATE gateway_key_requests SET status='expired'
		WHERE status IN ('pending','approved') AND request_expires_at <= $1 RETURNING id,workspace_id,project_id`, op.now)
	if err != nil {
		return err
	}
	expired, err := collect(rows, func(row scanner) (keyRequest, error) {
		r := keyRequest{Status: keyRequestExpired}
		err := row.Scan(&r.ID, &r.WorkspaceID, &r.ProjectID)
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
