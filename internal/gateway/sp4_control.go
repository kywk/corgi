package gateway

import (
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"unicode/utf8"
)

type spTransfer struct {
	ID             string `json:"transferId"`
	Project        string `json:"projectId"`
	Source         string `json:"sourceWorkspaceId"`
	Target         string `json:"targetWorkspaceId"`
	Status         string `json:"status"`
	Epoch          int64  `json:"epoch"`
	Revision       int64  `json:"revision"`
	Reason         string `json:"reason"`
	DecisionReason string `json:"decisionReason"`
	Requirements   int64  `json:"requirements"`
	Running        int64  `json:"runningTasks"`

	requester, decider string
	immediate          bool
}

const spTransferFields = `transfer_id,project_id,source_workspace_id,target_workspace_id,status,epoch,revision,
 reason,decision_reason,requirements,running_tasks,requested_by,coalesce(decided_by,''),accept_immediately`

func scanTransfer(row scanner) (spTransfer, error) {
	var t spTransfer
	err := row.Scan(&t.ID, &t.Project, &t.Source, &t.Target, &t.Status, &t.Epoch, &t.Revision, &t.Reason, &t.DecisionReason, &t.Requirements, &t.Running, &t.requester, &t.decider, &t.immediate)
	return t, err
}

func (g *Gateway) spTransferHandler(action string, handle endpoint) http.HandlerFunc {
	if action != "" {
		action = "subproject.transfer." + action
	}
	return routeHandler(func(r *http.Request) (reply, error) {
		out, err := g.execute(r, workbenchProjectWrite, action, func(op *operation) (reply, error) {
			w, p := r.PathValue("workspace_id"), r.PathValue("project_id")
			if id := r.PathValue("childId"); id != "" {
				p = id
				if !consumerProjectID.MatchString(p) {
					return reply{}, errProjectInaccessible
				}
			}
			if !op.canManageTransfer(w, p) {
				return reply{}, errForbidden
			}
			op.event.WorkspaceID, op.event.ProjectID = w, p
			if _, err := eventQueryValues(r.URL.RawQuery); err != nil {
				return reply{}, err
			}
			return handle(op)
		})
		if err == errNotFound {
			return reply{}, errProjectInaccessible
		}
		return out, err
	})
}

// LDAP sessions are authenticated inside the serialized Gateway transaction.
// Host identities are obtained before that lock, so refresh them for consent.
func (op *operation) refreshTransferActor() error {
	if op.host.Actor.ID != "" {
		current, err := op.gateway.hostIdentity(op.request, op.gate)
		if err != nil || current.Actor.ID != op.actor.Actor.ID {
			return errProjectInaccessible
		}
		op.actor.Assignments = current.Assignments
	}
	revoked, err := op.actionRevocations(op.actor.Actor.ID)
	if err != nil {
		return err
	}
	op.actor.actionRevocations = revoked
	return nil
}

func (op *operation) verifyTransferRequester(t spTransfer) error {
	if t.requester == op.actor.Actor.ID {
		if !op.canManageTransfer(t.Source, t.Project) {
			return errProjectInaccessible
		}
		return nil
	}
	actor := Actor{Kind: "human", ID: t.requester}
	var roles []RoleAssignment
	var err error
	if lookup := op.gateway.lookupIdentity; lookup != nil {
		identity, e := lookup(op.ctx, t.requester)
		if e != nil || identity.Actor.ID != actor.ID || identity.Actor.Kind != actor.Kind {
			return errProjectInaccessible
		}
		roles = identity.Assignments
	} else {
		roles, err = op.currentAssignments(t.requester, nil, false)
		if err != nil {
			return err
		}
	}
	revoked, err := op.actionRevocations(t.requester)
	if err != nil {
		return err
	}
	check := operation{gate: op.gate}
	check.actor.Actor, check.actor.actionRevocations = actor, revoked
	for _, a := range roles {
		if validAssignment(a) {
			check.actor.Assignments = append(check.actor.Assignments, a)
		}
	}
	if !check.canManageTransfer(t.Source, t.Project) {
		return errProjectInaccessible
	}
	return nil
}

func spTransferList(op *operation) (reply, error) {
	w := op.event.WorkspaceID
	rows, err := op.rows(`SELECT `+spTransferFields+` FROM gateway_subproject_transfers
 WHERE source_workspace_id=$1 OR target_workspace_id=$1 ORDER BY requested_at DESC,transfer_id`, w)
	if err != nil {
		return reply{}, err
	}
	defer rows.Close()
	items := []spTransfer{}
	for rows.Next() {
		t, err := scanTransfer(rows)
		if err != nil {
			return reply{}, err
		}
		if op.canManageTransfer(w, t.Project) {
			items = append(items, t)
		}
	}
	return respond(http.StatusOK, crObject{"transfers": items}), rows.Err()
}

func spTransferPreview(op *operation) (reply, error) {
	w, p := op.event.WorkspaceID, op.event.ProjectID
	c, err := op.lockTransferChild(w, p, "")
	if err != nil {
		return reply{}, err
	}
	rows, err := op.rows("SELECT id FROM gateway_workspaces WHERE status='active' AND id<>$1 ORDER BY id", w)
	if err != nil {
		return reply{}, err
	}
	defer rows.Close()
	targets, both := []string{}, []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return reply{}, err
		}
		targets = append(targets, id)
		if op.canManageTransfer(id, p) {
			both = append(both, id)
		}
	}
	return respond(http.StatusOK, crObject{"targets": targets, "canAcceptImmediately": both, "epoch": c.epoch, "revision": c.revision, "requirements": c.requirements, "runningTasks": c.running}), rows.Err()
}

type spTransferInput struct {
	epoch, revision     int64
	target, reason, key string
	immediate           bool
}

func decodeTransfer(r *http.Request, create bool) (spTransferInput, error) {
	var in spTransferInput
	count := 3
	if create {
		count = 5
	}
	m, err := subprojectBody(r, count)
	if err != nil {
		return in, err
	}
	for name, dest := range map[string]*int64{"epoch": &in.epoch, "revision": &in.revision} {
		n, _ := m[name].(json.Number)
		*dest, err = n.Int64()
		if err != nil || *dest < 1 || *dest > 9007199254740991 {
			return in, invalid("Invalid transfer version")
		}
	}
	in.reason = regString(m, "reason")
	if strings.TrimSpace(in.reason) == "" || utf8.RuneCountInString(in.reason) > 500 || strings.ContainsRune(in.reason, 0) {
		return in, invalid("A reason is required")
	}
	if create {
		in.target = regString(m, "targetWorkspaceId")
		var ok bool
		in.immediate, ok = m["acceptImmediately"].(bool)
		if !ok || !validID(in.target) || in.target == r.PathValue("workspace_id") {
			return in, invalid("Invalid transfer target or confirmation")
		}
		in.key = r.Header.Get("Idempotency-Key")
		if len(r.Header.Values("Idempotency-Key")) != 1 || !utf8.ValidString(in.key) || strings.TrimSpace(in.key) == "" || strings.ContainsRune(in.key, 0) {
			return in, invalid("Invalid Idempotency-Key")
		}
		in.key = hex.EncodeToString(tokenHash(in.key))
	}
	return in, nil
}
