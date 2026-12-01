package runtime

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
)

var resourceDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

func textResourceCapabilities() *agentresources.Capabilities {
	return &agentresources.Capabilities{
		ManifestVersions: []int{agentresources.Version}, ContentFormats: []string{agentresources.TextFormat},
		MaxResolvedTextBytes: agentresources.MaxResolveBytes,
	}
}

// AgentResourceLoadError verifies a text assignment before exposing its content
// to a worker. An empty code also covers legacy assignments without a manifest.
func (a Assignment) AgentResourceLoadError(capabilities *agentresources.Capabilities) string {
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

func (c *NodeClient) loadAgentResources(ctx context.Context, a Assignment, capabilities *agentresources.Capabilities, retryDelay time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	event := agentresources.LoadEvent{EventID: "resources-load", ManifestSHA256: a.AgentResources.ManifestSHA256, Status: "loaded"}
	if !resourceDigest.MatchString(event.ManifestSHA256) {
		return errors.New("agent resources: invalid manifest digest")
	}
	event.ErrorCode = a.AgentResourceLoadError(capabilities)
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
