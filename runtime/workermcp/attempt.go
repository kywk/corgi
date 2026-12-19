package workermcp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"slices"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
)

func (b *bridge) active() bool {
	return b.guard != nil && b.state.StopReason == "" && b.guard.live()
}

func (b *bridge) matchesLease(a assignment) bool {
	return b.state.Lease != nil && b.state.Lease.Lease == a.Lease && b.state.Lease.TaskID == a.TaskID
}

func (b *bridge) observe(remote *assignment) fault {
	b.remoteRunning = remote != nil && !remote.CancelRequested && remote.ExpiresAt.After(time.Now())
	switch {
	case remote == nil:
		return b.stopWork("stale_lease")
	case remote.CancelRequested:
		return b.stopWork(cancellationReason(remote.ReasonCode))
	case !b.remoteRunning:
		return b.stopWork("lease_expired")
	}
	if code := b.expire(); code != "" || b.state.StopReason != "" {
		return code
	}
	if !b.validWork(*remote) || b.state.Lease.ProjectID != remote.ProjectID ||
		b.state.Lease.WorkspaceID != remote.WorkspaceID || b.state.Lease.UserID != remote.UserID {
		if code := b.stopWork("policy_revoked"); code != "" {
			return code
		}
		return invalidState
	}
	lease := b.state.Lease
	if lease.PolicySnapshotDigest != "" {
		manifest, policy := remote.AgentResourceDigests()
		if manifest != lease.ManifestSHA256 || policy != lease.PolicySnapshotDigest {
			return b.stopWork("policy_revoked")
		}
	}
	if b.state.Offered && b.assignment != nil && !b.assignment.resourcesSupported(b.effectiveResources()) {
		return b.stopWork("policy_revoked")
	}
	if b.state.Lease.ExpiresAt.Equal(remote.ExpiresAt) {
		return ""
	}
	b.guard.renew(remote.ExpiresAt)
	if !b.guard.live() {
		return b.stopWork("lease_expired")
	}
	b.state.Lease.ExpiresAt = remote.ExpiresAt.UTC()
	return b.save()
}

func cancellationReason(reason string) string {
	switch reason {
	case "cancelled", "policy_revoked", "lease_expired", string(resourcePolicyEmergency):
		return reason
	default:
		return "cancelled"
	}
}

func (b *bridge) expire() fault {
	if b.guard != nil && !b.guard.live() && b.state.StopReason == "" {
		return b.stopWork("lease_expired")
	}
	return ""
}

func (b *bridge) stopWork(reason string) fault {
	if b.guard != nil {
		b.guard.stop()
	}
	if b.state.StopReason == reason || b.state.StopReason != "" && reason != string(resourcePolicyEmergency) {
		return ""
	}
	b.state.StopReason = reason
	for id, call := range b.state.Calls {
		call.Output = nil
		b.state.Calls[id] = call
	}
	b.packageEntrypoints = nil
	if reason == string(resourcePolicyEmergency) {
		b.resourceReceipt = nil
		if f := b.state.Finish; f != nil && !f.Confirmed && f.SendOutput {
			f.Output, f.Rejected, f.Rejection = "", true, resourcePolicyEmergency
		}
	}
	return b.save()
}

func (b *bridge) observePolicyFault(code fault) fault {
	if code == resourcePolicyEmergency {
		if disk := b.stopWork(string(code)); disk != "" {
			return disk
		}
	}
	return code
}

func (b *bridge) inactiveFault() fault {
	if b.state.StopReason == string(resourcePolicyEmergency) {
		return resourcePolicyEmergency
	}
	return staleLease
}

func (b *bridge) validWork(a assignment) bool {
	_, projectAllowed := b.cfg.project(a.WorkspaceID, a.ProjectID)
	return validReceiptLease(a) && a.ModelRoute == "external" && !a.CancelRequested && a.ModelID == "" &&
		a.ModelRequests == 0 && projectAllowed && identifier.MatchString(a.WorkspaceID) && identifier.MatchString(a.UserID) &&
		slices.Contains(b.cfg.Capabilities, a.Capability) && a.Input != nil
}

