package gateway

import (
	"net/http"
	"regexp"
	"strings"
)

var costUnsigned = regexp.MustCompile(`^[0-9]+$`)

type keyCostAlert struct {
	Period        string `json:"period"`
	WarningMicros string `json:"warning_micros"`
}

func (g *Gateway) keyCostAlertRoutes() {
	g.route("PUT /v1/admin/projects/{project_id}/keys/{key_id}/cost-alerts/{currency}", workbenchBudgetWrite, "key.cost_alert.put", putKeyCostAlert)
	g.route("DELETE /v1/admin/projects/{project_id}/keys/{key_id}/cost-alerts/{currency}", workbenchBudgetWrite, "key.cost_alert.delete", deleteKeyCostAlert)
}

func (op *operation) costAlertKey() (ProjectKey, error) {
	p, err := op.managedProject()
	if err != nil {
		return ProjectKey{}, err
	}
	key, err := scanKey(op.row("SELECT "+keyFields+" FROM gateway_keys WHERE project_id=$1 AND id=$2",
		p.ID, op.request.PathValue("key_id")))
	if err != nil {
		return ProjectKey{}, err
	}
	if err := op.authorize(workbenchBudgetWrite, keyScope(p.ID, key)); err != nil {
		return ProjectKey{}, err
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
	_, err = op.exec(`SELECT gateway_observe_cost_budget($1,$2,$3,$4,$4)`,
		op.request.PathValue("workspace_id"), op.request.PathValue("project_id"), op.request.PathValue("currency"), op.now)
	return out, err
}
