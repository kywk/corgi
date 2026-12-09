package gateway

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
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
	ID               string     `json:"id"`
	ProjectID        string     `json:"project_id"`
	WorkspaceIDs     []string   `json:"workspace_ids"`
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

const keyRequestFields = `id,project_id,workspace_ids,name,owner_actor_id,owning_team,description,
	expires_at,replaces_lineage_id,status,requested_by,requester_kind,decided_by,decided_at,reason,request_expires_at,key_id`

func scanKeyRequest(row scanner) (keyRequest, error) {
	r := keyRequest{Environment: keyEnvironmentProd}
	err := row.Scan(&r.ID, &r.ProjectID, pq.Array(&r.WorkspaceIDs), &r.Name, &r.OwnerActorID, &r.OwningTeam, &r.Description,
		&r.ExpiresAt, &r.ReplacesLineage, &r.Status, &r.RequestedBy, &r.requesterKind, &r.DecidedBy, &r.DecidedAt,
		&r.Reason, &r.RequestExpiresAt, &r.KeyID)
	asUTC(r.ExpiresAt)
	asUTC(r.DecidedAt)
	asUTC(&r.RequestExpiresAt)
	return r, missing(err)
}

func (g *Gateway) keyRequestRoutes() {
	g.route("POST /v1/admin/projects/{project_id}/key-requests", adminSession, "key.request.submit", submitKeyRequest)
	g.route("GET /v1/admin/key-requests", adminSession, "", listKeyRequests)
	g.route("POST /v1/admin/projects/{project_id}/key-requests/{request_id}/approve", adminSession, "key.request.approve", approveKeyRequest)
	g.route("POST /v1/admin/projects/{project_id}/key-requests/{request_id}/reject", adminSession, "key.request.reject", rejectKeyRequest)
	g.route("POST /v1/admin/projects/{project_id}/key-requests/{request_id}/issue", adminSession, "key.request.issue", issueRequestedKey)
}

func (op *operation) keyRequestScopes(action, projectID string) ([]Scope, error) {
	roles := []Role{RolePlatformAdmin}
	if action == workbenchKeyIssue {
		roles = append(roles, RoleProjectAdmin)
	}
	grants := op.adminGrants("", roles...)
	var scopes []Scope
	for _, grant := range grants {
		if grant.Scope == (Scope{}) {
			return []Scope{{}}, nil
		}
		scopes = append(scopes, grant.Scope)
	}
	if !op.hasWorkbenchAction(action) {
		if len(scopes) == 0 {
			return nil, errForbidden
		}
		return scopes, nil
	}
	mapped, err := op.workbenchLegacyGrants(workbenchWorkspaceRoute(action, RoleProjectAdmin), projectID)
	for _, grant := range mapped {
		scopes = append(scopes, grant.Scope)
	}
	return scopes, err
}

func keyRequestScopeVisible(scopes []Scope, target Scope) bool {
	return slices.ContainsFunc(scopes, func(scope Scope) bool {
		return scope.covers(target) || target.WorkspaceID == "" && target.ProjectID == scope.ProjectID
	})
}

func keyRequestScopeCovered(scopes []Scope, projectID string, workspaces []string) bool {
	for _, workspaceID := range workspaces {
		if !keyRequestScopeVisible(scopes, Scope{projectID, workspaceID}) {
			return false
		}
	}
	return true
}

type keyRequestInput struct {
	Name            string          `json:"name"`
	WorkspaceIDs    []string        `json:"workspace_ids"`
	OwnerActorID    string          `json:"owner_actor_id"`
	OwningTeam      string          `json:"owning_team"`
	Description     string          `json:"description"`
	ExpiresAt       json.RawMessage `json:"expires_at"`
	ReplacesLineage json.RawMessage `json:"replaces_lineage_id"`
}

