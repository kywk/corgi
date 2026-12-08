package gateway

import (
	"net/http"
	"regexp"
	"slices"
	"strings"
)

var costUnsigned = regexp.MustCompile(`^[0-9]+$`)

type keyCostAlert struct {
	Period        string `json:"period"`
	WarningMicros string `json:"warning_micros"`
}

func (g *Gateway) keyCostAlertRoutes() {
	access := workbenchWorkspaceRoute(workbenchBudgetWrite, RoleProjectAdmin)
	// A Key may be limited to a Workspace. Authorize its stored scope after
	// authenticating the administrator and resolving mapped budget grants.
	g.route("PUT /v1/admin/projects/{project_id}/keys/{key_id}/cost-alerts/{currency}", adminSession, "key.cost_alert.put", putKeyCostAlert, access)
	g.route("DELETE /v1/admin/projects/{project_id}/keys/{key_id}/cost-alerts/{currency}", adminSession, "key.cost_alert.delete", deleteKeyCostAlert, access)
}

func (op *operation) costAlertKey() (ProjectKey, error) {
	grants := op.adminGrants("", RolePlatformAdmin, RoleProjectAdmin)
	if len(grants) == 0 && !op.hasWorkbenchRouteAction() {
		return ProjectKey{}, errForbidden
	}
	projectID := op.request.PathValue("project_id")
	if !slices.ContainsFunc(grants, func(g Grant) bool {
		return g.Scope.ProjectID == "" || g.Scope.ProjectID == projectID
	}) {
		return ProjectKey{}, errNotFound
	}
	p, err := op.managedProject()
	if err != nil {
		return ProjectKey{}, err
	}
	key, err := scanKey(op.row("SELECT "+keyFields+" FROM gateway_keys WHERE project_id=$1 AND id=$2",
		p.ID, op.request.PathValue("key_id")))
	if err != nil {
		return ProjectKey{}, err
	}
	covers := func(workspaceID string) bool {
		return slices.ContainsFunc(grants, func(g Grant) bool { return g.Scope.covers(Scope{p.ID, workspaceID}) })
	}
	if !covers("") {
		if key.Role != RoleProject || len(key.WorkspaceIDs) == 0 {
			return ProjectKey{}, errNotFound
		}
		for _, workspaceID := range key.WorkspaceIDs {
			if !covers(workspaceID) {
				return ProjectKey{}, errNotFound
			}
		}
	}
	op.event.ResourceID = key.ID
	if len(key.WorkspaceIDs) == 1 {
		op.event.WorkspaceID = key.WorkspaceIDs[0]
	}
	return key, nil
}

func putKeyCostAlert(op *operation) (reply, error) {
	key, err := op.costAlertKey()
	if err != nil {
		return reply{}, err
	}
	currency := op.request.PathValue("currency")
	var alert keyCostAlert
	if err := decode(op.request, &alert, false); err != nil {
		return reply{}, err
	}
	if !agentCurrency.MatchString(currency) || (alert.Period != "day" && alert.Period != "month") ||
		!costUnsigned.MatchString(alert.WarningMicros) {
		return reply{}, invalid("Invalid currency, alert period or warning threshold")
	}
	alert.WarningMicros = strings.TrimLeft(alert.WarningMicros, "0")
	if alert.WarningMicros == "" {
		alert.WarningMicros = "0"
	}
	if _, err := op.exec(`INSERT INTO gateway_key_cost_alerts (project_id,lineage_id,currency,period,warning_micros)
		VALUES ($1,$2,$3,$4,$5) ON CONFLICT (project_id,lineage_id,currency) DO UPDATE
		SET period=excluded.period,warning_micros=excluded.warning_micros`,
		key.ProjectID, key.LineageID, currency, alert.Period, alert.WarningMicros); err != nil {
		return reply{}, err
	}
	_, err = op.exec(`SELECT gateway_observe_key_cost($1,$2,$3,$4,$5,$5)`, key.ProjectID, key.ID, key.LineageID, currency, op.now)
	return respond(http.StatusOK, alert), err
}

func deleteKeyCostAlert(op *operation) (reply, error) {
	key, err := op.costAlertKey()
	if err != nil {
		return reply{}, err
	}
	currency := op.request.PathValue("currency")
	if !agentCurrency.MatchString(currency) {
		return reply{}, errNotFound
	}
	_, err = op.exec(`DELETE FROM gateway_key_cost_alerts WHERE project_id=$1 AND lineage_id=$2 AND currency=$3`,
		key.ProjectID, key.LineageID, currency)
	return respond(http.StatusNoContent, nil), err
}

func putCostBudgetWithEvents(op *operation) (reply, error) {
	out, err := putCostBudget(op)
	if err != nil {
		return out, err
	}
	_, err = op.exec(`SELECT gateway_observe_cost_budget($1,$2,$3,$3)`,
		op.request.PathValue("project_id"), op.request.PathValue("currency"), op.now)
	return out, err
}
