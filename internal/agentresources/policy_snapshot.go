package agentresources

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

const (
	PolicyVersion         = 2
	PolicyProtocolHeader  = "X-Corgi-Agent-Resource-Policy"
	PlatformRequired      = "platform_required"
	StandardInstructions  = "standard"
	LayeredLoad           = "layered_load"
	GatewayToolsOnly      = "gateway_tools_only"
	GatewayVerifiedFinish = "gateway_verified_finish"
	HostReference         = "host_reference"
	GatewayVerified       = "gateway_verified"
)

type PolicyDecision struct {
	ResourceID       string              `json:"resource_id"`
	ResourceRevision int64               `json:"resource_revision"`
	PolicyRevision   int64               `json:"policy_revision"`
	PolicySource     string              `json:"policy_source"`
	State            PlatformPolicyState `json:"state"`
	Selection        string              `json:"selection"`
	SelectionVersion int64               `json:"selection_version"`
	Included         bool                `json:"included"`
	HardControls     bool                `json:"hard_controls"`
	ReasonCode       string              `json:"reason_code"`
}

type PolicyStep struct {
	ResourceID     string `json:"resource_id"`
	PolicyRevision int64  `json:"policy_revision"`
	PlatformPolicyStep
	ProfileSHA256 string `json:"profile_sha256"`
}

type PolicyEntry struct {
	Entry
	Name           string `json:"name,omitempty"`
	PolicyRevision int64  `json:"policy_revision,omitempty"`
	PolicySource   string `json:"policy_source,omitempty"`
}

type InstructionLayer struct {
	Layer   string        `json:"layer"`
	Entries []PolicyEntry `json:"entries"`
}

type PolicyResolution struct {
	ManifestVersion          int                `json:"manifest_version"`
	ResolverVersion          int                `json:"resolver_version"`
	AgentRevision            int64              `json:"agent_revision"`
	AssignmentRevision       int64              `json:"assignment_revision"`
	ResolvedTextSizeBytes    int                `json:"resolved_text_size_bytes"`
	AttachmentsSizeBytes     int                `json:"attachments_size_bytes"`
	InstructionLayers        []InstructionLayer `json:"instruction_layers"`
	ToolAllowlist            []string           `json:"tool_allowlist"`
	RequiredHostCapabilities []string           `json:"required_host_capabilities"`
	RequiredSteps            []PolicyStep       `json:"required_steps"`
	ResultMode               string             `json:"result_mode"`
}

// PolicySnapshot contains only metadata. The task's v1 manifest holds the
// fixed content and packages used to hydrate a v2 worker manifest.
type PolicySnapshot struct {
	PolicyFormatVersion        int              `json:"policy_format_version"`
	ProjectID                  string           `json:"project_id"`
	WorkspaceID                string           `json:"workspace_id"`
	AgentID                    string           `json:"agent_id"`
	Capability                 string           `json:"capability"`
	MigrationVersion           int64            `json:"migration_version"`
	PolicySnapshotDigest       string           `json:"policy_snapshot_digest"`
	Decisions                  []PolicyDecision `json:"decisions"`
	Resolution                 PolicyResolution `json:"resolution"`
	ParentPolicySnapshotDigest string           `json:"parent_policy_snapshot_digest,omitempty"`
}

type PolicyManifest struct {
	PolicyResolution
	PolicySnapshotDigest string `json:"policy_snapshot_digest"`
	ManifestSHA256       string `json:"manifest_sha256"`
}

func (s PolicySnapshot) RequiresV2() bool { return s.Resolution.ManifestVersion == PolicyVersion }

func (s PolicySnapshot) Hash() (string, error) {
	return canonicalPolicyHash("corgi-agent-resource-policy-snapshot-v2\n", struct {
		PolicySnapshot
		Resolution           policyDigestResolution `json:"resolution"`
		PolicySnapshotDigest string                 `json:"policy_snapshot_digest,omitempty"`
	}{PolicySnapshot: s, Resolution: s.Resolution.digestProjection()})
}

func (m PolicyManifest) Hash() (string, error) {
	return canonicalPolicyHash("corgi-agent-resource-policy-manifest-v2\n", struct {
		policyDigestResolution
		PolicySnapshotDigest string `json:"policy_snapshot_digest"`
	}{m.PolicyResolution.digestProjection(), m.PolicySnapshotDigest})
}

// VerifyText checks the policy wire shape and fixed inline bytes before a
// worker loads instructions. Package assets are verified during retrieval.
func (m PolicyManifest) VerifyText() bool {
	if m.ManifestVersion != PolicyVersion || m.ResolverVersion != PolicyVersion ||
		len(m.InstructionLayers) != 2 || m.InstructionLayers[0].Layer != PlatformRequired ||
		m.InstructionLayers[1].Layer != StandardInstructions ||
		!validPolicyDigest(m.PolicySnapshotDigest) ||
		!slices.Contains(m.RequiredHostCapabilities, LayeredLoad) ||
		(m.ResultMode != GatewayVerified && m.ResultMode != HostReference) ||
		(m.ResultMode == GatewayVerified) != (len(m.RequiredSteps) > 0) ||
		(m.ResultMode == GatewayVerified && !slices.Contains(m.RequiredHostCapabilities, GatewayVerifiedFinish)) ||
		len(m.RequiredSteps) > 64 {
		return false
	}
	var size, count int
	for i, layer := range m.InstructionLayers {
		for _, e := range layer.Entries {
			if !e.Entry.verifyText() || e.Required != (i == 0) ||
				(i == 0 && (e.Ref == nil || e.Trust != "platform" || e.Source != "platform_resource" || e.PolicyRevision < 1)) {
				return false
			}
			size += e.TextSizeBytes
			count++
		}
	}
	if count > MaxEntries || size > MaxResolveBytes || size != m.ResolvedTextSizeBytes {
		return false
	}
	digest, err := m.Hash()
	return err == nil && digest == m.ManifestSHA256
}

