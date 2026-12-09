package main

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"

	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/runtime"
)

var sha256Digest = regexp.MustCompile(`^[0-9a-f]{64}$`)
var loadErrorCodes = []string{"digest_mismatch", "asset_unavailable", "unsupported_format", "package_not_ready", "load_failed"}

var runtimeCapabilityIDs = []string{
	agentresources.LayeredLoad, agentresources.GatewayToolsOnly, "egress_isolation", agentresources.GatewayVerifiedFinish,
}

func parseResourceOffer(raw json.RawMessage) (*agentresources.Capabilities, bool) {
	fields, ok := objectFields(raw)
	if !ok {
		return nil, false
	}
	for field := range fields {
		switch field {
		case "manifest_versions", "content_formats", "max_resolved_text_bytes", "package_hosts", "runtime_capabilities":
		default:
			return nil, false
		}
	}
	var offer agentresources.Capabilities
	if json.Unmarshal(raw, &offer) != nil ||
		!slices.Equal(offer.ContentFormats, []string{agentresources.TextFormat}) ||
		offer.MaxResolvedTextBytes < 1 || offer.MaxResolvedTextBytes > agentresources.MaxResolveBytes ||
		string(fields["package_hosts"]) == "null" || len(offer.PackageHosts) > 32 {
		return nil, false
	}
	switch {
	case slices.Equal(offer.ManifestVersions, []int{agentresources.Version}):
		if fields["runtime_capabilities"] != nil {
			return nil, false
		}
	case slices.Equal(offer.ManifestVersions, []int{agentresources.PolicyVersion}),
		slices.Equal(offer.ManifestVersions, []int{agentresources.Version, agentresources.PolicyVersion}):
		if !slices.Contains(offer.RuntimeCapabilities, agentresources.LayeredLoad) || !validRuntimeOffer(offer.RuntimeCapabilities) {
			return nil, false
		}
	default:
		return nil, false
	}
	hosts := make(map[string]bool, len(offer.PackageHosts))
	for _, host := range offer.PackageHosts {
		if !identifier.MatchString(host) || hosts[host] {
			return nil, false
		}
		hosts[host] = true
	}
	return &offer, true
}

func validRuntimeOffer(ids []string) bool {
	seen := make(map[string]bool, len(runtimeCapabilityIDs))
	for _, id := range ids {
		if seen[id] || !slices.Contains(runtimeCapabilityIDs, id) {
			return false
		}
		seen[id] = true
	}
	return true
}

func sameResourceOffer(a, b *agentresources.Capabilities) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.MaxResolvedTextBytes == b.MaxResolvedTextBytes && slices.Equal(a.PackageHosts, b.PackageHosts) &&
		slices.Equal(a.ManifestVersions, b.ManifestVersions) && slices.Equal(a.RuntimeCapabilities, b.RuntimeCapabilities)
}

func (b *bridge) negotiateResources(ctx context.Context, requested *agentresources.Capabilities) (*agentresources.Capabilities, fault) {
	resourceProtocol, policyProtocol := b.resourceProtocol, b.policyProtocol
	offer := b.resourceCapabilityOffer(ctx, requested)
	if code := b.pulseWithResources(ctx, offer); code != "" {
		return nil, code
	}
	if requested != nil && (b.resourceProtocol && !resourceProtocol || b.policyProtocol && !policyProtocol) {
		offer = b.resourceCapabilityOffer(ctx, requested)
		if code := b.pulseWithResources(ctx, offer); code != "" {
			return nil, code
		}
	}
	return runtime.IntersectResourceCapabilities(b.protocolResourceOffer(offer), b.gatewayResourceCapabilities), ""
}

func legacyResourceOffer(offer *agentresources.Capabilities) *agentresources.Capabilities {
	if offer == nil || !slices.Contains(offer.ManifestVersions, agentresources.Version) {
		return nil
	}
	legacy := *offer
	legacy.ManifestVersions = []int{agentresources.Version}
	legacy.RuntimeCapabilities = nil
	return &legacy
}

func (b *bridge) protocolResourceOffer(offer *agentresources.Capabilities) *agentresources.Capabilities {
	if !b.resourceProtocol {
		return nil
	}
	if !b.policyProtocol {
		return legacyResourceOffer(offer)
	}
	return offer
}

func (b *bridge) resourceCapabilityOffer(ctx context.Context, requested *agentresources.Capabilities) *agentresources.Capabilities {
	return buildResourceOffer(ctx, b.cfg.PackageInstallations, b.protocolResourceOffer(requested))
}

