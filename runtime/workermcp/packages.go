package workermcp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/whippet/corgi/internal/agentresources"
)

const (
	packageMetadataName = ".corgi-package.json"
	maxPackageMetadata  = 64 << 10
	maxReadyPackages    = 256
)

var packagePathSegment = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$`)

// The deployment configuration pins the same identity that it reports to the
// Gateway. The installation directory and its metadata are deployment-owned.
type packageInstallation struct {
	agentresources.ReadyPackage
	InstallDir string `json:"install_dir"`
}

type packageMetadata struct {
	TextSHA256    string                 `json:"text_sha256"`
	RequiredTools []string               `json:"required_tools"`
	Package       agentresources.Package `json:"package"`
}

type packageEntrypoint struct {
	agentresources.PackageRequirement
	EntrypointPath string `json:"entrypoint_path"`
}

func (cfg config) validPackageInstallations() bool {
	if len(cfg.PackageInstallations) > maxReadyPackages {
		return false
	}
	type projectRef struct {
		workspace, project string
		ref                agentresources.Ref
	}
	seen := make(map[projectRef]bool, len(cfg.PackageInstallations))
	for _, p := range cfg.PackageInstallations {
		key := projectRef{p.WorkspaceID, p.ProjectID, p.Ref}
		if p.WorkspaceID != cfg.Projects[0].WorkspaceID || p.ProjectID != cfg.Projects[0].ProjectID || !validPackageRef(p.Ref) ||
			!identifier.MatchString(p.HostType) || !sha256Digest.MatchString(p.PackageSHA256) ||
			!filepath.IsAbs(p.InstallDir) || strings.ContainsRune(p.InstallDir, 0) || seen[key] {
			return false
		}
		seen[key] = true
	}
	return true
}

func validPackageRef(ref agentresources.Ref) bool {
	return identifier.MatchString(ref.ResourceID) && ref.Revision > 0
}

func validPackagePath(path string) bool {
	if len(path) > 255 {
		return false
	}
	for _, segment := range strings.Split(path, "/") {
		if !packagePathSegment.MatchString(segment) {
			return false
		}
	}
	return true
}

func validPackageDeclaration(pkg agentresources.Package, textSHA string, tools []string) bool {
	if !identifier.MatchString(pkg.HostType) || !identifier.MatchString(pkg.Version) ||
		!validPackagePath(pkg.Entrypoint) || !sha256Digest.MatchString(textSHA) ||
		!sha256Digest.MatchString(pkg.SHA256) || len(pkg.Attachments) == 0 || len(pkg.Attachments) > 16 ||
		tools == nil || len(tools) > 64 {
		return false
	}

	var canonical strings.Builder
	fmt.Fprintf(&canonical, "corgi-agent-resource-package-v1\n%s\t%s\t%s\t%s\ntools\t%d\n",
		pkg.HostType, pkg.Entrypoint, pkg.Version, textSHA, len(tools))
	seenTools := make(map[string]bool, len(tools))
	for _, tool := range tools {
		if !identifier.MatchString(tool) || seenTools[tool] {
			return false
		}
		seenTools[tool] = true
		fmt.Fprintln(&canonical, tool)
	}
	fmt.Fprintf(&canonical, "attachments\t%d\n", len(pkg.Attachments))
	paths := make([]string, 0, len(pkg.Attachments))
	sizes := make(map[string]int, len(pkg.Attachments))
	total, entrypoint := 0, false
	for _, a := range pkg.Attachments {
		if !validPackagePath(a.Path) || !sha256Digest.MatchString(a.SHA256) ||
			a.SizeBytes < 1 || a.SizeBytes > agentresources.MaxAssetBytes {
			return false
		}
		path := strings.ToLower(a.Path)
		if slices.ContainsFunc(paths, func(other string) bool {
			return path == other || strings.HasPrefix(path, other+"/") || strings.HasPrefix(other, path+"/")
		}) {
			return false
		}
		if size, ok := sizes[a.SHA256]; ok && size != a.SizeBytes {
			return false
		}
		paths = append(paths, path)
		sizes[a.SHA256] = a.SizeBytes
		total += a.SizeBytes
		entrypoint = entrypoint || a.Path == pkg.Entrypoint
		fmt.Fprintf(&canonical, "%s\t%d\t%s\n", a.Path, a.SizeBytes, a.SHA256)
	}
	return entrypoint && total <= agentresources.MaxPackageBytes && pkg.SHA256 == digest([]byte(canonical.String()))
}

// Deployment keeps the installation immutable and readable by the host.
// Verify it at check-in and again before handing off an assignment.
func (p packageInstallation) verifiedEntrypoint(ctx context.Context) (string, bool) {
	if ctx.Err() != nil {
		return "", false
	}
	dir := filepath.Clean(p.InstallDir)
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return "", false
	}
	// Resolve deployment path aliases such as /tmp on macOS. The package
	// directory itself and files beneath it must be direct filesystem entries.
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return "", false
	}
	resolvedInfo, err := os.Stat(dir)
	if err != nil || !os.SameFile(info, resolvedInfo) {
		return "", false
	}
	f, ok := openInstalledFile(dir, packageMetadataName)
	if !ok {
		return "", false
	}
	body, err := io.ReadAll(io.LimitReader(f, maxPackageMetadata+1))
	f.Close()
	if err != nil || len(body) > maxPackageMetadata {
		return "", false
	}
	var m packageMetadata
	d := json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if d.Decode(&m) != nil || d.Decode(new(any)) != io.EOF ||
		m.Package.HostType != p.HostType || m.Package.SHA256 != p.PackageSHA256 ||
		!validPackageDeclaration(m.Package, m.TextSHA256, m.RequiredTools) {
		return "", false
	}
	for _, a := range m.Package.Attachments {
		if ctx.Err() != nil || a.AssetID != "" {
			return "", false
		}
		f, ok := openInstalledFile(dir, a.Path)
		if !ok {
			return "", false
		}
		matches, err := matchesAttachment(f, a)
		f.Close()
		if err != nil || !matches {
			return "", false
		}
	}
	return filepath.Join(dir, filepath.FromSlash(m.Package.Entrypoint)), true
}

func openInstalledFile(dir, name string) (*os.File, bool) {
	path := filepath.Join(dir, filepath.FromSlash(name))
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || resolved != path {
		return nil, false
	}
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() {
		return nil, false
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, false
	}
	info, err := f.Stat()
	if err == nil && info.Mode().IsRegular() && os.SameFile(before, info) {
		if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Nlink == 1 {
			return f, true
		}
	}
	f.Close()
	return nil, false
}

func matchesAttachment(r io.Reader, a agentresources.Attachment) (bool, error) {
	hash := sha256.New()
	size, err := io.Copy(hash, io.LimitReader(r, int64(a.SizeBytes)+1))
	return size == int64(a.SizeBytes) && hex.EncodeToString(hash.Sum(nil)) == a.SHA256, err
}

func (b *bridge) loadPackages(ctx context.Context, a assignment) ([]packageEntrypoint, string, fault) {
	var entrypoints []packageEntrypoint
	for _, entry := range a.resourceEntries() {
		pkg := entry.Package
		if pkg == nil {
			continue
		}
		requirement := agentresources.PackageRequirement{Ref: *entry.Ref, HostType: pkg.HostType, PackageSHA256: pkg.SHA256}
		i := slices.IndexFunc(b.cfg.PackageInstallations, func(p packageInstallation) bool {
			return p.WorkspaceID == a.WorkspaceID && p.ProjectID == a.ProjectID && p.PackageRequirement == requirement
		})
		if i < 0 {
			return nil, "package_not_ready", ""
		}
		for _, attachment := range pkg.Attachments {
			switch code := b.gateway.verifyAttachment(ctx, a.Lease, attachment); code {
			case "":
			case gatewayUnavailable, staleLease, resourcePolicyEmergency:
				return nil, "", code
			case resourceDigestMismatch:
				return nil, "digest_mismatch", ""
			default:
				return nil, "asset_unavailable", ""
			}
		}
		path, ok := b.cfg.PackageInstallations[i].verifiedEntrypoint(ctx)
		if ctx.Err() != nil {
			return nil, "", gatewayUnavailable
		}
		if !ok {
			return nil, "package_not_ready", ""
		}
		entrypoints = append(entrypoints, packageEntrypoint{requirement, path})
	}
	return entrypoints, "", ""
}
