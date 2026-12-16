package gateway

import (
	"database/sql"
	"fmt"
	"net/http"
)

var errTransferRevision = &apiError{409, "revision_conflict", "Transfer snapshot has changed"}

type spTransferChild struct {
	parent                                 string
	epoch, revision, requirements, running int64
}

// Both directions use the same Workspace order. The parent lives in its
// original Workspace even after the child has moved more than once.
func (op *operation) lockTransferChild(source, child, target string) (spTransferChild, error) {
	var c spTransferChild
	var count int
	err := op.row(`SELECT count(*) FROM (SELECT id FROM gateway_workspaces
 WHERE id IN ($1,$2) AND status='active' ORDER BY id FOR UPDATE) locked`, source, target).Scan(&count)
	if err != nil {
		return c, err
	}
	if (target == "" && count != 1) || (target != "" && count != 2) {
		return c, errProjectInaccessible
	}
	err = op.row(`SELECT p.id FROM gateway_subprojects s JOIN gateway_projects p
 ON (p.workspace_id,p.id)=(s.parent_workspace_id,s.parent_project_id)
 WHERE s.workspace_id=$1 AND s.project_id=$2 AND p.status<>'archived' FOR UPDATE OF p`, source, child).Scan(&c.parent)
	if err != nil {
		return c, spAccessError(err)
	}
	err = op.row(`SELECT s.epoch,s.revision,
 (SELECT count(*) FROM gateway_inherited_requirements h WHERE NOT h.removed AND
 (h.workspace_id,h.project_id,h.access_client_id)=(s.parent_workspace_id,s.parent_project_id,s.creator_access_client_id)),
 (SELECT count(*) FROM gateway_tasks t WHERE (t.workspace_id,t.project_id,t.subproject_epoch)=(s.workspace_id,s.project_id,s.epoch)
 AND t.status NOT IN ('succeeded','failed','cancelled'))
 FROM gateway_subprojects s JOIN gateway_projects p ON (p.workspace_id,p.id)=(s.workspace_id,s.project_id)
 JOIN gateway_subproject_epochs e ON (e.workspace_id,e.project_id,e.epoch)=(s.workspace_id,s.project_id,s.epoch)
 WHERE s.workspace_id=$1 AND s.project_id=$2 AND s.parent_project_id=$3 AND s.archived_at IS NULL
 AND p.is_subproject AND p.status<>'archived' AND e.ended_at IS NULL FOR UPDATE OF s,p,e`, source, child, c.parent).Scan(&c.epoch, &c.revision, &c.requirements, &c.running)
	return c, spAccessError(err)
}

func spTransferRequest(op *operation) (reply, error) {
	in, err := decodeTransfer(op.request, true)
	if err != nil {
		return reply{}, err
	}
	source, child, actor := op.event.WorkspaceID, op.event.ProjectID, op.actor.Actor.ID
	// The Gateway transaction serializes submissions. An identical retry can
	// outlive its projection, so check the scoped receipt before current owner.
	t, err := scanTransfer(op.row(`SELECT `+spTransferFields+` FROM gateway_subproject_transfers
 WHERE source_workspace_id=$1 AND requested_by=$2 AND idempotency_key=$3`, source, actor, in.key))
	if err == nil {
		if t.Project != child || t.Target != in.target || t.Reason != in.reason || t.Epoch != in.epoch || t.Revision != in.revision || t.immediate != in.immediate {
			return reply{}, errConflict
		}
		if t.immediate && !op.canManageTransfer(t.Target, child) {
			return reply{}, errProjectInaccessible
		}
		op.event.Action = ""
		return respond(http.StatusOK, t), nil
	}
	if err != sql.ErrNoRows {
		return reply{}, err
	}
	c, err := op.lockTransferChild(source, child, in.target)
	if err != nil {
		return reply{}, err
	}
	if c.epoch != in.epoch || c.revision != in.revision {
		return reply{}, errTransferRevision
	}
	// A stale snapshot cannot be decided. Only a fresh, version-checked
	// submission can supersede it, atomically with the new request.
	pending, err := scanTransfer(op.row("SELECT "+spTransferFields+" FROM gateway_subproject_transfers WHERE project_id=$1 AND status='pending' FOR UPDATE", child))
	if err == nil {
		if pending.Source != source || pending.Epoch != c.epoch || pending.Revision >= c.revision {
			return reply{}, errState
		}
		if err := op.recordTransferDecision(&pending, c.parent, "cancelled", "Superseded by a new request after revision change", c.revision); err != nil {
			return reply{}, err
		}
	} else if err != sql.ErrNoRows {
		return reply{}, err
	}
	id, err := randomID("transfer_")
	if err != nil {
		return reply{}, err
	}
	op.event.RequestID, op.event.ResourceID = id, id
	t = spTransfer{ID: id, Project: child, Source: source, Target: in.target, Status: "pending", Epoch: c.epoch, Revision: c.revision, Reason: in.reason,
		Requirements: c.requirements, Running: c.running, requester: actor, immediate: in.immediate}
	_, err = op.exec(`INSERT INTO gateway_subproject_transfers(transfer_id,project_id,source_workspace_id,target_workspace_id,
 epoch,revision,requested_by,status,reason,requirements,running_tasks,requested_at,idempotency_key,accept_immediately)
 VALUES ($1,$2,$3,$4,$5,$6,$7,'pending',$8,$9,$10,$11,$12,$13)`, id, child, source, t.Target, c.epoch, c.revision, actor, t.Reason, c.requirements, c.running, op.now, in.key, in.immediate)
	if err != nil {
		return reply{}, err
	}
	if err = op.auditTransfer(t, c.parent, "request", t.Reason, t.Revision); err != nil {
		return reply{}, err
	}
	if in.immediate {
		return op.finishTransfer(t, c.parent, "accepted", in.reason)
	}
	op.event.Action = ""
	return respond(http.StatusOK, t), nil
}

