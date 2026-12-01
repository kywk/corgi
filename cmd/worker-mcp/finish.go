package main

import (
	"context"
	"encoding/json"
	"net/http"
)

// Registration leaves the node draining until the previous process's work is
// accounted for. Replaying an unanswered claim in this state cannot take a new task.
func (b *bridge) recover(ctx context.Context, remote *assignment) fault {
	if b.state.Lease == nil && b.state.ClaimID != "" && !b.state.Empty {
		old, code := b.gateway.claim(ctx, b.state.ClaimID)
		if code != "" && code != staleLease {
			return code
		}
		if code == staleLease && remote != nil && remote.CancelRequested {
			// A stale claim receipt and the sole outstanding lease on this node
			// refer to the interrupted claim. No assignment was offered locally.
			old = remote
		}
		if old != nil {
			if !old.CancelRequested && !b.validWork(*old) {
				return invalidState
			}
			if code := b.recordLease(*old); code != "" {
				return code
			}
			if remote == nil {
				remote = old
			}
		}
	}
	if remote != nil && !b.matchesLease(*remote) {
		return reclaimPending
	}
	if b.state.Lease != nil && !b.done() {
		if b.guard == nil {
			b.guard = newLeaseGuard(b.ctx, b.state.Lease.ExpiresAt)
		}
		if code := b.expire(); code != "" {
			return code
		}
		if code := b.observe(remote); code != "" {
			return code
		}
		if code := b.settlePrevious(ctx, remote != nil); code != "" {
			return code
		}
	} else if remote != nil {
		return reclaimPending
	}
	if b.guard != nil {
		b.guard.stop()
		b.guard = nil
	}
	if b.state.ClaimID == "" && b.state.Lease == nil {
		return ""
	}
	b.state = journal{Scope: b.state.Scope}
	return b.save()
}

func (b *bridge) settlePrevious(ctx context.Context, remoteHeld bool) fault {
	f := b.state.Finish
	if !remoteHeld {
		if b.canReplayFinish() {
			if code := b.submit(ctx); code != "" && code != staleLease && code != notFound {
				return code
			}
		}
		return ""
	}
	if b.state.Offered && f == nil || b.state.toolUnconfirmed() {
		return reclaimPending
	}
	if f != nil && (f.Status == "cancelled" || !f.Rejected && b.active() || b.canReplayFinish()) {
		code := b.submit(ctx)
		if code != staleLease || f.Status == "cancelled" {
			return code
		}
		if f.Dispatched && !f.Rejected {
			return reclaimPending
		}
	}
	if f != nil && (f.StoreUnconfirmed || f.Dispatched && !f.Rejected) {
		return reclaimPending
	}
	if code := b.beginCancellation(); code != "" {
		return code
	}
	return b.submit(ctx)
}

func (b *bridge) canReplayFinish() bool {
	f := b.state.Finish
	return f != nil && f.Dispatched && !f.Rejected && !b.remoteRunning
}

func (b *bridge) finish(ctx context.Context, id, status, output string) (any, fault) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if code := b.ownedAttempt(id); code != "" {
		return nil, code
	}
	wanted := finishRecord{Status: status, Output: output}
	if status == "succeeded" {
		wanted.Digest = digest([]byte(output))
	}
	f := b.state.Finish
	changed := f != nil && (f.Status != wanted.Status || f.Digest != wanted.Digest)
	if f != nil && f.Confirmed {
		if changed {
			return nil, idempotencyConflict
		}
		return b.terminal(), ""
	}
	if status == "cancelled" && f == nil {
		// Record the Agent's stop acknowledgement before trying to cancel I/O.
		if code := b.beginCancellation(); code != "" {
			return nil, code
		}
	}
	if code := b.pulse(ctx); code != "" {
		if status != "cancelled" && b.state.StopReason != "" && (f == nil || !f.Dispatched) {
			return nil, staleLease
		}
		return nil, code
	}
	if changed {
		if status != "cancelled" || b.active() {
			return nil, idempotencyConflict
		}
		if f.Dispatched && !f.Rejected {
			if !b.canReplayFinish() {
				return nil, reclaimPending
			}
			if code := b.submit(ctx); code != staleLease {
				if code == "" {
					return nil, idempotencyConflict
				}
				return nil, code
			}
		}
		if f.StoreUnconfirmed || b.storing {
			return nil, reclaimPending
		}
		if code := b.beginCancellation(); code != "" {
			return nil, code
		}
	}
	if status != "cancelled" && !b.active() && !b.canReplayFinish() {
		return nil, staleLease
	}
	if status == "succeeded" && !b.resourcesReady() {
		return nil, invalidState
	}
	if b.state.toolUnconfirmed() {
		return nil, reclaimPending
	}
	if b.state.Finish == nil {
		b.state.Finish = &wanted
		if code := b.save(); code != "" {
			return nil, code
		}
	}
	if code := b.submit(ctx); code != "" {
		return nil, code
	}
	return b.terminal(), ""
}

