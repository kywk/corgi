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
	const alert = "/v1/admin/workspaces/{workspace_id}/projects/{project_id}/api-keys/{lineage}/cost-alerts/{currency}"
	g.route("PUT "+alert, workbenchBudgetWrite, "key.cost_alert.put", putKeyCostAlert)
	g.route("DELETE "+alert, workbenchBudgetWrite, "key.cost_alert.delete", deleteKeyCostAlert)
}

func (op *operation) costAlertKey() (ProjectKey, error) {
	if !op.namedReleaseActor() {
		return ProjectKey{}, errForbidden
	}
	p, err := op.pathProject(workbenchBudgetWrite)
	if err != nil {
		return ProjectKey{}, err
	}
	key, err := op.lineage(p.WorkspaceID, op.request.PathValue("lineage"))
	if err != nil {
		return ProjectKey{}, err
	}
	if p.Status == "archived" || key.RevokedAt != nil {
		return ProjectKey{}, errState
	}
	var enabled bool
	if err := op.row("SELECT enabled FROM gateway_consumers WHERE workspace_id=$1 AND project_id=$2 AND lineage_id=$3", p.WorkspaceID, p.ID, key.LineageID).Scan(&enabled); err != nil {
		return ProjectKey{}, missing(err)
	}
	if !enabled {
		return ProjectKey{}, errNotFound
	}
	key.ProjectID = p.ID
	op.event.ResourceID = key.LineageID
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
	if _, err := op.exec(`INSERT INTO gateway_key_cost_alerts (workspace_id,project_id,lineage_id,currency,period,warning_micros)
		VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT (workspace_id,project_id,lineage_id,currency) DO UPDATE
		SET period=excluded.period,warning_micros=excluded.warning_micros`,
		key.WorkspaceID, key.ProjectID, key.LineageID, currency, alert.Period, alert.WarningMicros); err != nil {
		return reply{}, err
	}
	_, err = op.exec(`SELECT gateway_observe_key_cost($1,$2,$3,$4,$5,$6,$6)`,
		key.WorkspaceID, key.ProjectID, key.ID, key.LineageID, currency, op.now)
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
	_, err = op.exec(`DELETE FROM gateway_key_cost_alerts WHERE workspace_id=$1 AND project_id=$2 AND lineage_id=$3 AND currency=$4`,
		key.WorkspaceID, key.ProjectID, key.LineageID, currency)
	return respond(http.StatusNoContent, nil), err
}
