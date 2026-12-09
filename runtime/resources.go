package runtime

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/whippet/corgi/internal/agentresources"
)

var resourceDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

func textResourceCapabilities() *agentresources.Capabilities {
	return &agentresources.Capabilities{
		ManifestVersions: []int{agentresources.PolicyVersion}, ContentFormats: []string{agentresources.TextFormat},
		MaxResolvedTextBytes: agentresources.MaxResolveBytes,
	}
}

// IntersectResourceCapabilities limits the Gateway's accepted declaration to
// what this process and its host offered.
func IntersectResourceCapabilities(offer, accepted *agentresources.Capabilities) *agentresources.Capabilities {
	if offer == nil || accepted == nil || accepted.MaxResolvedTextBytes < 1 ||
		!slices.Contains(accepted.ContentFormats, agentresources.TextFormat) {
		return nil
	}
	caps := textResourceCapabilities()
	caps.MaxResolvedTextBytes = min(caps.MaxResolvedTextBytes, offer.MaxResolvedTextBytes, accepted.MaxResolvedTextBytes)
	caps.ManifestVersions = nil
	for _, capability := range offer.RuntimeCapabilities {
		if slices.Contains(accepted.RuntimeCapabilities, capability) {
			caps.RuntimeCapabilities = append(caps.RuntimeCapabilities, capability)
		}
	}
	for _, version := range offer.ManifestVersions {
		if slices.Contains(accepted.ManifestVersions, version) &&
			(version != agentresources.PolicyVersion || slices.Contains(caps.RuntimeCapabilities, agentresources.LayeredLoad)) {
			caps.ManifestVersions = append(caps.ManifestVersions, version)
		}
	}
	if len(caps.ManifestVersions) == 0 {
		return nil
	}
	if !slices.Contains(caps.ManifestVersions, agentresources.PolicyVersion) {
		caps.RuntimeCapabilities = nil
	}
	for _, host := range offer.PackageHosts {
		if slices.Contains(accepted.PackageHosts, host) {
			caps.PackageHosts = append(caps.PackageHosts, host)
		}
	}
	for _, p := range offer.ReadyPackages {
		if slices.Contains(caps.PackageHosts, p.HostType) && slices.Contains(accepted.ReadyPackages, p) {
			caps.ReadyPackages = append(caps.ReadyPackages, p)
		}
	}
	return caps
}

// ValidGatewayOutput checks the decoded text that may be sent as a candidate
// result to Gateway. An empty string is an explicit candidate.
func ValidGatewayOutput(output string) bool {
	return len(output) <= 32768 && utf8.ValidString(output) && !strings.ContainsRune(output, 0)
}

// AgentResourceLoadError verifies a text assignment before exposing its content
// to a worker. An empty code also covers legacy assignments without a manifest.
func (a Assignment) AgentResourceLoadError(capabilities *agentresources.Capabilities) string {
	if a.PolicyResources != nil {
		return a.PolicyResourceLoadError(capabilities)
	}
	m := a.AgentResources
	if m == nil {
		return ""
	}
	if m.ManifestVersion != agentresources.Version || m.ResolverVersion != agentresources.Version ||
		slices.ContainsFunc(m.Entries, func(e agentresources.Entry) bool { return e.ContentFormat != agentresources.TextFormat }) {
		return "unsupported_format"
	}
	if !m.VerifyText() {
		return "digest_mismatch"
	}
	if m.AttachmentsSizeBytes != 0 || slices.ContainsFunc(m.Entries, func(e agentresources.Entry) bool { return e.Package != nil }) {
		return "package_not_ready"
	}
	if !capabilities.Supports(a.ProjectID, m) {
		return "unsupported_format"
	}
	if len(m.Entries) == 0 || slices.ContainsFunc(m.Entries, func(e agentresources.Entry) bool {
		return e.Trust != "platform" && e.Trust != "project"
	}) {
		return "load_failed"
	}
	return ""
}

// PolicyResourceLoadError checks a v2 projection against the assignment and the
// host's declaration. Package-capable hosts also verify each attachment before
// exposing the manifest.
func (a Assignment) PolicyResourceLoadError(capabilities *agentresources.Capabilities) string {
	m := a.PolicyResources
	if !m.VerifyText() {
		return "digest_mismatch"
	}
	tools := slices.Clone(a.Tools)
	slices.Sort(tools)
	if !slices.Equal(tools, m.ToolAllowlist) {
		return "load_failed"
	}
	if capabilities == nil || !slices.Contains(capabilities.ManifestVersions, agentresources.PolicyVersion) ||
		m.ResolvedTextSizeBytes > capabilities.MaxResolvedTextBytes ||
		!slices.Contains(capabilities.ContentFormats, agentresources.TextFormat) ||
		slices.ContainsFunc(m.RequiredHostCapabilities, func(capability string) bool {
			return !slices.Contains(capabilities.RuntimeCapabilities, capability)
		}) {
		return "unsupported_format"
	}
	if !capabilities.SupportsPolicy(a.ProjectID, m) {
		return "package_not_ready"
	}
	return ""
}

func (c *NodeClient) loadAgentResources(ctx context.Context, a *Assignment, capabilities *agentresources.Capabilities, retryDelay time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	manifest, policy := a.AgentResourceDigests()
	event := agentresources.LoadEvent{
		EventID: "resources-load", ManifestSHA256: manifest, PolicySnapshotDigest: policy, Status: "loaded",
	}
	if !resourceDigest.MatchString(manifest) || a.PolicyResources != nil && !resourceDigest.MatchString(policy) {
		return errors.New("agent resources: invalid manifest digest")
	}
	event.ErrorCode = a.AgentResourceLoadError(capabilities)
	if event.ErrorCode == "" && a.PolicyResources != nil {
		request, err := a.newChatRequest()
		if err != nil {
			event.ErrorCode = "load_failed"
		} else {
			a.preparedRequest = &request
		}
	}
	if event.ErrorCode != "" {
		event.Status = "failed"
	}
	err := c.reportAgentResources(ctx, a.Lease, event)
	var apiErr *APIError
	if ctx.Err() == nil && err != nil && (!errors.As(err, &apiErr) || apiErr.Status >= http.StatusInternalServerError) {
		pause(ctx, retryDelay)
		err = c.reportAgentResources(ctx, a.Lease, event)
	}
	if err != nil {
		return err
	}
	if event.ErrorCode != "" {
		return errors.New("agent resources: " + event.ErrorCode)
	}
	return ctx.Err()
}

func (c *NodeClient) reportAgentResources(ctx context.Context, lease Lease, event agentresources.LoadEvent) error {
	var receipt agentresources.LoadReceipt
	err := c.attempt(ctx, lease, "/agent-resources/loaded", struct {
		LeaseVersion int64 `json:"lease_version"`
		agentresources.LoadEvent
	}{lease.LeaseVersion, event}, &receipt)
	if err != nil {
		return err
	}
	if receipt.AttemptID != lease.AttemptID || receipt.LoadEvent != event || receipt.ReportedAt.IsZero() {
		return errors.New("invalid Gateway agent resource load receipt")
	}
	return nil
}
