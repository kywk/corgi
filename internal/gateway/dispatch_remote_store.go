package gateway

import (
	"database/sql"
	"encoding/json"
	"slices"
	"time"

	"github.com/whippet/corgi/internal/artifact"
)

// Evaluate the current grants against the pinned revision, never the latest
// endpoint. Matching the principal's scoped message is the ingress's job.
func (j remoteJob) admit(op *operation, price AgentPricing) (string, error) {
	var w, p string
	var key schedulingKeyLimit
	var stored AgentPricing
	action := "invoke"
	if j.attempt != "" {
		action = "resume"
	}
	err := op.row(`SELECT t.workspace_id,t.project_id,coalesce(t.source_lineage_id,t.key_lineage_id,''),coalesce(l.max_concurrency,0),
 a.pricing_kind,a.price_amount_minor,a.price_currency
 FROM gateway_tasks t `+closedTaskEpochJoin+` JOIN gateway_workspaces w ON w.id=t.workspace_id AND w.status='active'
 JOIN gateway_projects p ON p.workspace_id=w.id AND p.id=t.project_id
 JOIN gateway_publications b ON (b.workspace_id,b.project_id,b.id)=(w.id,p.id,t.publication_id)
 JOIN gateway_consumers c ON c.workspace_id=w.id AND c.project_id=p.id AND c.id=t.consumer_id
 JOIN gateway_access_clients ac ON (ac.workspace_id,ac.id)=(c.workspace_id,c.access_client_id)
 JOIN gateway_access_client_projects cp ON (cp.workspace_id,cp.access_client_id,cp.project_id)=(c.workspace_id,c.access_client_id,c.project_id)
 JOIN gateway_agent_grants g ON g.workspace_id=w.id AND g.agent_id=$2 AND g.enabled
 JOIN gateway_company_agents a ON a.id=g.agent_id AND a.enabled AND a.deleted_at IS NULL AND a.capability=t.capability
 JOIN gateway_remote_agents r ON r.agent_id=a.id AND r.approved_revision=$3 AND NOT r.incompatible AND r.health='healthy'
 JOIN gateway_project_agents x ON x.workspace_id=w.id AND x.project_id=p.id AND x.agent_id=a.id AND x.remote_revision=$3
 JOIN gateway_publication_members m ON (m.workspace_id,m.project_id,m.publication_id,m.revision,m.agent_id,m.remote_revision)=
 (w.id,p.id,b.id,t.publication_revision,x.agent_id,x.remote_revision)
 LEFT JOIN gateway_keys k ON (k.workspace_id,k.lineage_id,k.id)=(coalesce(t.source_workspace_id,t.workspace_id),coalesce(t.source_lineage_id,t.key_lineage_id),coalesce(t.source_key_id,t.key_id))
 LEFT JOIN gateway_key_lineages l ON (l.workspace_id,l.lineage_id)=(k.workspace_id,k.lineage_id)
 WHERE t.id=$1 AND t.principal_id=t.user_id
 AND (closed.epoch IS NOT NULL OR p.policy->'capabilities' ? t.capability) AND NOT EXISTS (
 SELECT FROM gateway_release_revisions h WHERE (h.workspace_id,h.project_id,h.agent_id)=(w.id,p.id,a.id)
 AND h.revision>m.assignment_revision AND h.settings IS NULL)
 AND (closed.epoch IS NOT NULL OR (b.enabled AND ac.enabled AND cp.enabled
 AND $4=ANY(cp.actions) AND ('*'=ANY(cp.targets) OR b.alias=ANY(cp.targets))))
 AND ((t.subproject_execution AND c.enabled AND k.id IS NOT NULL) OR (k.id IS NOT NULL AND l.lineage_id=c.lineage_id) OR
 (t.key_id IS NULL AND c.lineage_id IS NULL AND c.enabled AND $4=ANY(c.actions)
 AND ('*'=ANY(c.targets) OR b.alias=ANY(c.targets)) AND EXISTS
 (SELECT FROM gateway_oauth_clients o WHERE (o.workspace_id,o.project_id,o.consumer_id)=(w.id,p.id,c.id) AND o.enabled)))
 FOR SHARE OF w,p,b,c,ac,cp,g,a,r,x`, j.task, j.AgentID, j.Revision, action).
		Scan(&w, &p, &key.lineageID, &key.limit, &stored.Kind, &stored.AmountMinor, &stored.Currency)
	if err == sql.ErrNoRows {
		return "remote_denied", nil
	}
	if err != nil {
		return "", err
	}
	if stored != price || (j.attempt != "" && j.evidence.Price != price) {
		return "remote_price_changed", nil
	}
	project, err := op.taskProject(w, p, j.task)
	if err != nil {
		return "", err
	}
	if reason, err := op.remoteCapacityBlocker(project, key, j.attempt); err != nil || reason != "" {
		return reason, err
	}
	switch err := j.reserveFee(op, w, p, price); err {
	case errTaskBudgetExhausted, errTaskPriceUnavailable:
		return err.Error(), nil
	case errCostBudget:
		return "remote_budget_exhausted", nil
	case errCostRoute:
		return "remote_budget_unavailable", nil
	default:
		return "", err
	}
}