func spTransferDecision(status string) endpoint {
	return func(op *operation) (reply, error) {
		in, err := decodeTransfer(op.request, false)
		if err != nil {
			return reply{}, err
		}
		id, w := op.request.PathValue("transferId"), op.event.WorkspaceID
		if !validID(id) {
			return reply{}, errProjectInaccessible
		}
		// Read immutable routing fields before taking locks. Re-read pending
		// requests under lock after Workspace, parent and child.
		const query = "SELECT " + spTransferFields + " FROM gateway_subproject_transfers WHERE transfer_id=$1"
		t, err := scanTransfer(op.row(query, id))
		if err != nil {
			return reply{}, spAccessError(err)
		}
		side := t.Target
		if status == "cancelled" {
			side = t.Source
		}
		if side != w || !op.canManageTransfer(w, t.Project) {
			return reply{}, errProjectInaccessible
		}
		op.event.RequestID, op.event.ResourceID, op.event.ProjectID = id, id, t.Project
		if t.Epoch != in.epoch || t.Revision != in.revision {
			return reply{}, errTransferRevision
		}
		if t.Status != "pending" {
			if t.Status != status || t.decider != op.actor.Actor.ID || t.DecisionReason != in.reason {
				return reply{}, errState
			}
			op.event.Action = ""
			return respond(http.StatusOK, t), nil
		}
		c, err := op.lockTransferChild(t.Source, t.Project, t.Target)
		if err != nil {
			return reply{}, err
		}
		t, err = scanTransfer(op.row(query+" FOR UPDATE", id))
		if err != nil {
			return reply{}, spAccessError(err)
		}
		if t.Status != "pending" {
			return reply{}, errState
		}
		if c.epoch != t.Epoch || c.revision != t.Revision {
			return reply{}, errTransferRevision
		}
		return op.finishTransfer(t, c.parent, status, in.reason)
	}
}

func (op *operation) finishTransfer(t spTransfer, parent, status, reason string) (reply, error) {
	rev := t.Revision
	if status == "accepted" {
		if err := op.acceptTransfer(t); err != nil {
			return reply{}, err
		}
		if err := op.row("SELECT revision FROM gateway_subprojects WHERE workspace_id=$1 AND project_id=$2 AND epoch=$3", t.Target, t.Project, t.Epoch+1).Scan(&rev); err != nil {
			return reply{}, err
		}
		if rev <= t.Revision {
			return reply{}, errTransferRevision
		}
	}
	if err := op.recordTransferDecision(&t, parent, status, reason, rev); err != nil {
		return reply{}, err
	}
	op.event.Action = ""
	return respond(http.StatusOK, t), nil
}

func (op *operation) recordTransferDecision(t *spTransfer, parent, status, reason string, rev int64) error {
	t.Status, t.DecisionReason, t.decider = status, reason, op.actor.Actor.ID
	err := op.row(`UPDATE gateway_subproject_transfers SET status=$2,decision_reason=$3,decided_by=$4,decided_at=$5
 WHERE transfer_id=$1 AND status='pending' RETURNING transfer_id`, t.ID, status, reason, t.decider, op.now).Scan(&t.ID)
	if err != nil {
		return err
	}
	action := map[string]string{"accepted": "accept", "rejected": "reject", "cancelled": "cancel"}[status]
	return op.auditTransfer(*t, parent, action, reason, rev)
}

func (op *operation) acceptTransfer(t spTransfer) error {
	if _, err := op.exec(`SELECT grant_id FROM gateway_subproject_access WHERE project_id=$1
 ORDER BY source_workspace_id,access_client_id FOR UPDATE`, t.Project); err != nil {
		return err
	}
	if _, err := op.exec(`SELECT id FROM gateway_projects WHERE workspace_id=$1 AND id=$2 FOR UPDATE`, t.Target, t.Project); err != nil {
		return err
	}
	if err := op.refreshTransferActor(); err != nil {
		return err
	}
	if !op.canManageTransfer(t.Target, t.Project) {
		return errProjectInaccessible
	}
	if err := op.verifyTransferRequester(t); err != nil {
		return err
	}
	// prepareOwnerProjection handles target slug and ID collisions.
	return op.switchSubprojectOwner(t.Project, t.Source, t.Target, t.Epoch, t.Revision)
}

func (op *operation) auditTransfer(t spTransfer, parent, action, reason string, revision int64) error {
	e := op.event
	e.Action = "subproject.transfer." + action
	e.RequestID, e.ResourceID, e.ProjectID = t.ID, t.ID, t.Project
	e.PreviousRevision, e.Revision = t.Revision, revision
	e.ReasonCode = t.Status
	e.Reason = fmt.Sprintf("source=%s target=%s parent=%s epoch=%d reason=%s", t.Source, t.Target, parent, t.Epoch, reason)
	if action == "accept" {
		e.Reason += fmt.Sprintf(" new_epoch=%d rename=false archive=false bindings=retired", t.Epoch+1)
	}
	// Never copy an archiving consumer's credential or local identity into
	// the destination audit. The decision retains its initiating actor.
	e.CredentialID, e.TargetActorID, e.UserID = "", "", ""
	for _, w := range []string{t.Source, t.Target} {
		e.WorkspaceID = w
		if err := op.audit(e); err != nil {
			return err
		}
	}
	return nil
}