func (b *bridge) recordLease(a assignment) fault {
	lease := leaseOf(a)
	b.state.Lease = &lease
	b.guard = newLeaseGuard(b.ctx, lease.ExpiresAt)
	b.publishHeld()
	b.remoteRunning = !a.CancelRequested && a.ExpiresAt.After(time.Now())
	return b.save()
}

func (b *bridge) claim(ctx context.Context) (any, fault) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.stateFailed {
		return nil, reclaimPending
	}
	if !b.ready.Load() || b.sessionFailure != "" && b.assignment == nil || b.state.Finish != nil && b.resourceFailure == "" {
		return nil, invalidState
	}
	if b.state.Empty {
		return map[string]string{"status": "empty"}, ""
	}
	if !b.done() {
		if code := b.pulse(ctx); code != "" {
			return nil, code
		}
	}
	if b.state.StopReason != "" && b.resourceFailure == "" {
		if b.assignment != nil && b.assignment.hasPackages() && !b.state.Offered && !b.preparing {
			return nil, b.failResources(ctx, "asset_unavailable")
		}
		return nil, b.inactiveFault()
	}
	if b.assignment == nil {
		if code := b.acquire(ctx); code != "" {
			return nil, code
		}
		if b.state.Empty {
			return map[string]string{"status": "empty"}, ""
		}
	}
	if b.resourceFailure != "" {
		return nil, b.rejectResources(ctx)
	}
	if code := b.prepareAssignment(ctx); code != "" {
		return nil, code
	}
	a := b.assignment
	if !b.active() {
		if a.hasPackages() && !b.state.Offered {
			return nil, b.failResources(ctx, "asset_unavailable")
		}
		return nil, b.inactiveFault()
	}
	if !b.state.Offered {
		if a.hasPackages() && !a.resourcesSupported(b.effectiveResources()) {
			return nil, b.failResources(ctx, "package_not_ready")
		}
		if a.PolicyResources != nil && !a.resourcesSupported(b.effectiveResources()) {
			return nil, b.failResources(ctx, "unsupported_format")
		}
		b.state.Offered = true
		if code := b.save(); code != "" {
			return nil, code
		}
	}
	harness, domain := a.Harness, a.DomainInstructions
	if a.PolicyResources != nil {
		harness, domain = "", ""
	}
	return map[string]any{"status": "assigned", "assignment": publicAssignment{
		OutputRequired: a.OutputRequired,
		TaskID:         a.TaskID, AttemptID: a.AttemptID, ExpiresAt: b.state.Lease.ExpiresAt,
		ProjectID: a.ProjectID, WorkspaceID: a.WorkspaceID, AgentID: a.AgentID, Capability: a.Capability, Input: a.Input,
		Background: a.Background, Tools: b.tools.specs, ResumeInput: a.ResumeInput, PriorResultRef: a.PriorResultRef,
		Harness: harness, DomainInstructions: domain, Skills: a.Skills, AgentResources: a.PolicyResources,
		PackageEntrypoints: b.packageEntrypoints,
	}}, ""
}

func (b *bridge) acquire(ctx context.Context) fault {
	if b.state.ClaimID == "" {
		var random [16]byte
		if _, err := rand.Read(random[:]); err != nil {
			return invalidState
		}
		b.state.ClaimID = "worker-" + hex.EncodeToString(random[:])
		if code := b.save(); code != "" {
			return code
		}
	}
	a, code := b.gateway.claim(ctx, b.state.ClaimID, b.pool, b.slot)
	if code == capacityExhausted {
		// The Gateway still counts an attempt on this seat or group: nothing to take yet.
		b.state.Empty = true
		return b.save()
	}
	if code != "" {
		return code
	}
	if a != nil && b.pool != "" && (a.workerPool != b.pool || a.workerSlot != b.slot) {
		return invalidState // the Gateway placed the work on another seat
	}
	if a == nil {
		b.state.Empty = true
		return b.save()
	}
	if !b.validWork(*a) {
		return invalidState
	}
	b.assignment = a
	b.resourceFailure = a.resourceLoadError(b.effectiveResources())
	return b.recordLease(*a)
}

