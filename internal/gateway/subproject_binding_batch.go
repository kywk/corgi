package gateway

import (
	"errors"
	"net/http"
	"regexp"
)

var spBatchID = regexp.MustCompile(`^batch_[A-Za-z0-9_-]{43}$`)

type spBindingBatch struct {
	actor string
	items []spBindingRequest
}

func spBindingBatchDecode(obj crObject, apply bool) ([]spBindingRequest, error) {
	rows := array(obj, "items")
	bad := invalid("Invalid subproject binding batch")
	if len(rows) < 1 || len(rows) > 100 {
		return nil, bad
	}
	var id string
	if apply {
		id = regString(obj, "batchId")
		if !spBatchID.MatchString(id) {
			return nil, bad
		}
		delete(obj, "batchId")
	} else {
		var err error
		id, err = randomID("batch_")
		if err != nil {
			return nil, err
		}
	}
	if len(obj) != 1 {
		return nil, bad
	}
	seen := map[string]bool{}
	items := make([]spBindingRequest, len(rows))
	for i, row := range rows {
		fields, _ := row.(crObject)
		activate, ok := fields["activate"].(bool)
		if !ok {
			return nil, bad
		}
		delete(fields, "activate")
		in, err := spBindingItem(fields, apply)
		if err != nil || seen[in.child] {
			return nil, bad
		}
		seen[in.child] = true
		in.batchID, in.activate = id, activate
		items[i] = in
	}
	return items, nil
}

// Never nest execute calls: each transaction holds the Gateway advisory lock.
// Authenticate again for each row, including project-specific revocations.
func (g *Gateway) spBindingHandler(action string, handle endpoint) http.HandlerFunc {
	return routeHandler(func(r *http.Request) (reply, error) {
		const gate Gate = "binding.manage"
		out, err := g.execute(r, gate, action, handle)
		batch, ok := out.body.(spBindingBatch)
		if err != nil || !ok {
			return out, err
		}
		results := make([]crObject, len(batch.items))
		for i, in := range batch.items {
			if err := r.Context().Err(); err != nil {
				return reply{}, err
			}
			result, err := g.execute(r, gate, action, func(op *operation) (reply, error) {
				w := r.PathValue("workspace_id")
				op.event.WorkspaceID, op.event.ProjectID, op.event.ResourceID = w, in.child, in.child
				op.event.RequestID, op.event.Reason = in.batchID, "batchId="+in.batchID
				if op.actor.Actor.ID != batch.actor || !spAdminCanWrite(op, w) {
					return reply{}, errProjectInaccessible
				}
				return op.manageBindingItem(in, action != "")
			})
			row := crObject{"index": i, "projectId": in.child}
			if err == nil {
				row["result"] = result.body
			} else {
				var fault *apiError
				if !errors.As(err, &fault) {
					fault = errInternal
				}
				if fault.status == 401 || fault.status == 403 || fault.status == 404 {
					fault = errProjectInaccessible
				}
				row["error"] = fault
			}
			results[i] = row
		}
		return respond(http.StatusOK, crObject{"batchId": batch.items[0].batchID, "results": results}), nil
	})
}

// A failed apply does not advance the revision. Its committed audit event
// consumes that preview even if the permission or resource is later restored.
func (op *operation) checkBindingRetry(in spBindingRequest) error {
	var used bool
	err := op.row(`SELECT EXISTS(SELECT FROM gateway_audit WHERE workspace_id=$1 AND project_id=$2
 AND actor_id=$3 AND action=$4 AND request_id=$5 AND outcome<>'ok')`, op.event.WorkspaceID, in.child, op.actor.Actor.ID, op.event.Action, in.batchID).Scan(&used)
	if err != nil {
		return err
	}
	if used {
		return errReviewConflict
	}
	return nil
}