func v2RegisterOffer(ctx context.Context, cfg config, requested *agentresources.Capabilities) *agentresources.Capabilities {
	if requested == nil || !slices.Contains(requested.ManifestVersions, agentresources.PolicyVersion) {
		return nil
	}
	v2 := *requested
	v2.ManifestVersions = []int{agentresources.PolicyVersion}
	return buildResourceOffer(ctx, cfg.PackageInstallations, &v2)
}

func buildResourceOffer(ctx context.Context, packages []packageInstallation, requested *agentresources.Capabilities) *agentresources.Capabilities {
	if requested == nil {
		return nil
	}
	offer := *requested
	offer.RuntimeCapabilities = nil
	offer.PackageHosts, offer.ReadyPackages = nil, nil
	// stdio controls the bridge, while the external host controls its other
	// tools and network. Deployment approval is checked by Gateway.
	for _, capability := range []string{agentresources.GatewayVerifiedFinish, agentresources.LayeredLoad} {
		if slices.Contains(requested.RuntimeCapabilities, capability) {
			offer.RuntimeCapabilities = append(offer.RuntimeCapabilities, capability)
		}
	}
	readyHosts := make(map[string]bool, len(requested.PackageHosts))
	for _, p := range packages {
		if !slices.Contains(requested.PackageHosts, p.HostType) {
			continue
		}
		if _, ok := p.verifiedEntrypoint(ctx); ok {
			offer.ReadyPackages = append(offer.ReadyPackages, p.ReadyPackage)
			readyHosts[p.HostType] = true
		}
	}
	for _, host := range requested.PackageHosts {
		if readyHosts[host] {
			offer.PackageHosts = append(offer.PackageHosts, host)
		}
	}
	return &offer
}

func (b *bridge) effectiveResources() *agentresources.Capabilities {
	return runtime.IntersectResourceCapabilities(b.protocolResourceOffer(b.resourceCapabilities), b.gatewayResourceCapabilities)
}

func (a assignment) hasPackages() bool {
	return slices.ContainsFunc(a.resourceEntries(), func(e agentresources.Entry) bool {
		return e.Package != nil
	})
}

func (a assignment) resourceEntries() []agentresources.Entry {
	if a.PolicyResources != nil {
		var entries []agentresources.Entry
		for _, layer := range a.PolicyResources.InstructionLayers {
			for _, entry := range layer.Entries {
				entries = append(entries, entry.Entry)
			}
		}
		return entries
	}
	if a.AgentResources != nil {
		return a.AgentResources.Entries
	}
	return nil
}

func (a assignment) resourcesSupported(caps *agentresources.Capabilities) bool {
	if a.PolicyResources != nil {
		return caps.SupportsPolicy(a.ProjectID, a.PolicyResources)
	}
	return caps.Supports(a.ProjectID, a.AgentResources)
}

func (a assignment) resourceLoadError(capabilities *agentresources.Capabilities) string {
	if a.PolicyResources != nil {
		if code := a.PolicyResourceLoadError(capabilities); code != "" {
			return code
		}
		return a.packageLoadError(a.PolicyResources.AttachmentsSizeBytes)
	}
	if !a.hasPackages() {
		return a.Assignment.AgentResourceLoadError(capabilities)
	}
	m := a.AgentResources
	if m.ManifestVersion != agentresources.Version || m.ResolverVersion != agentresources.Version ||
		slices.ContainsFunc(m.Entries, func(e agentresources.Entry) bool { return e.ContentFormat != agentresources.TextFormat }) {
		return "unsupported_format"
	}
	if !m.VerifyText() {
		return "digest_mismatch"
	}
	if code := a.packageLoadError(m.AttachmentsSizeBytes); code != "" {
		return code
	}
	if capabilities == nil || m.ResolvedTextSizeBytes > capabilities.MaxResolvedTextBytes {
		return "unsupported_format"
	}
	if !a.resourcesSupported(capabilities) {
		return "package_not_ready"
	}
	return ""
}

func (a assignment) packageLoadError(attachmentsSize int) string {
	var count, size int
	for _, e := range a.resourceEntries() {
		if e.Trust != "platform" && e.Trust != "project" {
			return "load_failed"
		}
		if e.Package == nil {
			continue
		}
		if e.Kind != "skill" || (e.Source != "platform_resource" && e.Source != "project_resource") ||
			e.Ref == nil || !validPackageRef(*e.Ref) || !validPackageDeclaration(*e.Package, e.TextSHA256, e.RequiredTools) {
			return "digest_mismatch"
		}
		for _, attachment := range e.Package.Attachments {
			if !identifier.MatchString(attachment.AssetID) {
				return "asset_unavailable"
			}
			count++
			size += attachment.SizeBytes
			if count > agentresources.MaxAttachments || size > agentresources.MaxResolveAssetsBytes {
				return "digest_mismatch"
			}
		}
	}
	if size != attachmentsSize {
		return "digest_mismatch"
	}
	return ""
}

