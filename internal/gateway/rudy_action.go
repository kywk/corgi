package gateway

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"
)

func (g *Gateway) rudyActionRoutes() {
	g.route("POST /v1/admin/rudy/actions/previews", gateSession, "rudy.action.preview", previewRudyAction)
	g.route("GET /v1/admin/rudy/actions/previews/{id}", gateSession, "", getRudyAction)
	g.route("POST /v1/admin/rudy/actions/previews/{id}/apply", gateSession, "rudy.action.apply", applyRudyAction)
}

type rudyActionPreview struct {
	ID               string          `json:"id"`
	Status           string          `json:"status"`
	Target           string          `json:"target"`
	Before           json.RawMessage `json:"before"`
	After            json.RawMessage `json:"after"`
	Impact           string          `json:"impact"`
	ApprovalRequired bool            `json:"approval_required"`
	ExpiresAt        time.Time       `json:"expires_at"`
	ProjectID        string          `json:"project_id,omitempty"`
	ResultVersion    int64           `json:"result_version,omitempty"`
	AuditRef         string          `json:"audit_ref,omitempty"`
}

type rudyActionScope struct {
	Action    string `json:"action"`
	Workspace string `json:"workspace_id"`
}
type rudyProjectCreate struct {
	rudyActionScope
	Slug *string `json:"slug,omitempty"`
	Name string  `json:"name"`
}
type rudyBudgetUpdate struct {
	rudyActionScope
	Project  string `json:"project_id"`
	Currency string `json:"currency"`
	budgetWrite
}
type rudyChatReorder struct {
	Action   string          `json:"action"`
	Expected *int64          `json:"expected_version"`
	Routes   []rudyChatRoute `json:"routes"`
}

