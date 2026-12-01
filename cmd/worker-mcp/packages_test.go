package main

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/whippet/corgi/internal/agentresources"
)

func TestPackageClaimVerifiesInstallationAndLeaseDownload(t *testing.T) {
	// The B4 contract fixture pins these digests independently of the adapter.
	const assetBody = "# QA format\n"
	const offer = `{"agent_resource_capabilities":{"manifest_versions":[1],"content_formats":["text/plain"],"max_resolved_text_bytes":131072,"package_hosts":["codex","other-host"]}}`
	tests := []struct {
		name, assetBody, loadError string
		fault                      fault
		downloads                  int
	}{
		{name: "verified", assetBody: assetBody, downloads: 1},
		{name: "attachment digest mismatch", assetBody: "# QA formaT\n", loadError: "digest_mismatch", fault: resourceDigestMismatch, downloads: 1},
		{name: "package declaration mismatch", assetBody: assetBody, loadError: "digest_mismatch", fault: resourceDigestMismatch},
		{name: "installation changed", assetBody: assetBody, loadError: "package_not_ready", fault: invalidState, downloads: 1},
		{name: "B3 Gateway", assetBody: assetBody},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := deliveryManifest("依宿主安裝的 QA 流程執行。\n")
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			entry := &m.Entries[0]
			entry.Kind = "skill"
			entry.RequiredTools = []string{"notes.read"}
			pkg := agentresources.Package{
				HostType: "codex", Entrypoint: "SKILL.md", Version: "1.0.0",
				SHA256: "c8a335948bf2cc16d5c82923619fa39e7b282b7106cd93e316a9eadc529775a7",
				Attachments: []agentresources.Attachment{{
					Path: "SKILL.md", SizeBytes: len(assetBody),
					SHA256: "8a6d073abee3d8621a36a771591e2382b4cff699949e9f2893c9f3c66829db47",
				}},
			}
			metadata := packageMetadata{entry.TextSHA256, entry.RequiredTools, pkg}
			path := filepath.Join(dir, pkg.Entrypoint)
			if err := os.WriteFile(path, []byte(assetBody), 0600); err != nil {
				t.Fatal(err)
			}
			writePackageFixtureJSON(t, filepath.Join(dir, packageMetadataName), metadata)
			pkg.Attachments[0].AssetID = "asset-attempt-package-1"
			if tt.name == "package declaration mismatch" {
				pkg.Version = "2.0.0"
			}
			entry.Package = &pkg
			m.AttachmentsSizeBytes = len(assetBody)
			m.ManifestSHA256 = m.Hash()

			resources := &fixtureResources{manifest: &m, attachmentBody: tt.assetBody, rejectPackages: tt.name == "B3 Gateway"}
			if resources.rejectPackages {
				resources.manifest = nil
			}
			f := &fixture{t: t, queued: true, resources: resources}
			cfg := testConfig(t, f, false)
			approved := agentresources.ReadyPackage{ProjectID: "project-test", PackageRequirement: agentresources.PackageRequirement{
				Ref: *entry.Ref, HostType: pkg.HostType, PackageSHA256: pkg.SHA256,
			}}
			wrongDigest := approved
			wrongDigest.Ref.Revision++
			wrongDigest.PackageSHA256 = strings.Repeat("0", 64)
			cfg.PackageInstallations = []packageInstallation{{approved, dir}, {wrongDigest, dir}}
			nodeConfig := filepath.Join(t.TempDir(), "node.json")
			writePackageFixtureJSON(t, nodeConfig, cfg)
			cfg, ok := loadConfig(nodeConfig, func(key string) string { return key })
			if !ok {
				t.Fatal("could not load package installation config")
			}
			cfg.gatewayHTTP.Transport, cfg.domainHTTP.Transport = f, f
			c := newTestSession(t, cfg)
			wantCaps := map[string]any{
				"manifest_versions": []any{float64(1)}, "content_formats": []any{"text/plain"},
				"max_resolved_text_bytes": float64(agentresources.MaxResolveBytes),
			}
			if !resources.rejectPackages {
				wantCaps["package_hosts"] = []any{"codex"}
			}
			c.call(checkInName, offer).wantValue(t, "agent_resource_capabilities", wantCaps)
			if tt.name == "installation changed" {
				if err := os.Link(path, filepath.Join(dir, "another-link")); err != nil {
					t.Fatal(err)
				}
			}

			reply := c.call(claimName, `{}`)
			switch {
			case tt.fault != "":
				reply.wantCode(t, tt.fault)
				c.call(statusName, statusArgs).wantCode(t, notFound)
			case resources.rejectPackages:
				a := reply.wantValue(t, "status", "assigned")["assignment"].(map[string]any)
				if a["package_entrypoints"] != nil || a["agent_resources"] != nil {
					t.Fatalf("legacy assignment changed: %v", a)
				}
				c.call(finishName, finishSuccess).wantValue(t, "status", "succeeded")
			default:
				a := reply.wantValue(t, "status", "assigned")["assignment"].(map[string]any)
				want := []any{map[string]any{
					"ref":       map[string]any{"resource_id": entry.Ref.ResourceID, "revision": float64(entry.Ref.Revision)},
					"host_type": pkg.HostType, "package_sha256": pkg.SHA256, "entrypoint_path": path,
				}}
				if !reflect.DeepEqual(a["package_entrypoints"], want) {
					t.Fatalf("package handoff: %v", a["package_entrypoints"])
				}
				replay := c.call(claimName, `{}`).wantValue(t, "status", "assigned")["assignment"].(map[string]any)
				if !reflect.DeepEqual(replay["package_entrypoints"], want) {
					t.Fatal("claim replay changed package handoff")
				}
				wire := string(reply.Result["structuredContent"])
				for _, private := range []string{"GATEWAY_NODE_TOKEN", "CALLBACK_TOKEN", "lease_version", "gateway.test"} {
					if strings.Contains(wire, private) {
						t.Fatalf("claim exposed %s", private)
					}
				}
				c.call(callToolName, callArguments).wantCode(t, invalidState)
				c.call(resourcesLoadedName, loadedArgs(m.ManifestSHA256)).wantValue(t, "status", "loaded")
				c.call(finishName, finishSuccess).wantValue(t, "status", "succeeded")
			}

			f.mu.Lock()
			defer f.mu.Unlock()
			if resources.downloads != tt.downloads {
				t.Fatalf("downloaded %d attachments, want %d", resources.downloads, tt.downloads)
			}
			if resources.rejectPackages {
				if resources.offers != 2 || len(resources.accepted.ReadyPackages) != 0 {
					t.Fatal("did not fall back to text capabilities")
				}
				return
			}
			if !reflect.DeepEqual(resources.accepted.ReadyPackages, []agentresources.ReadyPackage{approved}) {
				t.Fatalf("Gateway readiness: %+v", resources.accepted)
			}
			if tt.loadError != "" && (resources.receipt == nil || resources.receipt.Status != "failed" ||
				resources.receipt.ErrorCode != tt.loadError || f.final != "failed" || f.finishCalls != 1 || f.grants != 0) {
				t.Fatal("unverified package was not reported and reclaimed")
			}
		})
	}
}

func writePackageFixtureJSON(t *testing.T, path string, value any) {
	t.Helper()
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) downloadPackageAttachment(r *http.Request) (*http.Response, error) {
	if f.resources == nil || !f.assigned || r.Method != http.MethodGet || r.URL.RawQuery != "lease_version=41" ||
		r.Header.Get("Range") != "" || r.Header.Get("Accept-Encoding") != "identity" {
		f.t.Error("incorrect lease-scoped attachment request")
		return backendError(409, staleLease), nil
	}
	f.resources.downloads++
	data := f.resources.attachmentBody
	return &http.Response{
		StatusCode: http.StatusOK, ContentLength: int64(len(data)), Body: io.NopCloser(strings.NewReader(data)),
		Header: http.Header{"Content-Type": {"application/octet-stream"}},
	}, nil
}
