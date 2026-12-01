package contracts

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

const agentResourceFixtureDir = "fixtures/agent-resources-v1/"

func readAgentResourceJSON(t *testing.T, path string, out any) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, out); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

func TestAgentResourceOpenAPIReferences(t *testing.T) {
	var current, staged map[string]any
	readAgentResourceJSON(t, "openapi-v1.json", &current)
	readAgentResourceJSON(t, "openapi-agent-resources-v1.json", &staged)
	documents := map[string]map[string]any{"": staged, "openapi-v1.json": current}
	var visit func(any)
	visit = func(value any) {
		switch value := value.(type) {
		case map[string]any:
			if ref, ok := value["$ref"].(string); ok {
				file, pointer, found := strings.Cut(ref, "#/")
				target, known := documents[file]
				if !found || !known || !agentResourcePointerExists(target, pointer) {
					t.Errorf("unresolved OpenAPI reference %q", ref)
				}
			}
			for _, child := range value {
				visit(child)
			}
		case []any:
			for _, child := range value {
				visit(child)
			}
		}
	}
	visit(staged)
}

func agentResourcePointerExists(document map[string]any, pointer string) bool {
	var target any = document
	for _, part := range strings.Split(pointer, "/") {
		object, ok := target.(map[string]any)
		if !ok {
			return false
		}
		part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
		target, ok = object[part]
		if !ok {
			return false
		}
	}
	return true
}

type agentResourceFixtureAttachment struct {
	Path   string `json:"path"`
	Bytes  int    `json:"size_bytes"`
	SHA256 string `json:"sha256"`
}

type agentResourceFixturePackage struct {
	HostType    string                           `json:"host_type"`
	Entrypoint  string                           `json:"entrypoint"`
	Version     string                           `json:"version"`
	SHA256      string                           `json:"sha256"`
	Attachments []agentResourceFixtureAttachment `json:"attachments"`
}

type agentResourceFixtureManifest struct {
	SHA256             string `json:"manifest_sha256"`
	ResolverVersion    int    `json:"resolver_version"`
	AgentRevision      int    `json:"agent_revision"`
	AssignmentRevision int    `json:"assignment_revision"`
	TextBytes          int    `json:"resolved_text_size_bytes"`
	AttachmentBytes    int    `json:"attachments_size_bytes"`
	Entries            []struct {
		Kind     string `json:"kind"`
		Source   string `json:"source"`
		Trust    string `json:"trust"`
		Required bool   `json:"required"`
		Ref      struct {
			ResourceID string `json:"resource_id"`
			Revision   int    `json:"revision"`
		} `json:"ref"`
		ManualID      string                       `json:"manual_id"`
		TextBody      string                       `json:"text_body"`
		TextSHA256    string                       `json:"text_sha256"`
		TextBytes     int                          `json:"text_size_bytes"`
		RequiredTools []string                     `json:"required_tools"`
		Package       *agentResourceFixturePackage `json:"package"`
	} `json:"entries"`
}

func agentResourceFixtureDigest(body string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(body)))
}

func verifyAgentResourceManifest(t *testing.T, manifest agentResourceFixtureManifest) {
	t.Helper()
	var wire strings.Builder
	fmt.Fprintf(&wire, "corgi-agent-resource-manifest-v1\n%d\t%d\t%d\t%d\n", manifest.ResolverVersion,
		manifest.AgentRevision, manifest.AssignmentRevision, len(manifest.Entries))
	var textBytes, attachmentBytes int
	for _, entry := range manifest.Entries {
		if len(entry.TextBody) != entry.TextBytes || agentResourceFixtureDigest(entry.TextBody) != entry.TextSHA256 {
			t.Fatalf("invalid UTF-8 byte count or digest for %s", entry.Source)
		}
		textBytes += entry.TextBytes
		required, revision, packageSHA256 := "0", "", ""
		if entry.Required {
			required = "1"
		}
		if entry.Ref.ResourceID != "" {
			revision = strconv.Itoa(entry.Ref.Revision)
		}
		if entry.Package != nil {
			p := entry.Package
			var encoded strings.Builder
			fmt.Fprintf(&encoded, "corgi-agent-resource-package-v1\n%s\t%s\t%s\t%s\ntools\t%d\n",
				p.HostType, p.Entrypoint, p.Version, entry.TextSHA256, len(entry.RequiredTools))
			for _, tool := range entry.RequiredTools {
				fmt.Fprintln(&encoded, tool)
			}
			fmt.Fprintf(&encoded, "attachments\t%d\n", len(p.Attachments))
			for _, attachment := range p.Attachments {
				fmt.Fprintf(&encoded, "%s\t%d\t%s\n", attachment.Path, attachment.Bytes, attachment.SHA256)
				attachmentBytes += attachment.Bytes
			}
			packageSHA256 = agentResourceFixtureDigest(encoded.String())
			if packageSHA256 != p.SHA256 {
				t.Fatalf("package SHA-256 = %s, want %s", packageSHA256, p.SHA256)
			}
		}
		fmt.Fprintf(&wire, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%d\t%s\t%s\t%d", entry.Kind, entry.Source, entry.Trust,
			required, entry.Ref.ResourceID, revision, entry.ManualID, entry.TextBytes, entry.TextSHA256, packageSHA256, len(entry.RequiredTools))
		for _, tool := range entry.RequiredTools {
			fmt.Fprintf(&wire, "\t%s", tool)
		}
		wire.WriteByte('\n')
	}
	if digest := agentResourceFixtureDigest(wire.String()); digest != manifest.SHA256 {
		t.Errorf("manifest SHA-256 = %s, want %s", digest, manifest.SHA256)
	}
	if textBytes != manifest.TextBytes || attachmentBytes != manifest.AttachmentBytes {
		t.Errorf("manifest byte totals = (%d, %d), want (%d, %d)", textBytes, attachmentBytes, manifest.TextBytes, manifest.AttachmentBytes)
	}
}