func (op *operation) remoteCapacityBlocker(project Project, key schedulingKeyLimit, except string) (string, error) {
	// Managed occupancy includes resource leases and sandboxes. Include
	// other live remote attempts, excluding our own slot on continuation.
	occupied, err := op.projectOccupied(Scope{WorkspaceID: project.WorkspaceID, ProjectID: project.ID})
	if err != nil {
		return "", err
	}
	var remote int
	var lineage int64
	err = op.row(`SELECT count(*) FILTER (WHERE a.kind='remote'),
 count(*) FILTER (WHERE coalesce(t.source_lineage_id,t.key_lineage_id)=$3)
 FROM gateway_attempts a JOIN gateway_tasks t ON t.id=a.task_id
 WHERE t.workspace_id=$1 AND t.project_id=$2 AND a.reclaimed_at IS NULL AND a.id<>$4`, project.WorkspaceID, project.ID, key.lineageID, except).Scan(&remote, &lineage)
	if err != nil {
		return "", err
	}
	occupied += remote
	view := schedulingProject{project: project, occupied: &occupied, lineageOccupied: map[string]int64{key.lineageID: lineage}}
	return view.taskBlocker(op, 0, key)
}

func (j *remoteJob) assign(op *operation) error {
	var err error
	if j.attempt, err = randomID("attempt-"); err != nil {
		return err
	}
	if j.DispatchID, err = randomID("dispatch-"); err != nil {
		return err
	}
	_, err = op.exec(`INSERT INTO gateway_attempts(id,task_id,kind,attempt_no,key_id,key_lineage_id)
 SELECT $2,id,'remote',(SELECT coalesce(max(attempt_no),0)+1 FROM gateway_attempts WHERE task_id=t.id),key_id,key_lineage_id
 FROM gateway_tasks t WHERE id=$1`, j.task, j.attempt)
	if err != nil {
		return err
	}
	if err = op.recordExecutionMember(j.task, j.attempt); err != nil {
		return err
	}
	_, err = op.exec(`INSERT INTO gateway_remote_attempts(attempt_id,agent_id,remote_revision,dispatch_id)
 VALUES($1,$2,$3,$4)`, j.attempt, j.AgentID, j.Revision, j.DispatchID)
	if err != nil {
		return err
	}
	return op.row(`UPDATE gateway_remote_costs SET attempt_id=$3
 WHERE task_id=$1 AND agent_id=$2 AND state='reserved' AND attempt_id IS NULL RETURNING attempt_id`, j.task, j.AgentID, j.attempt).Scan(&j.attempt)
}

func (j remoteJob) deferCheck(op *operation, reason string) error {
	_, err := op.exec(`UPDATE gateway_tasks SET reason_code=$2,queue_observed_at=$3,updated_at=$4 WHERE id=$1`, j.task, reason, op.now.Add(5*time.Second), op.now)
	return err
}

func (j remoteJob) stop(op *operation, status, reason string) error {
	auditReason := reason
	// Usage reconciliation is separate from the immutable business result.
	if reason == "remote_usage_unknown" {
		reason = ""
	}
	_, err := op.exec(`UPDATE gateway_tasks SET status=$2,reason_code=$3,updated_at=$4,reconciliation_pending=false,
 queue_observed_at=NULL WHERE id=$1`, j.task, status, reason, op.now)
	if err != nil {
		return err
	}
	if err = op.finishBindingRevocation(j.task, status); err != nil {
		return err
	}
	return j.audit(op, status, auditReason)
}

// The managed audit projection requires a non-NULL model. Remote tasks
// have none, so retain the audit table's default for model_id.
func (j remoteJob) audit(op *operation, outcome, reason string) error {
	_, err := op.exec(`INSERT INTO gateway_audit(`+auditEventFields+`,reason_code,actor_kind,actor_id,credential_id,resource_id,revision,agent_revision)
 SELECT $2,'task.remote',$3,project_id,workspace_id,user_id,id,$4,'','',policy_version,$5,'',$6,$7,'consumer',consumer_id,coalesce(key_id,''),publication_id,publication_revision,$8
 FROM gateway_tasks WHERE id=$1`, j.task, op.now, outcome, j.attempt, j.DispatchID, j.AgentID, reason, j.Revision)
	return err
}