// Decode a closed union so a field belonging to another action is also rejected.
func parseRudyAction(raw json.RawMessage) (any, error) {
	var tag struct {
		Action string `json:"action"`
	}
	if err := json.Unmarshal(raw, &tag); err != nil {
		return nil, invalid("Invalid action")
	}
	var input any
	switch tag.Action {
	case "project.create":
		input = &rudyProjectCreate{}
	case "budget.update":
		input = &rudyBudgetUpdate{}
	case "rudy.chat.reorder":
		input = &rudyChatReorder{}
	default:
		return nil, invalid("Unsupported Rudy action")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(input); err != nil {
		return nil, invalid("Invalid action fields")
	}
	return input, nil
}

func (op *operation) authorizeRudyAction(input any) error {
	if !op.namedReleaseActor() {
		return errForbidden
	}
	switch a := input.(type) {
	case *rudyProjectCreate:
		op.event.ReasonCode = a.Action
		if !validID(a.Workspace) {
			return invalid("Invalid project scope")
		}
		op.event.WorkspaceID = a.Workspace
		return op.authorizeScope(workbenchProjectWrite, a.Workspace, "")
	case *rudyBudgetUpdate:
		op.event.ReasonCode = a.Action
		if !validID(a.Workspace) || !validID(a.Project) {
			return invalid("Invalid budget scope")
		}
		op.event.WorkspaceID, op.event.ProjectID = a.Workspace, a.Project
		if err := op.authorizeScope(workbenchCostRead, a.Workspace, a.Project); err != nil {
			return err
		}
		return op.authorizeScope(workbenchBudgetWrite, a.Workspace, a.Project)
	case *rudyChatReorder:
		op.event.ReasonCode = a.Action
		return op.authorizeRudyGateway()
	}
	return errForbidden
}

func (a rudyChatReorder) permutation(current []rudyChatRoute) bool {
	if len(current) != len(a.Routes) || len(current) < 2 || len(current) > rudyChatMaxRoutes || slices.Equal(current, a.Routes) {
		return false
	}
	for _, route := range current {
		if !slices.Contains(a.Routes, route) {
			return false
		}
	}
	return true
}

// Both phases read live domain state in the Gateway transaction. Only apply
// invokes the same writers as the dedicated forms.
func (op *operation) runRudyAction(input any, p *rudyActionPreview, apply bool) error {
	switch a := input.(type) {
	case *rudyProjectCreate:
		project := Project{WorkspaceID: a.Workspace, Slug: a.Slug, Name: a.Name, PolicyVersion: 1, projectStatusFields: projectStatusFields{Status: projectActive}}
		if err := op.validateNewProject(&project); err != nil {
			return err
		}
		p.Target, p.Impact = a.Workspace, "建立空專案，後續設定須另行授權"
		if a.Slug != nil {
			p.Target += "/" + *a.Slug
		}
		if apply {
			created, err := op.insertProject(project)
			if err != nil {
				return err
			}
			result := created.body.(Project)
			p.ProjectID, p.ResultVersion = result.ID, result.PolicyVersion
		} else if a.Slug != nil {
			if _, err := op.resolveProjectRef(a.Workspace, *a.Slug); err == nil {
				return errState
			} else if err != errNotFound {
				return err
			}
		}
	case *rudyBudgetUpdate:
		if err := a.validate(a.Currency); err != nil {
			return err
		}
		project, err := op.project(a.Workspace, a.Project)
		if err != nil {
			return err
		}
		if err := project.checkWritable(); err != nil {
			return err
		}
		op.event.PolicyVersion = project.PolicyVersion
		p.Target, p.Impact = a.Workspace+"/"+a.Project+"/"+a.Currency, "依 UTC 週期警示，超額仍可執行"
		if a.Mode == "hard" {
			p.Impact = "依 UTC 週期警示，阻擋超出上限的預留"
		}
		if apply {
			b, err := op.saveCostBudget(project, a.Currency, a.budgetWrite)
			p.ResultVersion = b.Version
			return err
		}
		b, err := op.costBudgetFor(a.Workspace, a.Project, a.Currency)
		if err != nil {
			return err
		}
		if b.Version != *a.Expected {
			return errVersion
		}
		if b.Version != 0 {
			p.Before, err = json.Marshal(b)
			return err
		}
	case *rudyChatReorder:
		if a.Expected == nil || *a.Expected < 0 || len(a.Routes) < 2 || len(a.Routes) > rudyChatMaxRoutes {
			return invalid("Expected routing version and ordered routes")
		}
		deadline := p.ExpiresAt
		current, err := op.validateRudyRoutes(*a.Expected, a.Routes, &deadline)
		if err != nil {
			return err
		}
		if !a.permutation(current.Routes) {
			return invalid("Only reordering existing routes is allowed")
		}
		p.Target, p.Impact = "rudy-chat", "調整平台客服模型嘗試順序，保留資料政策"
		if apply {
			p.ResultVersion = current.Version + 1
			_, err = op.commitRudyRoutes(rudyChatRouting{Version: p.ResultVersion, Routes: a.Routes})
			return err
		}
		p.ExpiresAt = deadline
		p.Before, err = json.Marshal(current)
		return err
	default:
		return errForbidden
	}
	return nil
}

const actionSealScope = "rudy-action"

func previewRudyAction(op *operation) (reply, error) {
	var raw json.RawMessage
	if err := decode(op.request, &raw, false); err != nil {
		return reply{}, err
	}
	input, err := parseRudyAction(raw)
	if err != nil {
		return reply{}, err
	}
	if err := op.authorizeRudyAction(input); err != nil {
		return reply{}, err
	}
	p := rudyActionPreview{Status: "preview", ExpiresAt: op.now.Add(10 * time.Minute).Truncate(time.Microsecond)}
	if err := op.runRudyAction(input, &p, false); err != nil {
		return reply{}, err
	}
	p.ID, err = randomID("action-")
	if err != nil {
		return reply{}, err
	}
	p.After, err = json.Marshal(input)
	if err != nil {
		return reply{}, err
	}
	actor := op.actor.Actor.ID
	sealed, err := op.sealRudyPreview(p)
	if err != nil {
		return reply{}, err
	}
	_, err = op.exec(`INSERT INTO gateway_rudy_action_previews(id,actor_id,sealed_preview,input_digest,expires_at) VALUES ($1,$2,$3,$4,$5)`, p.ID, actor, sealed, jsonHash(input), p.ExpiresAt)
	op.event.RequestID, op.event.ResourceID = p.ID, p.Target
	return respond(http.StatusCreated, p), err
}

func (op *operation) sealRudyPreview(p rudyActionPreview) ([]byte, error) {
	data, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	return op.gateway.sealCredential(actionSealScope, op.actor.Actor.ID+"/"+p.ID, string(data))
}

func (op *operation) readRudyAction(apply bool) (reply, error) {
	if !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
	actor, id := op.actor.Actor.ID, op.request.PathValue("id")
	if !validID(id) {
		return reply{}, invalid("Invalid preview id")
	}
	var confirmation struct {
		Confirmed bool   `json:"confirmed"`
		RequestID string `json:"request_id"`
	}
	query := `SELECT sealed_preview,input_digest,expires_at,COALESCE(request_id,''),COALESCE(result_version,0)
		FROM gateway_rudy_action_previews WHERE actor_id=$1 AND id=$2`
	if apply {
		if err := decode(op.request, &confirmation, false); err != nil {
			return reply{}, err
		}
		if !confirmation.Confirmed || !validID(confirmation.RequestID) {
			return reply{}, invalid("Confirm with a request_id")
		}
		query += " FOR UPDATE"
	}
	var sealed, digest []byte
	var deadline time.Time
	var request string
	var version int64
	if err := op.row(query, actor, id).Scan(&sealed, &digest, &deadline, &request, &version); err != nil {
		return reply{}, missing(err)
	}
	data, err := op.gateway.openCredential(actionSealScope, actor+"/"+id, sealed)
	if err != nil {
		return reply{}, err
	}
	var p rudyActionPreview
	if err := json.Unmarshal([]byte(data), &p); err != nil {
		return reply{}, err
	}
	if deadline.Before(p.ExpiresAt) {
		p.ExpiresAt = deadline.UTC()
	}
	input, err := parseRudyAction(p.After)
	if err != nil {
		return reply{}, err
	}
	if !bytes.Equal(digest, jsonHash(input)) {
		return reply{}, errConflict
	}
	if err := op.authorizeRudyAction(input); err != nil {
		return reply{}, err
	}
	op.event.RequestID, op.event.ResourceID = id, p.Target
	switch {
	case version != 0:
		if apply && request != confirmation.RequestID {
			return reply{}, errConflict
		}
		op.event.Action = ""
		p.Status, p.ResultVersion, p.AuditRef = "applied", version, id
	case !op.now.Before(p.ExpiresAt):
		if apply {
			return reply{}, errState
		}
		p.Status = "expired"
	case apply:
		var used bool
		if err := op.row(`SELECT EXISTS(SELECT 1 FROM gateway_rudy_action_previews WHERE actor_id=$1 AND request_id=$2)`, actor, confirmation.RequestID).Scan(&used); err != nil {
			return reply{}, err
		}
		if used {
			return reply{}, errConflict
		}
		if err := op.runRudyAction(input, &p, true); err != nil {
			return reply{}, err
		}
		// Persist the issued ID in the sealed receipt without changing the confirmed input.
		if p.ProjectID != "" {
			sealed, err = op.sealRudyPreview(p)
			if err != nil {
				return reply{}, err
			}
		}
		err = op.row(`UPDATE gateway_rudy_action_previews SET request_id=$2,result_version=$3,applied_at=$4,sealed_preview=$5
			WHERE id=$1 AND request_id IS NULL AND expires_at>$4 RETURNING result_version`, id, confirmation.RequestID, p.ResultVersion, op.now, sealed).Scan(&p.ResultVersion)
		if errors.Is(err, sql.ErrNoRows) {
			return reply{}, errConflict
		}
		if err != nil {
			return reply{}, err
		}
		op.event.ResourceID, op.event.Revision = p.Target, p.ResultVersion
		p.Status, p.AuditRef = "applied", id
	}
	return respond(http.StatusOK, p), nil
}

func getRudyAction(op *operation) (reply, error)   { return op.readRudyAction(false) }
func applyRudyAction(op *operation) (reply, error) { return op.readRudyAction(true) }