func TestAgentResourceManifestFixtures(t *testing.T) {
	type claim struct {
		Assignment struct {
			Manifest agentResourceFixtureManifest `json:"agent_resources"`
		} `json:"assignment"`
	}
	var dispatch struct {
		Preview struct {
			Resolution agentResourceFixtureManifest `json:"resolution"`
		} `json:"preview"`
		HTTPClaim     claim `json:"http_claim"`
		MCPClaim      claim `json:"mcp_claim"`
		LoadedReceipt struct {
			SHA256 string `json:"manifest_sha256"`
		} `json:"loaded_receipt"`
	}
	readAgentResourceJSON(t, agentResourceFixtureDir+"dispatch.json", &dispatch)
	manifest := dispatch.Preview.Resolution
	verifyAgentResourceManifest(t, manifest)
	if !reflect.DeepEqual(manifest, dispatch.HTTPClaim.Assignment.Manifest) ||
		!reflect.DeepEqual(manifest, dispatch.MCPClaim.Assignment.Manifest) || manifest.SHA256 != dispatch.LoadedReceipt.SHA256 {
		t.Error("preview, HTTP, MCP and the loaded receipt must refer to the same manifest")
	}

	var packaged struct {
		Manifest agentResourceFixtureManifest `json:"manifest"`
		Upload   struct {
			Body   string `json:"body_utf8"`
			SHA256 string `json:"sha256"`
		} `json:"upload"`
	}
	readAgentResourceJSON(t, agentResourceFixtureDir+"package.json", &packaged)
	verifyAgentResourceManifest(t, packaged.Manifest)
	asset := packaged.Manifest.Entries[0].Package.Attachments[0]
	if len(packaged.Upload.Body) != asset.Bytes || packaged.Upload.SHA256 != asset.SHA256 ||
		agentResourceFixtureDigest(packaged.Upload.Body) != asset.SHA256 {
		t.Error("upload bytes, size and digest must refer to the same attachment")
	}
}

func TestAgentResourceByteLimitFixtures(t *testing.T) {
	var cases map[string][]struct {
		Repeat          string `json:"repeat"`
		Count           int    `json:"count"`
		Suffix          string `json:"suffix"`
		TextSizes       []int  `json:"text_sizes_bytes"`
		AttachmentSizes []int  `json:"attachment_sizes_bytes"`
		Bytes           int    `json:"size_bytes"`
		SHA256          string `json:"sha256"`
		ExpectedStatus  int    `json:"expected_status"`
		ExpectedError   struct {
			Status int `json:"http_status"`
			Body   struct {
				Error struct {
					Code   string `json:"code"`
					Limit  int    `json:"limit_bytes"`
					Actual int    `json:"actual_bytes"`
				} `json:"error"`
			} `json:"body"`
		} `json:"expected_error"`
	}
	readAgentResourceJSON(t, agentResourceFixtureDir+"limits.json", &cases)
	limits := map[string]int{"text_body": 32768, "resolved_text": 131072, "single_attachment": 8388608,
		"package_attachments": 33554432, "resolved_attachments": 67108864}
	for name, limit := range limits {
		if len(cases[name]) != 2 {
			t.Fatalf("%s: expected the boundary and boundary + 1 fixtures", name)
		}
		for offset, c := range cases[name] {
			body := strings.Repeat(c.Repeat, c.Count) + c.Suffix
			size := len(body)
			for _, bytes := range append(c.TextSizes, c.AttachmentSizes...) {
				size += bytes
			}
			if size != c.Bytes || size != limit+offset {
				t.Errorf("%s: size = %d, want %d", name, size, limit+offset)
			}
			if c.SHA256 != "" && agentResourceFixtureDigest(body) != c.SHA256 {
				t.Errorf("%s: boundary text digest differs", name)
			}
			if offset == 0 && (c.ExpectedStatus < 200 || c.ExpectedStatus >= 300) {
				t.Errorf("%s: boundary must succeed", name)
			}
			wireError := c.ExpectedError.Body.Error
			if offset == 1 && (c.ExpectedError.Status != 413 || wireError.Code != "resource_content_too_large" ||
				wireError.Limit != limit || wireError.Actual != size) {
				t.Errorf("%s: incorrect over-limit error fixture", name)
			}
		}
	}
}
