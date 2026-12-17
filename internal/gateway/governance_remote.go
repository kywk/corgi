package gateway

import (
	"database/sql"
	"net/http"
	"time"

	"github.com/whippet/corgi/internal/governance"
)

// reserveRemoteTask belongs immediately after the remote task INSERT in the
// ingress transaction. All callers hold the shared Gateway scheduling lock.
func (op *operation) reserveRemoteTask(taskID string) error {
	j := remoteJob{task: taskID}
	var w, p string
	var price AgentPricing
	err := op.row(`SELECT t.workspace_id,t.project_id,m.agent_id,m.remote_revision,
 a.pricing_kind,a.price_amount_minor,a.price_currency
 FROM gateway_tasks t JOIN gateway_publication_members m ON
 (m.workspace_id,m.project_id,m.publication_id,m.revision,m.agent_id)=
 (t.workspace_id,t.project_id,t.publication_id,t.publication_revision,t.agent_id)
 JOIN gateway_company_agents a ON a.id=m.agent_id
 WHERE t.id=$1 AND t.status='queued' AND m.kind='remote' FOR SHARE OF a`, taskID).
		Scan(&w, &p, &j.AgentID, &j.Revision, &price.Kind, &price.AmountMinor, &price.Currency)
	if err != nil {
		return err
	}
	return j.reserveFee(op, w, p, price)
}

// Admission and failover use this same check. Rechecking a hold consumes no
// additional budget and never moves exposure across a UTC period boundary.
func (j remoteJob) reserveFee(op *operation, w, p string, price AgentPricing) error {
	var at time.Time
	var minor, revision int64
	var currency string
	err := op.row(`SELECT reserved_at,amount_minor,coalesce(currency,''),remote_revision
 FROM gateway_remote_costs WHERE task_id=$1 AND agent_id=$2 AND state='reserved' FOR UPDATE`, j.task, j.AgentID).
		Scan(&at, &minor, &currency, &revision)
	existing := err == nil
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if !price.valid() || existing && (minor != price.AmountMinor || currency != price.Currency || revision != j.Revision) {
		return errCostRoute
	}
	if !existing {
		if err := op.checkTaskFee(j.task, price); err != nil {
			return err
		}
		at = op.now
	}
	var b costBudget
	if price.Kind == "fixed" {
		amount, ok := governance.FixedMicros(price.AmountMinor)
		if !ok {
			return errCostRoute
		}
		b, err = op.costBudgetFor(w, p, price.Currency)
		if err != nil {
			return err
		}
		if b.Mode == "" {
			hard, err := op.hasHardCostBudget(w, p)
			if err != nil {
				return err
			}
			if hard {
				return errCostRoute
			}
		}
		if existing {
			amount = 0
		}
		if err = op.checkCostCapacity(w, p, price.Currency, b, at, amount); err != nil {
			return err
		}
	}
	if existing {
		return nil
	}
	start, end := b.window(at)
	_, err = op.exec(`INSERT INTO gateway_remote_costs(task_id,agent_id,remote_revision,reserved_at,period_start,period_end,currency,amount_minor)
 VALUES($1,$2,$3,$4,$5,$6,nullif($7,''),$8)`, j.task, j.AgentID, j.Revision, at, start, end, price.Currency, price.AmountMinor)
	if err != nil {
		return err
	}
	if b.Mode != "" {
		if _, err = op.exec("SELECT gateway_observe_cost_budget($1,$2,$3,$4,$4)", w, p, price.Currency, at); err != nil {
			return err
		}
	}
	return j.audit(op, "reserved", "")
}

// Only a final cumulative receipt can fill a missing count. Delivery is
// reconciled separately by the transport and cannot be asserted by this API.
func reconcileRemoteUsage(op *operation) (reply, error) {
	p, err := op.pathProject(workbenchBudgetWrite)
	if err != nil {
		return reply{}, err
	}
	if err = p.checkWritable(); err != nil {
		return reply{}, err
	}
	var body struct {
		AttemptID  string `json:"attempt_id"`
		DispatchID string `json:"dispatch_id"`
		Usage      *int64 `json:"usage_count,string"`
	}
	if err = decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if !validID(body.AttemptID) || !validID(body.DispatchID) || body.Usage == nil || *body.Usage < 0 {
		return reply{}, invalid("Invalid remote usage receipt")
	}
	var usage *int64
	var state string
	err = op.row(`SELECT t.id,t.user_id,t.consumer_id,t.publication_id,t.publication_revision,r.agent_id,r.usage_count,r.reconciliation_state
 FROM gateway_tasks t JOIN gateway_remote_attempts r ON r.attempt_id=t.attempt_id
 WHERE t.workspace_id=$1 AND t.project_id=$2 AND r.attempt_id=$3 AND r.dispatch_id=$4
 AND t.status IN ('succeeded','failed','cancelled','rejected') AND r.delivery_state='delivered'
 FOR UPDATE OF t,r`, p.WorkspaceID, p.ID, body.AttemptID, body.DispatchID).
		Scan(&op.event.TaskID, &op.event.UserID, &op.event.TargetActorID, &op.event.ResourceID, &op.event.Revision, &op.event.AgentID, &usage, &state)
	if err != nil {
		return reply{}, missing(err)
	}
	op.event.AttemptID, op.event.RequestID = body.AttemptID, body.DispatchID
	if usage != nil && *usage != *body.Usage {
		return reply{}, errConflict
	}
	if usage == nil {
		if state != "pending" {
			return reply{}, errState
		}
		_, err = op.exec(`UPDATE gateway_remote_attempts SET usage_count=$2,usage_source='manual',reconciliation_state='resolved' WHERE attempt_id=$1`, body.AttemptID, *body.Usage)
		if err != nil {
			return reply{}, err
		}
	}
	return respond(http.StatusOK, map[string]string{"reconciliation_state": "resolved"}), nil
}
