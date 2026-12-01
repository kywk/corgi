package main

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"

	"github.com/whippet/corgi/internal/agentresources"
)

var sha256Digest = regexp.MustCompile(`^[0-9a-f]{64}$`)
var loadErrorCodes = []string{"digest_mismatch", "asset_unavailable", "unsupported_format", "package_not_ready", "load_failed"}

func parseResourceOffer(raw json.RawMessage) (*agentresources.Capabilities, bool) {
	fields, ok := objectFields(raw)
	if !ok {
		return nil, false
	}
	for field := range fields {
		switch field {
		case "manifest_versions", "content_formats", "max_resolved_text_bytes", "package_hosts":
		default:
			return nil, false
		}
	}
	var offer agentresources.Capabilities
	if json.Unmarshal(raw, &offer) != nil || !slices.Equal(offer.ManifestVersions, []int{agentresources.Version}) ||
		!slices.Equal(offer.ContentFormats, []string{agentresources.TextFormat}) ||
		offer.MaxResolvedTextBytes < 1 || offer.MaxResolvedTextBytes > agentresources.MaxResolveBytes ||
		string(fields["package_hosts"]) == "null" || len(offer.PackageHosts) > 32 {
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

func sameResourceOffer(a, b *agentresources.Capabilities) bool {
	if a == nil || b == nil {
		return a == b
	}
	// The parser has already selected the single supported version and format.
	return a.MaxResolvedTextBytes == b.MaxResolvedTextBytes && slices.Equal(a.PackageHosts, b.PackageHosts)
}

func (b *bridge) negotiateResources(ctx context.Context, requested *agentresources.Capabilities) (*agentresources.Capabilities, fault) {
	var offer *agentresources.Capabilities
	if requested != nil && b.resourceProtocol {
		offer = b.resourceCapabilityOffer(ctx, requested)
	}
	if code := b.pulseWithResources(ctx, offer); code != "" {
		return nil, code
	}
	if offer == nil && requested != nil && b.resourceProtocol {
		// A Gateway may first announce support in the heartbeat response.
		offer = b.resourceCapabilityOffer(ctx, requested)
		if code := b.pulseWithResources(ctx, offer); code != "" {
			return nil, code
		}
	}
	return resourceIntersection(offer, b.gatewayResourceCapabilities), ""
}

func textOnly(requested *agentresources.Capabilities) *agentresources.Capabilities {
	return &agentresources.Capabilities{
		ManifestVersions: []int{agentresources.Version}, ContentFormats: []string{agentresources.TextFormat},
		MaxResolvedTextBytes: min(requested.MaxResolvedTextBytes, agentresources.MaxResolveBytes),
	}
}

func (b *bridge) resourceCapabilityOffer(ctx context.Context, requested *agentresources.Capabilities) *agentresources.Capabilities {
	offer := textOnly(requested)
	readyHosts := make(map[string]bool, len(requested.PackageHosts))
	for _, p := range b.cfg.PackageInstallations {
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
	return offer
}

func resourceIntersection(offered, accepted *agentresources.Capabilities) *agentresources.Capabilities {
	if offered == nil || accepted == nil || accepted.MaxResolvedTextBytes < 1 ||
		!slices.Contains(accepted.ManifestVersions, agentresources.Version) || !slices.Contains(accepted.ContentFormats, agentresources.TextFormat) {
		return nil
	}
	result := *offered
	result.MaxResolvedTextBytes = min(offered.MaxResolvedTextBytes, accepted.MaxResolvedTextBytes)
	result.PackageHosts, result.ReadyPackages = nil, nil
	for _, host := range offered.PackageHosts {
		if slices.Contains(accepted.PackageHosts, host) {
			result.PackageHosts = append(result.PackageHosts, host)
		}
	}
	for _, p := range offered.ReadyPackages {
		if slices.Contains(result.PackageHosts, p.HostType) && slices.Contains(accepted.ReadyPackages, p) {
			result.ReadyPackages = append(result.ReadyPackages, p)
		}
	}
	return &result
}

func (b *bridge) effectiveResources() *agentresources.Capabilities {
	return resourceIntersection(b.resourceCapabilities, b.gatewayResourceCapabilities)
}

func (a assignment) hasPackages() bool {
	return a.AgentResources != nil && slices.ContainsFunc(a.AgentResources.Entries, func(e agentresources.Entry) bool {
		return e.Package != nil
	})
}

func (a assignment) resourceLoadError(capabilities *agentresources.Capabilities) string {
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
	var count, size int
	for _, e := range m.Entries {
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
	if size != m.AttachmentsSizeBytes {
		return "digest_mismatch"
	}
	if capabilities == nil || m.ResolvedTextSizeBytes > capabilities.MaxResolvedTextBytes {
		return "unsupported_format"
	}
	if !capabilities.Supports(a.ProjectID, m) {
		return "package_not_ready"
	}
	return ""
}

func (b *bridge) resourcesReady() bool {
	return b.assignment.AgentResources == nil || b.resourceReceipt != nil && b.resourceReceipt.Status == "loaded"
}

func parseLoadEvent(args map[string]json.RawMessage) (agentresources.LoadEvent, bool) {
	id, _ := stringField(args["event_id"])
	digest, _ := stringField(args["manifest_sha256"])
	status, _ := stringField(args["status"])
	code, _ := stringField(args["error_code"])
	event := agentresources.LoadEvent{EventID: id, ManifestSHA256: digest, Status: status, ErrorCode: code}
	if !identifier.MatchString(id) || !sha256Digest.MatchString(digest) {
		return event, false
	}
	return event, (status == "loaded" && len(args) == 4 && args["error_code"] == nil) ||
		(status == "failed" && len(args) == 5 && slices.Contains(loadErrorCodes, code))
}

func (b *bridge) resourcesLoaded(ctx context.Context, attemptID string, event agentresources.LoadEvent) (any, fault) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if code := b.ownedAttempt(attemptID); code != "" {
		return nil, code
	}
	if !b.active() {
		return nil, staleLease
	}
	if code := b.pulse(ctx); code != "" {
		return nil, code
	}
	if !b.active() {
		return nil, staleLease
	}
	manifest := b.assignment.AgentResources
	if manifest == nil {
		return nil, invalidState
	}
	if event.ManifestSHA256 != manifest.ManifestSHA256 {
		return nil, resourceDigestMismatch
	}
	receipt, code := b.reportResources(ctx, event)
	if code != "" {
		return nil, code
	}
	b.resourceReceipt = &receipt
	return receipt, ""
}

func (b *bridge) reportResources(ctx context.Context, event agentresources.LoadEvent) (agentresources.LoadReceipt, fault) {
	work, release := b.guard.bind(ctx)
	defer release()
	return b.gateway.resourcesLoaded(work, b.state.Lease.Lease, event)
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
			sha := b.assignment.AgentResources.ManifestSHA256
			if sha256Digest.MatchString(sha) {
				b.resourceReportAttempts++
				_, code := b.reportResources(ctx, agentresources.LoadEvent{
					EventID: "resources-load", ManifestSHA256: sha, Status: "failed", ErrorCode: b.resourceFailure,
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
	if b.resourceFailure == "asset_unavailable" && b.state.StopReason != "" {
		return staleLease
	}
	return invalidState
}
