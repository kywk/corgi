package gateway

import (
	"encoding/json"
	"net/http"
	"time"
)

type rudyWorkspaceChecks struct {
	ScopeAvailable bool                `json:"scope_available"`
	BudgetReady    bool                `json:"budget_ready"`
	TokenCeiling   int64               `json:"validation_limit_tokens"`
	Quota          rudyValidationQuota `json:"quota"`
}

type rudyWorkspacePreflight struct {
	ID          string              `json:"preflight_id"`
	WorkspaceID string              `json:"workspace_id"`
	RequestedBy string              `json:"requested_by"`
	CheckedAt   time.Time           `json:"checked_at"`
	ExpiresAt   time.Time           `json:"expires_at"`
	Checks      rudyWorkspaceChecks `json:"checks"`
	AppliedAt   *time.Time          `json:"applied_at,omitempty"`
}

func (g *Gateway) rudyWorkspaceRoutes() {
	g.route("POST /v1/admin/workbench/rudy/workspaces/preflights", adminSession, "rudy.workspace.preflight", preflightRudyWorkspace)
	g.route("GET /v1/admin/workbench/rudy/workspaces/preflights/{preflight_id}", adminSession, "", getRudyWorkspacePreflight)
	g.route("POST /v1/admin/workbench/rudy/workspaces/preflights/{preflight_id}/apply", adminSession, "rudy.workspace.apply", applyRudyWorkspace)
}

// A new Workspace has no parent scope from which a scoped grant can inherit.
func (op *operation) authorizeRudyWorkspace() error {
	if !op.namedReleaseActor() {
		return errForbidden
	}
	_, err := op.authorizeWorkbench(workbenchProjectWrite, workbenchScope{})
	return err
}

func (op *operation) rudyWorkspaceChecks(id string, ceiling int64) (rudyWorkspaceChecks, error) {
	var checks rudyWorkspaceChecks
	if err := op.row(`SELECT NOT EXISTS (SELECT 1 FROM gateway_workbench_workspaces WHERE id=$1)`, id).
		Scan(&checks.ScopeAvailable); err != nil {
		return checks, err
	}
	quota, err := op.rudyValidationQuota()
	checks.Quota, checks.TokenCeiling, checks.BudgetReady = quota, ceiling, ceiling <= quota.RemainingTokens
	return checks, err
}

func preflightRudyWorkspace(op *operation) (reply, error) {
	if err := op.authorizeRudyWorkspace(); err != nil {
		return reply{}, err
	}
	var body struct {
		WorkspaceID string `json:"workspace_id"`
		Ceiling     *int64 `json:"validation_limit_tokens"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if !validID(body.WorkspaceID) || body.Ceiling == nil || *body.Ceiling < 0 || *body.Ceiling > rudyValidationDailyTokens {
		return reply{}, invalid("Expected Workspace ID and a validation limit within the platform quota")
	}
	checks, err := op.rudyWorkspaceChecks(body.WorkspaceID, *body.Ceiling)
	if err != nil {
		return reply{}, err
	}
	id, err := randomID("workspace-preflight-")
	if err != nil {
		return reply{}, err
	}
	p := rudyWorkspacePreflight{ID: id, WorkspaceID: body.WorkspaceID, RequestedBy: op.actor.Actor.ID,
		CheckedAt: op.now, ExpiresAt: op.now.Add(5 * time.Minute), Checks: checks}
	if checks.Quota.ResetsAt.Before(p.ExpiresAt) {
		p.ExpiresAt = checks.Quota.ResetsAt
	}
	data, err := json.Marshal(checks)
	if err != nil {
		return reply{}, err
	}
	_, err = op.exec(`INSERT INTO gateway_rudy_workspace_preflights (id,workspace_id,requested_by,checked_at,expires_at,checks)
		VALUES ($1,$2,$3,$4,$5,$6)`, p.ID, p.WorkspaceID, p.RequestedBy, p.CheckedAt, p.ExpiresAt, data)
	op.event.WorkspaceID, op.event.RequestID = p.WorkspaceID, p.ID
	if !checks.ScopeAvailable || !checks.BudgetReady {
		op.event.Outcome = "blocked"
	}
	return respond(http.StatusCreated, p), err
}

func (op *operation) requestedRudyWorkspacePreflight() (rudyWorkspacePreflight, error) {
	var p rudyWorkspacePreflight
	if err := op.authorizeRudyWorkspace(); err != nil {
		return p, err
	}
	id := op.request.PathValue("preflight_id")
	if !validID(id) {
		return p, invalid("Invalid preflight_id")
	}
	var data []byte
	if err := op.row(`SELECT id,workspace_id,requested_by,checked_at,expires_at,checks,applied_at
		FROM gateway_rudy_workspace_preflights WHERE id=$1 AND requested_by=$2`, id, op.actor.Actor.ID).
		Scan(&p.ID, &p.WorkspaceID, &p.RequestedBy, &p.CheckedAt, &p.ExpiresAt, &data, &p.AppliedAt); err != nil {
		return p, missing(err)
	}
	asUTC(&p.CheckedAt)
	asUTC(&p.ExpiresAt)
	asUTC(p.AppliedAt)
	return p, json.Unmarshal(data, &p.Checks)
}

func getRudyWorkspacePreflight(op *operation) (reply, error) {
	p, err := op.requestedRudyWorkspacePreflight()
	return respond(http.StatusOK, p), err
}

func applyRudyWorkspace(op *operation) (reply, error) {
	p, err := op.requestedRudyWorkspacePreflight()
	if err != nil {
		return reply{}, err
	}
	var body struct {
		Confirmed bool `json:"confirmed"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if !body.Confirmed {
		return reply{}, invalid("Workspace creation requires confirmation")
	}
	op.event.WorkspaceID, op.event.RequestID = p.WorkspaceID, p.ID
	if p.AppliedAt != nil {
		op.event.Action = ""
		return respond(http.StatusOK, p), nil
	}
	if !p.ExpiresAt.After(op.now) {
		return reply{}, errReleaseDependencies
	}
	if !p.Checks.ScopeAvailable || !p.Checks.BudgetReady {
		return reply{}, errReleaseBlocked
	}
	quota, err := op.rudyValidationQuota()
	if err != nil {
		return reply{}, err
	}
	if quota.RemainingTokens < p.Checks.TokenCeiling {
		return reply{}, errRudyQuota
	}
	result, err := op.exec(`INSERT INTO gateway_workbench_workspaces (id) VALUES ($1) ON CONFLICT DO NOTHING`, p.WorkspaceID)
	if err != nil {
		return reply{}, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return reply{}, err
	}
	if count != 1 {
		return reply{}, errVersion
	}
	_, err = op.exec(`UPDATE gateway_rudy_workspace_preflights SET applied_at=$2 WHERE id=$1`, p.ID, op.now)
	p.AppliedAt = &op.now
	return respond(http.StatusCreated, p), err
}
