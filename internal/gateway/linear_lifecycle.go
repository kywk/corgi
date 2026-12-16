package gateway

import "time"

func (r *linearState) current() linearNode {
	for _, n := range r.path {
		if n.ID == r.Node {
			return n
		}
	}
	return linearNode{}
}

func (r *linearState) advance(at time.Time) {
	for i, n := range r.path {
		if n.ID == r.Node && i+1 < len(r.path) {
			r.enter(r.path[i+1], at)
			if r.Status != "waiting_approval" {
				r.Task = ""
				r.ApprovalVersion = 0
			}
			return
		}
	}
}

func (op *operation) syncLinear(r *linearState) error {
	if r.Status == "reconciliation_required" || r.Stop != "" {
		step := &r.Steps[len(r.Steps)-1]
		t, err := op.task(step.Task)
		if err != nil {
			return err
		}
		step.Status = t.Status
	}
	if r.Status == "running" {
		step := &r.Steps[len(r.Steps)-1]
		t, err := op.task(step.Task)
		if err != nil {
			return err
		}
		step.Status = t.Status
		if t.Attempt != nil {
			step.Attempt = t.Attempt.ID
		}
		switch {
		case t.Status == "succeeded" && t.ResultRef != "" && t.Attempt != nil && t.UpdatedAt.Before(*r.Deadline):
			r.Task, r.ApprovalVersion = t.ID, t.Attempt.LeaseVersion
			r.advance(t.UpdatedAt)
		case !r.Deadline.After(op.now):
			return op.stopLinear(r, "expired")
		case t.Status != "queued" && t.Status != "running":
			return op.stopLinear(r, "failed")
		}
	}
	if r.Status == "waiting_approval" && !r.Deadline.After(op.now) {
		return op.stopLinear(r, "expired")
	}
	return nil
}

func (op *operation) stopLinear(r *linearState, status string) error {
	if r.Status == "running" {
		step := &r.Steps[len(r.Steps)-1]
		t, err := op.task(step.Task)
		if err != nil {
			return err
		}
		view, err := op.cancel(t.Task)
		if err != nil {
			return err
		}
		step.Status = view.Status
		if t.Attempt != nil && (t.Status != "failed" && t.Status != "succeeded" || t.ReasonCode == "outcome_unknown") {
			step.Attempt = t.Attempt.ID
			r.Stop = status
			status = "reconciliation_required"
		}
	}
	r.Status, r.Deadline, r.input = status, nil, nil
	r.Task, r.ApprovalVersion = "", 0
	return nil
}

func (op *operation) cancelLinear(r *linearState) error {
	if err := op.decodeWorkflow(&struct{}{}); err != nil {
		return err
	}
	switch r.Status {
	case "ready", "running", "waiting_approval":
		if len(r.Steps) > 0 {
			op.event.TaskID = r.Steps[len(r.Steps)-1].Task
		}
		return op.stopLinear(r, "cancelled")
	default:
		op.event.Action = ""
		return nil
	}
}

func (op *operation) approveLinear(p Project, r *linearState) error {
	var b linearApproval
	if err := op.decodeWorkflow(&b); err != nil {
		return err
	}
	actor := op.actor.Actor.ID
	var reviewer string
	for _, n := range r.path {
		if n.ID == b.Node {
			reviewer = n.Approver
		}
	}
	if actor == r.user || actor != reviewer {
		return errForbidden
	}
	owner, err := op.runOwner(r.scope, "linear", r.ID, r.path[1].ID)
	if err != nil {
		return err
	}
	if _, err := owner.linearBindings(r.ID, "invoke", r.path, r.Steps); err != nil {
		return err
	}
	if prior, ok := r.Approvals[b.Node]; ok {
		if prior != b {
			return errVersion
		}
		op.event.Action = ""
		return nil
	}
	if r.Status == "expired" {
		return errWorkflowExpired
	}
	if r.Status != "waiting_approval" || b.Node != r.Node || b.Task != r.Task || b.Version != r.ApprovalVersion {
		return errVersion
	}
	if err := p.checkCreation(); err != nil {
		return err
	}
	t, err := op.linearResult(r)
	if err != nil {
		return err
	}
	if t.Attempt == nil || t.Attempt.LeaseVersion != b.Version {
		return errVersion
	}
	op.event.ResourceID, op.event.TaskID, op.event.AttemptID = b.Node, t.ID, t.Attempt.ID
	authority, err := op.captureAgentResourcePolicyAuthority()
	if err != nil {
		return err
	}
	if r.Authorities == nil {
		r.Authorities = map[string]agentResourcePolicyAuthority{}
	}
	r.Authorities[b.Node] = authority
	r.Approvals[b.Node] = b
	r.advance(op.now)
	return nil
}

func (op *operation) reportLinear(r *linearState) error {
	var b struct {
		Task    string `json:"task_id"`
		Attempt string `json:"attempt_id"`
		Outcome string `json:"outcome"`
	}
	if err := op.decodeWorkflow(&b); err != nil {
		return err
	}
	if b.Outcome != "unknown" && b.Outcome != "applied" && b.Outcome != "not_applied" {
		return invalid("Invalid outcome")
	}
	if len(r.Steps) == 0 {
		return errVersion
	}
	step := &r.Steps[len(r.Steps)-1]
	if b.Task != step.Task || b.Attempt == "" || b.Attempt != step.Attempt {
		return errVersion
	}
	if step.Outcome == b.Outcome {
		op.event.Action = ""
		return nil
	}
	if r.Status != "reconciliation_required" {
		return errConflict
	}
	op.event.TaskID, op.event.AttemptID, op.event.ReasonCode = b.Task, b.Attempt, b.Outcome
	step.Outcome = b.Outcome
	if b.Outcome != "unknown" {
		r.Status = r.Stop
	}
	return nil
}

// Maintenance runs under the same scheduling lock as claim, including when
// the host is offline. Only due runs are visited.
func (op *operation) expireLinear() error {
	// Both run types must see queue failures before their own deadline checks.
	if err := op.expireRunQueue(); err != nil {
		return err
	}
	rows, err := op.rows(`SELECT id,workspace_id,project_id FROM gateway_linear_runs WHERE deadline<=$1`, op.now)
	if err != nil {
		return err
	}
	type due struct {
		id string
		s  Scope
	}
	pending, err := collect(rows, func(row scanner) (due, error) {
		var d due
		err := row.Scan(&d.id, &d.s.WorkspaceID, &d.s.ProjectID)
		return d, err
	})
	if err != nil {
		return err
	}
	for _, d := range pending {
		r, err := op.loadLinear(d.id, d.s, false)
		if err != nil {
			return err
		}
		if err := op.syncLinear(&r); err != nil {
			return err
		}
		if err := op.saveLinear(&r); err != nil {
			return err
		}
		if r.Status == "expired" || r.Stop == "expired" {
			event := AuditEvent{At: op.now, Action: "linear.expire", Outcome: r.Status, WorkspaceID: d.s.WorkspaceID, ProjectID: d.s.ProjectID, UserID: r.user, RequestID: r.ID, Revision: r.Version, ResourceID: r.Node, Actor: &Actor{Kind: "system", ID: "gateway"}}
			if len(r.Steps) > 0 {
				event.TaskID = r.Steps[len(r.Steps)-1].Task
			}
			if err := op.audit(event); err != nil {
				return err
			}
		}
	}
	return nil
}
