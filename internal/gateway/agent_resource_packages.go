package gateway

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/whippet/corgi/internal/agentresources"
)

const agentResourcePackageAttachments = 16

var (
	agentResourcePackagePathSegment = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$`)
	agentResourcePackageDigest      = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func decodeAgentResourcePackage(raw json.RawMessage) (*agentresources.Package, error) {
	if raw == nil {
		return nil, nil
	}
	// The settings input has no delivery-only asset_id field.
	var input *struct {
		agentresources.Package
		Attachments []struct {
			Path      string `json:"path"`
			SizeBytes int    `json:"size_bytes"`
			SHA256    string `json:"sha256"`
		} `json:"attachments"`
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&input); err != nil || input == nil {
		return nil, invalid("Invalid agent resource package")
	}
	pkg := input.Package
	for _, attachment := range input.Attachments {
		pkg.Attachments = append(pkg.Attachments, agentresources.Attachment{
			Path: attachment.Path, SizeBytes: attachment.SizeBytes, SHA256: attachment.SHA256,
		})
	}
	return &pkg, nil
}

func validAgentResourcePackagePath(path string) bool {
	if len(path) > 255 {
		return false
	}
	for _, segment := range strings.Split(path, "/") {
		if !agentResourcePackagePathSegment.MatchString(segment) {
			return false
		}
	}
	return true
}

func agentResourcePackageHash(pkg agentresources.Package, textSHA256 string, tools []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "corgi-agent-resource-package-v1\n%s\t%s\t%s\t%s\ntools\t%d\n",
		pkg.HostType, pkg.Entrypoint, pkg.Version, textSHA256, len(tools))
	for _, tool := range tools {
		b.WriteString(tool)
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, "attachments\t%d\n", len(pkg.Attachments))
	for _, attachment := range pkg.Attachments {
		fmt.Fprintf(&b, "%s\t%d\t%s\n", attachment.Path, attachment.SizeBytes, attachment.SHA256)
	}
	return agentresources.Digest([]byte(b.String()))
}

func validateAgentResourcePackage(kind string, pkg *agentresources.Package, textSHA256 string, tools []string) error {
	if pkg == nil {
		return nil
	}
	const field = "/settings/package"
	switch {
	case kind != "skill":
		return invalidAgentResourceField(field, "Only Skill resources may declare packages")
	case !validID(pkg.HostType):
		return invalidAgentResourceField(field+"/host_type", "Invalid package host_type")
	case !validAgentResourcePackagePath(pkg.Entrypoint):
		return invalidAgentResourceField(field+"/entrypoint", "Invalid package entrypoint path")
	case !validID(pkg.Version):
		return invalidAgentResourceField(field+"/version", "Invalid package version")
	case !agentResourcePackageDigest.MatchString(pkg.SHA256):
		return invalidAgentResourceField(field+"/sha256", "Expected a lowercase SHA-256 digest")
	case len(pkg.Attachments) == 0 || len(pkg.Attachments) > agentResourcePackageAttachments:
		return invalidAgentResourceField(field+"/attachments", "Expected 1 to 16 package attachments")
	}
	paths := make([]string, 0, len(pkg.Attachments))
	sizes := make(map[string]int, len(pkg.Attachments))
	var total int
	var entrypoint bool
	for i, attachment := range pkg.Attachments {
		item := fmt.Sprintf("%s/attachments/%d", field, i)
		if !validAgentResourcePackagePath(attachment.Path) {
			return invalidAgentResourceField(item+"/path", "Invalid attachment path")
		}
		path := strings.ToLower(attachment.Path)
		if slices.ContainsFunc(paths, func(other string) bool {
			return path == other || strings.HasPrefix(path, other+"/") || strings.HasPrefix(other, path+"/")
		}) {
			return invalidAgentResourceField(item+"/path", "Attachment paths collide")
		}
		if attachment.SizeBytes < 1 {
			return invalidAgentResourceField(item+"/size_bytes", "Expected a positive attachment size")
		}
		if attachment.SizeBytes > agentresources.MaxAssetBytes {
			return agentResourceContentTooLarge(item+"/size_bytes", agentresources.MaxAssetBytes, attachment.SizeBytes)
		}
		total += attachment.SizeBytes
		if total > agentresources.MaxPackageBytes {
			return agentResourceContentTooLarge(item+"/size_bytes", agentresources.MaxPackageBytes, total)
		}
		if !agentResourcePackageDigest.MatchString(attachment.SHA256) {
			return invalidAgentResourceField(item+"/sha256", "Expected a lowercase SHA-256 digest")
		}
		if size, exists := sizes[attachment.SHA256]; exists && size != attachment.SizeBytes {
			return invalidAgentResourceField(item+"/size_bytes", "Attachments with the same digest must declare the same size")
		}
		if attachment.AssetID != "" {
			return invalidAgentResourceField(item+"/asset_id", "Asset IDs are assigned to a lease by the Gateway")
		}
		paths = append(paths, path)
		sizes[attachment.SHA256] = attachment.SizeBytes
		entrypoint = entrypoint || attachment.Path == pkg.Entrypoint
	}
	if !entrypoint {
		return invalidAgentResourceField(field+"/entrypoint", "Entrypoint must exactly match an attachment path")
	}
	if pkg.SHA256 != agentResourcePackageHash(*pkg, textSHA256, tools) {
		return invalidAgentResourceField(field+"/sha256", "Package digest differs from the package settings")
	}
	return nil
}

// populateAgentResourcePackageMetadata accounts for attachments in the resolved,
// de-duplicated entry order. The resolver sets Entry.Package from the fixed
// version's settings and calls this before hashing the manifest.
func populateAgentResourcePackageMetadata(m *agentresources.Manifest) error {
	var count, total int
	for i, entry := range m.Entries {
		if entry.Package == nil {
			continue
		}
		for j, attachment := range entry.Package.Attachments {
			count++
			if count > agentresources.MaxAttachments {
				field := fmt.Sprintf("/entries/%d/package/attachments/%d", i, j)
				return invalidAgentResourceField(field, "The manifest exceeds the attachment count limit")
			}
			total += attachment.SizeBytes
			if total > agentresources.MaxResolveAssetsBytes {
				field := fmt.Sprintf("/entries/%d/package/attachments/%d/size_bytes", i, j)
				return agentResourceContentTooLarge(field, agentresources.MaxResolveAssetsBytes, total)
			}
		}
	}
	m.AttachmentsSizeBytes = total
	return nil
}