func (j remoteJob) apply(op *operation, r RemoteReport, output *artifact.Prepared) error {
	var risk bool
	var price AgentPricing
	err := op.row(`SELECT a.started_at IS NOT NULL OR a.side_effect_at IS NOT NULL OR a.continuation_at IS NOT NULL OR a.partial_delivery_at IS NOT NULL,
 CASE WHEN c.currency IS NULL THEN 'free' ELSE 'fixed' END,c.amount_minor,coalesce(c.currency,'')
 FROM gateway_tasks t JOIN gateway_attempts a ON a.id=t.attempt_id
 JOIN gateway_remote_attempts d ON d.attempt_id=a.id
 JOIN gateway_remote_costs c ON c.attempt_id=d.attempt_id AND c.agent_id=d.agent_id AND c.state='reserved'
 WHERE t.id=$1 AND t.version=$2 AND t.attempt_id=$3 AND t.status=$4 AND t.agent_id=$5
 AND a.reclaimed_at IS NULL AND d.agent_id=t.agent_id AND d.remote_revision=$6 AND d.dispatch_id=$7
 AND coalesce(d.remote_task_id,'')=$8 AND coalesce(d.remote_context_id,'')=$9
 FOR UPDATE OF t,a,d`, j.task, j.version, j.attempt, j.status, j.AgentID, j.Revision, j.DispatchID, j.RemoteTaskID, j.RemoteContextID).Scan(&risk, &price.Kind, &price.AmountMinor, &price.Currency)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	j.unsafe = j.unsafe || risk
	// Negative delivery of a control operation says nothing about the
	// original task. Only an explicit upstream terminal status can end it.
	if r.Delivery != "delivered" && (j.unsafe || j.cancel || j.evidence.Sequence > 1 || j.RemoteTaskID != "") {
		r.Delivery = "unknown"
		r.Status = ""
	}
	pending := r.Delivery == "unknown"
	waiting := r.Status == "waiting_input" || r.Status == "waiting_auth"
	if waiting {
		j.evidence.Waiting = r.Status
	}
	terminal := !pending && !waiting && r.Status != "running"
	// A partial/in-flight count cannot prove the final usage.
	if r.Usage != nil && *r.Usage > 0 {
		r.Started = true
	}
	if !terminal || r.Delivery != "delivered" {
		r.Usage = nil
	}
	raw, _ := json.Marshal(j.evidence)
	_, err = op.exec(`UPDATE gateway_remote_attempts SET delivery_state=$2,delivery_evidence=$3,
 remote_task_id=coalesce(remote_task_id,nullif($4,'')),remote_context_id=coalesce(remote_context_id,nullif($5,'')),
 reconciliation_state=CASE WHEN $6 OR ($8 AND coalesce($7::bigint,usage_count) IS NULL) THEN 'pending' ELSE 'resolved' END,
 usage_source=CASE WHEN $7::bigint IS NULL THEN usage_source ELSE 'remote' END,usage_count=coalesce($7,usage_count)
 WHERE attempt_id=$1`, j.attempt, r.Delivery, string(raw), r.RemoteTaskID, r.RemoteContextID, pending, r.Usage, terminal && r.Delivery == "delivered")
	if err != nil {
		return err
	}
	_, err = op.exec(`UPDATE gateway_attempts SET
 started_at=CASE WHEN $3 THEN coalesce(started_at,$2) ELSE started_at END,
 side_effect_at=CASE WHEN $4 THEN coalesce(side_effect_at,$2) ELSE side_effect_at END,
 partial_delivery_at=CASE WHEN $5 THEN coalesce(partial_delivery_at,$2) ELSE partial_delivery_at END,
 continuation_at=CASE WHEN $6 THEN coalesce(continuation_at,$2) ELSE continuation_at END,
 reclaimed_at=CASE WHEN $7 THEN $2 ELSE NULL END WHERE id=$1`,
		j.attempt, op.now, r.Started || r.Status == "running" || r.Status == "succeeded", r.SideEffect, r.Partial, waiting, terminal)
	if err != nil {
		return err
	}
	if j.canSwitch(r) {
		if _, err = op.exec("UPDATE gateway_remote_costs SET state='released' WHERE attempt_id=$1 AND state='reserved'", j.attempt); err != nil {
			return err
		}
		switched, err := j.reselect(op)
		if err != nil || switched {
			return err
		}
	}
	if terminal {
		if r.Status == "succeeded" {
			if err = output.Attach(op.ctx, op.tx); err != nil {
				return err
			}
			if _, err = op.exec("UPDATE gateway_tasks SET result_ref=$2 WHERE id=$1", j.task, j.attempt); err != nil {
				return err
			}
			if err = op.chargeTask(taskState{Task: Task{ID: j.task}, AgentSnapshot: &CompanyAgentSnapshot{Pricing: price}}); err != nil {
				return err
			}
		}
		reason := ""
		if r.Delivery != "delivered" {
			reason = r.Delivery
		} else if r.Usage == nil {
			reason = "remote_usage_unknown"
		}
		return j.stop(op, r.Status, reason)
	}
	reason := ""
	var next *time.Time
	if pending || j.cancel || !waiting {
		at := op.now.Add(5 * time.Second)
		next = &at
	}
	if pending {
		r.Status = j.status
		reason = "remote_unknown"
	}
	_, err = op.exec(`UPDATE gateway_tasks SET status=$2,reason_code=$3,reconciliation_pending=$4,updated_at=$5,
 queue_observed_at=$6 WHERE id=$1`, j.task, r.Status, reason, pending, op.now, next)
	if err != nil {
		return err
	}
	if j.Operation == "reconcile" && j.status == r.Status && !pending {
		return nil
	}
	return j.audit(op, r.Status, reason)
}