func (b *bridge) prepareAssignment(ctx context.Context) fault {
	if !b.active() {
		return staleLease
	}
	if b.tools != nil {
		return ""
	}
	if b.preparing {
		return reclaimPending
	}
	a := *b.assignment
	hasPackages := a.hasPackages()
	if hasPackages && !a.resourcesSupported(b.effectiveResources()) {
		return b.failResources(ctx, "package_not_ready")
	}
	b.preparing = true
	work, release := b.guard.bind(ctx)
	b.mu.Unlock()
	entrypoints, failure, code := b.loadPackages(work, a)
	var tools *boundTools
	if failure == "" && code == "" {
		tools, code = discoverTools(work, b.cfg, a)
	}
	release()
	b.mu.Lock()
	b.preparing = false
	b.tools = tools
	if code == resourcePolicyEmergency {
		return b.observePolicyFault(code)
	}
	if code == staleLease {
		if disk := b.stopWork("stale_lease"); disk != "" {
			return disk
		}
	}
	if failure != "" {
		return b.failResources(ctx, failure)
	}
	if !b.active() {
		if hasPackages {
			return b.failResources(ctx, "asset_unavailable")
		}
		return b.inactiveFault()
	}
	if code != "" {
		return code
	}
	b.packageEntrypoints = entrypoints
	if a.PolicyResources != nil || tools.mcp != nil || len(entrypoints) > 0 {
		return b.pulse(ctx)
	}
	return ""
}

type publicAssignment struct {
	OutputRequired     bool                           `json:"output_required,omitempty"`
	TaskID             string                         `json:"task_id"`
	AttemptID          string                         `json:"attempt_id"`
	ExpiresAt          time.Time                      `json:"expires_at"`
	ProjectID          string                         `json:"project_id"`
	WorkspaceID        string                         `json:"workspace_id"`
	AgentID            string                         `json:"agent_id,omitempty"`
	Capability         string                         `json:"capability"`
	Input              json.RawMessage                `json:"input"`
	Background         string                         `json:"background"`
	Tools              []toolSpec                     `json:"tools"`
	ResumeInput        json.RawMessage                `json:"resume_input,omitempty"`
	PriorResultRef     string                         `json:"prior_result_ref,omitempty"`
	Harness            string                         `json:"harness,omitempty"`
	DomainInstructions string                         `json:"domain_instructions,omitempty"`
	Skills             []string                       `json:"skills,omitempty"`
	AgentResources     *agentresources.PolicyManifest `json:"agent_resources,omitempty"`
	PackageEntrypoints []packageEntrypoint            `json:"package_entrypoints,omitempty"`
}

func (b *bridge) ownedAttempt(id string) fault {
	if b.stateFailed {
		return reclaimPending
	}
	if !b.ready.Load() || !b.state.Offered || b.state.Lease == nil || b.state.Lease.AttemptID != id {
		return notFound
	}
	return ""
}

func (b *bridge) status(ctx context.Context, id string) (any, fault) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if code := b.ownedAttempt(id); code != "" {
		return nil, code
	}
	if b.done() {
		return b.terminal(), ""
	}
	code := b.pulse(ctx)
	if disk := b.expire(); disk != "" {
		return nil, disk
	}
	if code == "" && b.state.StopReason == "stale_lease" && b.canReplayFinish() {
		if code = b.submit(ctx); code == "" {
			return b.terminal(), ""
		}
	}
	if reason := b.state.StopReason; reason != "" {
		return map[string]any{"attempt_id": id, "status": "cancelling", "reason_code": reason, "expires_at": b.state.Lease.ExpiresAt}, ""
	}
	if b.softStop != "" {
		return map[string]any{"attempt_id": id, "status": "cancelling", "reason_code": b.softStop, "expires_at": b.state.Lease.ExpiresAt}, ""
	}
	if code != "" {
		return nil, code
	}
	return map[string]any{"attempt_id": id, "status": "running", "expires_at": b.state.Lease.ExpiresAt}, ""
}

func (b *bridge) terminal() any {
	return map[string]string{"attempt_id": b.state.Lease.AttemptID, "status": b.state.Finish.Status}
}