func (b *bridge) beginCancellation() fault {
	b.state.Finish = &finishRecord{Status: "cancelled"}
	if b.state.StopReason != "" {
		return b.save()
	}
	return b.stopWork("cancelled")
}

func (b *bridge) submit(ctx context.Context) fault {
	f := b.state.Finish
	if f.Confirmed {
		return ""
	}
	if f.Rejected || f.Status != "cancelled" && !b.active() && !b.canReplayFinish() {
		return staleLease
	}
	if b.storing || b.state.toolUnconfirmed() || f.Status == "cancelled" && f.StoreUnconfirmed {
		return reclaimPending
	}
	if f.Status == "succeeded" && f.ResultRef == "" {
		if code := b.saveResult(ctx, f); code != "" {
			return code
		}
		// The store may have taken long enough for the heartbeat to see a
		// cancellation, or for the Gateway connection to be lost.
		if code := b.pulse(ctx); code != "" {
			return code
		}
		if !b.active() {
			return staleLease
		}
	}
	if !f.Dispatched {
		f.Dispatched = true
		if code := b.save(); code != "" {
			return code
		}
	}
	request := ctx
	if f.Status != "cancelled" && b.active() {
		var release func()
		request, release = b.guard.bind(ctx)
		defer release()
	}
	code := b.gateway.finish(request, *b.state.Lease, *f)
	if code == "" {
		f.Confirmed = true
		b.state.Calls = nil
		b.guard.stop()
		return b.save()
	}
	if f.Status != "cancelled" && (code == staleLease || code == policyDenied) {
		f.Rejected = true
		if disk := b.stopWork("stale_lease"); disk != "" {
			return disk
		}
		if disk := b.save(); disk != "" {
			return disk
		}
		return staleLease
	}
	return code
}

func (b *bridge) saveResult(ctx context.Context, f *finishRecord) fault {
	f.StoreUnconfirmed = true
	if code := b.save(); code != "" {
		return code
	}
	b.storing = true
	lease := *b.state.Lease
	project := b.cfg.Projects[lease.ProjectID]
	output := f.Output
	work, release := b.guard.bind(ctx)
	b.mu.Unlock()
	ref, code := storeResult(work, b.cfg.domainHTTP, project, lease, output)
	release()
	b.mu.Lock()
	b.storing = false
	if code == resultStoreUnavailable {
		return code
	}
	f.StoreUnconfirmed = false
	if code == "" {
		f.ResultRef, f.Output = ref, ""
	}
	if disk := b.save(); disk != "" {
		return disk
	}
	return code
}

func storeResult(ctx context.Context, client *http.Client, project projectConfig, lease workLease, output string) (string, fault) {
	status, body, received := postJSON(ctx, client, project.ResultURL, project.callbackToken, "", map[string]string{
		"project_id": lease.ProjectID, "workspace_id": lease.WorkspaceID, "user_id": lease.UserID,
		"task_id": lease.TaskID, "attempt_id": lease.AttemptID, "output": output,
	})
	switch status {
	case http.StatusConflict:
		return "", idempotencyConflict
	case http.StatusUnauthorized, http.StatusForbidden:
		return "", policyDenied
	case http.StatusOK, http.StatusCreated:
		var result struct {
			Ref string `json:"result_ref"`
		}
		if received && json.Unmarshal(body, &result) == nil && resultReference.MatchString(result.Ref) {
			return result.Ref, ""
		}
	}
	return "", resultStoreUnavailable
}
