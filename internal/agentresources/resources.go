// Package agentresources defines the versioned representation shared by the Gateway and workers.
package agentresources

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	Version               = 1
	TextFormat            = "text/plain"
	MaxTextBytes          = 32 * 1024
	MaxResolveBytes       = 128 * 1024
	MaxEntries            = 128
	MaxAttachments        = 64
	MaxAssetBytes         = 8 * 1024 * 1024
	MaxPackageBytes       = 32 * 1024 * 1024
	MaxResolveAssetsBytes = 64 * 1024 * 1024
	ProtocolHeader        = "X-Corgi-Agent-Resources"
)

type Ref struct {
	ResourceID string `json:"resource_id"`
	Revision   int64  `json:"revision"`
}

type ManualSkill struct {
	ID            string   `json:"manual_id"`
	Name          string   `json:"name"`
	TextBody      string   `json:"text_body"`
	RequiredTools []string `json:"required_tools"`
}

type Catalog struct {
	HarnessRefs        []Ref         `json:"harness_refs"`
	AllowedHarnessRefs []Ref         `json:"allowed_harness_refs"`
	RequiredSkillRefs  []Ref         `json:"required_skill_refs"`
	AllowedSkillRefs   []Ref         `json:"allowed_skill_refs"`
	DefaultSkillRefs   []Ref         `json:"default_skill_refs"`
	ManualSkills       []ManualSkill `json:"manual_skills"`
}

type Customization struct {
	HarnessRefs       []Ref         `json:"harness_refs"`
	ManualHarness     string        `json:"manual_harness"`
	PlatformSkillRefs []Ref         `json:"platform_skill_refs"`
	ProjectSkillRefs  []Ref         `json:"project_skill_refs"`
	ManualSkills      []ManualSkill `json:"manual_skills"`
}

type Delegation struct {
	HarnessSupplement    bool `json:"harness_supplement"`
	SelectApprovedSkills bool `json:"select_approved_skills"`
	UseProjectSkills     bool `json:"use_project_skills"`
	WriteManualSkills    bool `json:"write_manual_skills"`
}

type Attachment struct {
	Path      string `json:"path"`
	SizeBytes int    `json:"size_bytes"`
	SHA256    string `json:"sha256"`
	AssetID   string `json:"asset_id,omitempty"`
}

type Package struct {
	HostType    string       `json:"host_type"`
	Entrypoint  string       `json:"entrypoint"`
	Version     string       `json:"version"`
	SHA256      string       `json:"sha256"`
	Attachments []Attachment `json:"attachments"`
}

type Entry struct {
	Kind          string   `json:"kind"`
	Source        string   `json:"source"`
	Trust         string   `json:"trust"`
	Required      bool     `json:"required"`
	Ref           *Ref     `json:"ref,omitempty"`
	ManualID      string   `json:"manual_id,omitempty"`
	ContentFormat string   `json:"content_format"`
	TextSizeBytes int      `json:"text_size_bytes"`
	TextSHA256    string   `json:"text_sha256"`
	RequiredTools []string `json:"required_tools"`
	TextBody      string   `json:"text_body,omitempty"`
	Package       *Package `json:"package,omitempty"`
}

type Manifest struct {
	ManifestVersion       int     `json:"manifest_version"`
	ResolverVersion       int     `json:"resolver_version"`
	AgentRevision         int64   `json:"agent_revision"`
	AssignmentRevision    int64   `json:"assignment_revision"`
	ManifestSHA256        string  `json:"manifest_sha256"`
	ResolvedTextSizeBytes int     `json:"resolved_text_size_bytes"`
	AttachmentsSizeBytes  int     `json:"attachments_size_bytes"`
	Entries               []Entry `json:"entries"`
}

type PackageRequirement struct {
	Ref           Ref    `json:"ref"`
	HostType      string `json:"host_type"`
	PackageSHA256 string `json:"package_sha256"`
}

type ReadyPackage struct {
	ProjectID string `json:"project_id"`
	PackageRequirement
}

type Capabilities struct {
	ManifestVersions     []int          `json:"manifest_versions"`
	ContentFormats       []string       `json:"content_formats"`
	MaxResolvedTextBytes int            `json:"max_resolved_text_bytes"`
	PackageHosts         []string       `json:"package_hosts,omitempty"`
	ReadyPackages        []ReadyPackage `json:"ready_packages,omitempty"`
	RuntimeCapabilities  []string       `json:"runtime_capabilities,omitempty"`
}