// Pick only untried remote members from the same revision. Admission runs
// here after reclaim, then again in the transaction that commits the new send.
func (j remoteJob) reselect(op *operation) (bool, error) {
	rows, err := op.rows(`SELECT m.agent_id,m.remote_revision,m.assignment_revision,d.card_url,d.connection_mode,
 coalesce(d.credential_ref,''),d.timeout_seconds,d.cost_policy_id,d.endpoint
 FROM gateway_tasks t JOIN gateway_publication_members m ON (m.workspace_id,m.project_id,m.publication_id,m.revision)=
 (t.workspace_id,t.project_id,t.publication_id,t.publication_revision)
 JOIN gateway_remote_revisions d ON d.agent_id=m.agent_id AND d.revision=m.remote_revision
 WHERE t.id=$1 AND m.kind='remote'
 AND NOT EXISTS (SELECT FROM gateway_target_availability sw
 WHERE (sw.workspace_id,sw.project_id,sw.target_kind,sw.target_id)=(t.workspace_id,t.project_id,'agent',m.agent_id) AND NOT sw.enabled)
 AND NOT EXISTS (SELECT FROM gateway_attempts a JOIN gateway_remote_attempts r
 ON r.attempt_id=a.id WHERE a.task_id=t.id AND r.agent_id=m.agent_id) ORDER BY m.position`, j.task)
	if err != nil {
		return false, err
	}
	type candidate struct {
		agent, endpoint      string
		revision, assignment int64
		cfg                  remoteSettings
	}
	candidates, err := collect(rows, func(row scanner) (candidate, error) {
		var c candidate
		err := row.Scan(&c.agent, &c.revision, &c.assignment, &c.cfg.CardURL, &c.cfg.ConnectionMode, &c.cfg.CredentialRef, &c.cfg.Timeout, &c.cfg.CostPolicyID, &c.endpoint)
		return c, err
	})
	if err != nil {
		return false, err
	}
	for _, c := range candidates {
		if err := op.checkExecutionBinding(j.task, c.agent, true); err != nil {
			if err == errPolicy {
				continue
			}
			return false, err
		}
		target, err := op.gateway.remoteConfig.target(c.cfg)
		if err != nil || !slices.Contains(target.AllowedEndpoints, c.endpoint) {
			continue
		}
		candidate := remoteJob{task: j.task, RemoteRequest: RemoteRequest{AgentID: c.agent, Revision: c.revision}}
		reason, err := candidate.admit(op, target.Pricing)
		if err != nil {
			return false, err
		}
		if reason != "" {
			continue
		}
		snapshot, _ := json.Marshal(map[string]any{"agent_id": c.agent, "remote_revision": c.revision, "assignment_revision": c.assignment, "pricing": target.Pricing})
		_, err = op.exec(`UPDATE gateway_tasks SET agent_id=$2,agent_snapshot=$3,attempt_id=NULL,status='queued',
   reason_code='remote_failover',reconciliation_pending=false,updated_at=$4,queue_observed_at=NULL WHERE id=$1`, j.task, c.agent, string(snapshot), op.now)
		if err != nil {
			return false, err
		}
		return true, j.audit(op, "failover", "remote_failover")
	}
	return false, nil
}