func submitKeyRequest(op *operation) (reply, error) {
	projectID := op.request.PathValue("project_id")
	scopes, err := op.keyRequestScopes(workbenchKeyIssue, projectID)
	if err != nil {
		return reply{}, err
	}
	if !keyRequestScopeVisible(scopes, Scope{ProjectID: projectID}) {
		return reply{}, errNotFound
	}
	var body keyRequestInput
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if !validLabel(body.Name, 256) || !validLabel(body.Description, 256) || !validID(body.OwnerActorID) || !validID(body.OwningTeam) {
		return reply{}, invalid("A valid name, description, owner_actor_id and owning_team are required")
	}
	workspaces, err := ids(body.WorkspaceIDs)
	if err != nil || len(workspaces) == 0 {
		return reply{}, invalid("A nonempty workspace_ids list is required")
	}
	if !keyRequestScopeCovered(scopes, projectID, workspaces) {
		return reply{}, errNotFound
	}
	p, err := op.managedProject()
	if err != nil {
		return reply{}, err
	}
	if !subset(workspaces, p.Limits.WorkspaceIDs) {
		return reply{}, errPolicy
	}
	var count int
	if err := op.row(`SELECT count(*) FROM gateway_workspaces WHERE project_id=$1 AND id=ANY($2)`, p.ID, pq.Array(workspaces)).Scan(&count); err != nil {
		return reply{}, err
	}
	if count != len(workspaces) {
		return reply{}, errNotFound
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
		var originalWorkspaces []string
		if err := op.row(`SELECT workspace_ids FROM gateway_keys
			WHERE project_id=$1 AND id=$2 AND COALESCE(lineage_id,id)=id AND role=$3`,
			p.ID, lineage, RoleProject).Scan(pq.Array(&originalWorkspaces)); err != nil {
			return reply{}, missing(err)
		}
		if !keyRequestScopeCovered(scopes, p.ID, originalWorkspaces) {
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
	r, err := scanKeyRequest(op.row(`INSERT INTO gateway_key_requests (id,project_id,workspace_ids,name,
		owner_actor_id,owning_team,description,expires_at,replaces_lineage_id,status,requested_by,requester_kind,requested_at,request_expires_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'pending',$10,$11,$12,$13) RETURNING `+keyRequestFields,
		id, p.ID, pq.Array(workspaces), body.Name, body.OwnerActorID, body.OwningTeam, body.Description, expires, replaces,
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
	scope := Scope{q.Get("project_id"), q.Get("workspace_id")}
	status := q.Get("status")
	if !scope.valid() || q.Has("workspace_id") && scope.WorkspaceID == "" ||
		q.Has("status") && !slices.Contains([]string{keyRequestPending, keyRequestApproved, keyRequestRejected, keyRequestExpired, keyRequestIssued}, status) {
		return reply{}, invalid("Invalid key request filters")
	}
	issue, issueErr := op.keyRequestScopes(workbenchKeyIssue, scope.ProjectID)
	approve, approveErr := op.keyRequestScopes(workbenchKeyApprove, scope.ProjectID)
	if issueErr != nil && issueErr != errForbidden {
		return reply{}, issueErr
	}
	if approveErr != nil && approveErr != errForbidden {
		return reply{}, approveErr
	}
	if issueErr == errForbidden && approveErr == errForbidden {
		return reply{}, errForbidden
	}
	available := append(slices.Clone(issue), approve...)
	if scope.ProjectID != "" && !keyRequestScopeVisible(available, scope) {
		return reply{}, errNotFound
	}
	if err := op.requireExistingScope(scope); err != nil {
		return reply{}, err
	}
	if err := op.expireKeyRequests(); err != nil {
		return reply{}, err
	}
	projects := make([]string, 0, len(available))
	for _, grant := range available {
		projects = append(projects, grant.ProjectID)
	}
	rows, err := op.rows(`SELECT `+keyRequestFields+` FROM gateway_key_requests
		WHERE ($1='' OR project_id=$1) AND ($2='' OR $2=ANY(workspace_ids)) AND ($3='' OR status=$3)
		AND ($4 OR project_id=ANY($5)) ORDER BY requested_at DESC,id`,
		scope.ProjectID, scope.WorkspaceID, status, slices.Contains(projects, ""), pq.Array(projects))
	if err != nil {
		return reply{}, err
	}
	requests, err := collect(rows, scanKeyRequest)
	requests = slices.DeleteFunc(requests, func(r keyRequest) bool {
		return !keyRequestScopeCovered(issue, r.ProjectID, r.WorkspaceIDs) && !keyRequestScopeCovered(approve, r.ProjectID, r.WorkspaceIDs)
	})
	return respond(http.StatusOK, map[string][]keyRequest{"requests": requests}), err
}

func (op *operation) loadKeyRequest() (keyRequest, error) {
	return scanKeyRequest(op.row(`SELECT `+keyRequestFields+` FROM gateway_key_requests
		WHERE project_id=$1 AND id=$2 FOR UPDATE`, op.request.PathValue("project_id"), op.request.PathValue("request_id")))
}

func approveKeyRequest(op *operation) (reply, error) {
	return op.decideKeyRequest(keyRequestApproved)
}

func rejectKeyRequest(op *operation) (reply, error) {
	return op.decideKeyRequest(keyRequestRejected)
}

func (op *operation) decideKeyRequest(status string) (reply, error) {
	projectID := op.request.PathValue("project_id")
	scopes, err := op.keyRequestScopes(workbenchKeyApprove, projectID)
	if err == errForbidden {
		var self bool
		if queryErr := op.row(`SELECT EXISTS(SELECT 1 FROM gateway_key_requests WHERE project_id=$1 AND id=$2 AND requested_by=$3)`,
			projectID, op.request.PathValue("request_id"), op.actor.Actor.ID).Scan(&self); queryErr != nil {
			return reply{}, queryErr
		}
		if self {
			return reply{}, errSelfKeyApproval
		}
	}
	if err != nil {
		return reply{}, err
	}
	r, err := op.loadKeyRequest()
	if err != nil {
		return reply{}, err
	}
	if !keyRequestScopeCovered(scopes, r.ProjectID, r.WorkspaceIDs) {
		return reply{}, errNotFound
	}
	r.auditScope(&op.event)
	if r.RequestedBy == op.actor.Actor.ID {
		return reply{}, errSelfKeyApproval
	}
	if r.Status != keyRequestPending || !r.RequestExpiresAt.After(op.now) {
		return reply{}, errKeyRequestState
	}
	if _, err := op.managedProject(); err != nil {
		return reply{}, err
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
	r, err := op.loadKeyRequest()
	if err != nil {
		return reply{}, err
	}
	if r.RequestedBy != op.actor.Actor.ID || r.requesterKind != op.actor.Actor.Kind {
		return reply{}, errNotFound
	}
	scopes, err := op.keyRequestScopes(workbenchKeyIssue, r.ProjectID)
	if err != nil {
		return reply{}, err
	}
	if !keyRequestScopeCovered(scopes, r.ProjectID, r.WorkspaceIDs) {
		return reply{}, errNotFound
	}
	r.auditScope(&op.event)
	if r.Status != keyRequestApproved || !r.RequestExpiresAt.After(op.now) || r.ExpiresAt != nil && !r.ExpiresAt.After(op.now) {
		return reply{}, errKeyRequestState
	}
	p, err := op.managedProject()
	if err != nil {
		return reply{}, err
	}
	key := ProjectKey{ProjectID: p.ID, Name: r.Name, Role: RoleProject, WorkspaceIDs: r.WorkspaceIDs,
		keyMetadata: keyMetadata{Environment: &r.Environment, OwnerActorID: &r.OwnerActorID, OwningTeam: &r.OwningTeam, Description: &r.Description}}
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
	event.ProjectID, event.RequestID = r.ProjectID, r.ID
	if len(r.WorkspaceIDs) == 1 {
		event.WorkspaceID = r.WorkspaceIDs[0]
	}
}

func (op *operation) emitKeyRequest(r keyRequest, eventType string) error {
	return op.emit(governanceEvent{Type: eventType, ProjectID: r.ProjectID, WorkspaceIDs: r.WorkspaceIDs,
		Subject: eventSubject{Kind: "key_request", ID: r.ID},
		Data:    map[string]string{"request_id": r.ID, "status": r.Status}})
}

func (op *operation) expireKeyRequests() error {
	rows, err := op.rows(`UPDATE gateway_key_requests SET status='expired'
		WHERE status IN ('pending','approved') AND request_expires_at <= $1 RETURNING id,project_id,workspace_ids`, op.now)
	if err != nil {
		return err
	}
	expired, err := collect(rows, func(row scanner) (keyRequest, error) {
		r := keyRequest{Status: keyRequestExpired}
		err := row.Scan(&r.ID, &r.ProjectID, pq.Array(&r.WorkspaceIDs))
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