func (b *bridge) resourceReadyFault() fault {
	if !b.assignment.HasAgentResources() || b.resourceReceipt != nil && b.resourceReceipt.Status == "loaded" {
		return ""
	}
	if b.assignment.PolicyResources != nil {
		return resourcePolicyLoadRequired
	}
	return invalidState
}

func parseLoadEvent(args map[string]json.RawMessage) (agentresources.LoadEvent, bool) {
	id, _ := stringField(args["event_id"])
	digest, _ := stringField(args["manifest_sha256"])
	status, _ := stringField(args["status"])
	code, _ := stringField(args["error_code"])
	event := agentresources.LoadEvent{EventID: id, ManifestSHA256: digest, Status: status, ErrorCode: code}
	fieldCount := len(args)
	if raw, exists := args["policy_snapshot_digest"]; exists {
		policyDigest, _ := stringField(raw)
		if !sha256Digest.MatchString(policyDigest) {
			return event, false
		}
		event.PolicySnapshotDigest = policyDigest
		fieldCount--
	}
	if !identifier.MatchString(id) || !sha256Digest.MatchString(digest) {
		return event, false
	}
	return event, (status == "loaded" && fieldCount == 4 && args["error_code"] == nil) ||
		(status == "failed" && fieldCount == 5 && slices.Contains(loadErrorCodes, code))
}

func (b *bridge) resourcesLoaded(ctx context.Context, attemptID string, event agentresources.LoadEvent) (any, fault) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if code := b.ownedAttempt(attemptID); code != "" {
		return nil, code
	}
	if !b.active() {
		return nil, b.inactiveFault()
	}
	if code := b.pulse(ctx); code != "" {
		return nil, code
	}
	if !b.active() {
		return nil, b.inactiveFault()
	}
	if !b.assignment.HasAgentResources() {
		return nil, invalidState
	}
	manifest, policy := b.assignment.AgentResourceDigests()
	if (event.PolicySnapshotDigest == "") != (policy == "") {
		return nil, invalidRequest
	}
	if event.ManifestSHA256 != manifest || event.PolicySnapshotDigest != policy {
		return nil, resourceDigestMismatch
	}
	receipt, code := b.reportResources(ctx, event)
	if code != "" {
		return nil, code
	}
	if !b.active() {
		return nil, b.inactiveFault()
	}
	b.resourceReceipt = &receipt
	return receipt, ""
}

func (b *bridge) reportResources(ctx context.Context, event agentresources.LoadEvent) (agentresources.LoadReceipt, fault) {
	work, release := b.guard.bind(ctx)
	defer release()
	receipt, code := b.gateway.resourcesLoaded(work, b.state.Lease.Lease, event)
	return receipt, b.observePolicyFault(code)
}

func (b *bridge) failResources(ctx context.Context, reason string) fault {
	b.resourceFailure = reason
	return b.rejectResources(ctx)
}

// A rejected manifest was never offered to the Agent. The normal finish
// journal can therefore reclaim its lease without a stop acknowledgement.
func (b *bridge) rejectResources(ctx context.Context) fault {
	if !b.done() {
		if b.state.Finish == nil && b.active() {
			manifest, policy := b.assignment.AgentResourceDigests()
			if sha256Digest.MatchString(manifest) && (b.assignment.PolicyResources == nil || sha256Digest.MatchString(policy)) {
				b.resourceReportAttempts++
				_, code := b.reportResources(ctx, agentresources.LoadEvent{
					EventID: "resources-load", ManifestSHA256: manifest, PolicySnapshotDigest: policy,
					Status: "failed", ErrorCode: b.resourceFailure,
				})
				if code.retryable() && b.active() && b.resourceReportAttempts < 2 {
					return code
				}
			}
			b.state.Finish = &finishRecord{Status: "failed"}
			if code := b.save(); code != "" {
				return code
			}
		}
		if code := b.settlePrevious(ctx, true); code != "" {
			return code
		}
	}
	if b.resourceFailure == "digest_mismatch" {
		return resourceDigestMismatch
	}
	if b.state.StopReason == string(resourcePolicyEmergency) {
		return resourcePolicyEmergency
	}
	if b.resourceFailure == "asset_unavailable" && b.state.StopReason != "" {
		return staleLease
	}
	return invalidState
}