type LoadEvent struct {
	EventID              string `json:"event_id"`
	ManifestSHA256       string `json:"manifest_sha256"`
	PolicySnapshotDigest string `json:"policy_snapshot_digest,omitempty"`
	Status               string `json:"status"`
	ErrorCode            string `json:"error_code,omitempty"`
}

type LoadReceipt struct {
	AttemptID string `json:"attempt_id"`
	LoadEvent
	ReportedAt time.Time `json:"reported_at"`
}

func Digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Hash excludes execution identities and attachment access handles.
func (m Manifest) Hash() string {
	var b strings.Builder
	fmt.Fprintf(&b, "corgi-agent-resource-manifest-v1\n%d\t%d\t%d\t%d\n",
		m.ResolverVersion, m.AgentRevision, m.AssignmentRevision, len(m.Entries))
	for _, e := range m.Entries {
		required := 0
		if e.Required {
			required = 1
		}
		var resourceID, revision, packageSHA string
		if e.Ref != nil {
			resourceID = e.Ref.ResourceID
			revision = fmt.Sprint(e.Ref.Revision)
		}
		if e.Package != nil {
			packageSHA = e.Package.SHA256
		}
		fmt.Fprintf(&b, "%s\t%s\t%s\t%d\t%s\t%s\t%s\t%d\t%s\t%s\t%d",
			e.Kind, e.Source, e.Trust, required, resourceID, revision, e.ManualID,
			e.TextSizeBytes, e.TextSHA256, packageSHA, len(e.RequiredTools))
		for _, tool := range e.RequiredTools {
			b.WriteByte('\t')
			b.WriteString(tool)
		}
		b.WriteByte('\n')
	}
	return Digest([]byte(b.String()))
}

// VerifyText validates the transmitted manifest and its inline content before use.
func (m Manifest) VerifyText() bool {
	if m.ManifestVersion != Version || m.ResolverVersion != Version || len(m.Entries) > MaxEntries {
		return false
	}
	size := 0
	for _, e := range m.Entries {
		if !e.verifyText() {
			return false
		}
		size += e.TextSizeBytes
	}
	return size <= MaxResolveBytes && size == m.ResolvedTextSizeBytes && m.Hash() == m.ManifestSHA256
}

func (e Entry) verifyText() bool {
	return e.ContentFormat == TextFormat && utf8.ValidString(e.TextBody) && !strings.ContainsRune(e.TextBody, 0) &&
		e.TextSizeBytes == len(e.TextBody) && e.TextSizeBytes > 0 && e.TextSizeBytes <= MaxTextBytes &&
		e.TextSHA256 == Digest([]byte(e.TextBody))
}

// Supports checks the per-project requirements of a concrete assignment.
func (c *Capabilities) Supports(project string, m *Manifest) bool {
	if m == nil {
		return true
	}
	if c == nil || !slices.Contains(c.ManifestVersions, m.ManifestVersion) ||
		c.MaxResolvedTextBytes < m.ResolvedTextSizeBytes {
		return false
	}
	for _, e := range m.Entries {
		if !c.supportsEntry(project, e) {
			return false
		}
	}
	return true
}

func (c *Capabilities) supportsEntry(project string, e Entry) bool {
	return slices.Contains(c.ContentFormats, e.ContentFormat) && (e.Package == nil ||
		e.Ref != nil && slices.Contains(c.PackageHosts, e.Package.HostType) &&
			slices.Contains(c.ReadyPackages, ReadyPackage{project, PackageRequirement{*e.Ref, e.Package.HostType, e.Package.SHA256}}))
}

// Metadata returns a copy suitable for administrative task projections.
func (m Manifest) Metadata() Manifest {
	m.Entries = slices.Clone(m.Entries)
	for i := range m.Entries {
		e := &m.Entries[i]
		e.TextBody = ""
		if e.Package != nil {
			pkg := *e.Package
			pkg.Attachments = slices.Clone(pkg.Attachments)
			for j := range pkg.Attachments {
				pkg.Attachments[j].AssetID = ""
			}
			e.Package = &pkg
		}
	}
	return m
}