func validPolicyDigest(s string) bool {
	if len(s) != 64 || strings.ToLower(s) != s {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

// SupportsPolicy tests the worker's negotiated capabilities. Deployment
// approvals are checked independently by Gateway.
func (c *Capabilities) SupportsPolicy(project string, m *PolicyManifest) bool {
	if m == nil {
		return true
	}
	if c == nil || m.ManifestVersion != PolicyVersion || !slices.Contains(c.ManifestVersions, PolicyVersion) ||
		c.MaxResolvedTextBytes < m.ResolvedTextSizeBytes {
		return false
	}
	for _, required := range m.RequiredHostCapabilities {
		if !slices.Contains(c.RuntimeCapabilities, required) {
			return false
		}
	}
	for _, layer := range m.InstructionLayers {
		for _, entry := range layer.Entries {
			if !c.supportsEntry(project, entry.Entry) {
				return false
			}
		}
	}
	return true
}

type policyDigestEntry struct {
	PolicyEntry
	Name          string   `json:"name,omitempty"`
	TextBody      string   `json:"text_body,omitempty"`
	Package       *Package `json:"package,omitempty"`
	PackageSHA256 string   `json:"package_sha256,omitempty"`
}

type policyDigestLayer struct {
	Layer   string              `json:"layer"`
	Entries []policyDigestEntry `json:"entries"`
}

type policyDigestResolution struct {
	PolicyResolution
	InstructionLayers []policyDigestLayer `json:"instruction_layers"`
}

func (r PolicyResolution) digestProjection() policyDigestResolution {
	layers := make([]policyDigestLayer, 0, len(r.InstructionLayers))
	for _, layer := range r.InstructionLayers {
		entries := make([]policyDigestEntry, 0, len(layer.Entries))
		for _, e := range layer.Entries {
			projected := policyDigestEntry{PolicyEntry: e}
			if e.Package != nil {
				projected.PackageSHA256 = e.Package.SHA256
			}
			entries = append(entries, projected)
		}
		layers = append(layers, policyDigestLayer{Layer: layer.Layer, Entries: entries})
	}
	return policyDigestResolution{PolicyResolution: r, InstructionLayers: layers}
}

func canonicalPolicyHash(prefix string, projection any) (string, error) {
	data, err := json.Marshal(projection)
	if err != nil {
		return "", err
	}
	// Encoding a JSON object as a map sorts all keys. UseNumber preserves
	// revisions beyond the precision of a float64.
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var object map[string]any
	if err := decoder.Decode(&object); err != nil {
		return "", err
	}
	var canonical bytes.Buffer
	canonical.WriteString(prefix)
	encoder := json.NewEncoder(&canonical)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(object); err != nil {
		return "", err
	}
	return Digest(bytes.TrimSuffix(canonical.Bytes(), []byte("\n"))), nil
}

// WorkerManifest hydrates the ordered layers from the task's pinned B2
// content. The caller provides the attachment handles for the active lease.
func (s PolicySnapshot) WorkerManifest(contents *Manifest) (PolicyManifest, error) {
	badContent := errors.New("agent resource policy snapshot does not match pinned contents")
	if !s.RequiresV2() || contents == nil || !contents.VerifyText() ||
		contents.AgentRevision != s.Resolution.AgentRevision || contents.AssignmentRevision != s.Resolution.AssignmentRevision ||
		contents.ResolvedTextSizeBytes != s.Resolution.ResolvedTextSizeBytes ||
		contents.AttachmentsSizeBytes != s.Resolution.AttachmentsSizeBytes {
		return PolicyManifest{}, badContent
	}
	digest, err := s.Hash()
	if err != nil {
		return PolicyManifest{}, err
	}
	if s.PolicyFormatVersion != PolicyVersion || s.PolicySnapshotDigest != digest {
		return PolicyManifest{}, badContent
	}
	m := PolicyManifest{PolicyResolution: s.Resolution, PolicySnapshotDigest: digest}
	m.InstructionLayers = slices.Clone(s.Resolution.InstructionLayers)
	index := 0
	for i := range m.InstructionLayers {
		layer := &m.InstructionLayers[i]
		layer.Entries = slices.Clone(layer.Entries)
		for j := range layer.Entries {
			if index == len(contents.Entries) {
				return PolicyManifest{}, badContent
			}
			entry, content := &layer.Entries[j], contents.Entries[index]
			if !matchingPolicyContent(entry.Entry, content) {
				return PolicyManifest{}, badContent
			}
			entry.TextBody, entry.Package = content.TextBody, content.Package
			index++
		}
	}
	if index != len(contents.Entries) {
		return PolicyManifest{}, badContent
	}
	m.ManifestSHA256, err = m.Hash()
	return m, err
}

func matchingPolicyContent(a, b Entry) bool {
	sameRef := a.Ref == nil && b.Ref == nil || a.Ref != nil && b.Ref != nil && *a.Ref == *b.Ref
	samePackage := a.Package == nil && b.Package == nil ||
		a.Package != nil && b.Package != nil && a.Package.SHA256 == b.Package.SHA256
	return sameRef && samePackage && a.Kind == b.Kind && a.Source == b.Source && a.Trust == b.Trust &&
		a.ManualID == b.ManualID && a.ContentFormat == b.ContentFormat && a.TextSizeBytes == b.TextSizeBytes &&
		a.TextSHA256 == b.TextSHA256 && slices.Equal(a.RequiredTools, b.RequiredTools)
}
