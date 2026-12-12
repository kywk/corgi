package contracts

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"slices"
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
	var current map[string]any
	readAgentResourceJSON(t, "openapi-v1.json", &current)
	documents := map[string]map[string]any{"": current, "openapi-v1.json": current}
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
	visit(current)
}

func TestAgentResourceDomainInstructionsDelegationContract(t *testing.T) {
	type assignmentSchema struct {
		Required             []string
		Properties           map[string]json.RawMessage
		OneOf                []assignmentSchema
		AdditionalProperties json.RawMessage
	}
	var document struct {
		Components struct {
			Schemas map[string]assignmentSchema
		}
	}
	readAgentResourceJSON(t, "openapi-v1.json", &document)
	schemas := document.Components.Schemas
	delegation := schemas["AgentResourceDelegation"]
	const field = "write_domain_instructions"
	var flag struct {
		Type    string `json:"type"`
		Default *bool  `json:"default"`
	}
	if err := json.Unmarshal(delegation.Properties[field], &flag); err != nil {
		t.Fatalf("invalid schema for %s: %v", field, err)
	}
	if !slices.Contains(delegation.Required, field) || flag.Type != "boolean" || flag.Default == nil || *flag.Default {
		t.Fatalf("%s must be explicit in the delegation object and default to false: %+v", field, flag)
	}
	const put = "PutWorkspaceAgentRequest"
	branches := schemas[put].OneOf
	if len(branches) != 2 {
		t.Fatal("expected managed and remote assignment branches")
	}
	managed, remote := branches[0], branches[1]
	if slices.Contains(managed.Required, "remote_revision") {
		managed, remote = remote, managed
	}
	if !slices.Contains(managed.Required, "allow_project_customization") {
		t.Fatal("managed assignment must specify customization policy")
	}
	if !slices.Equal(remote.Required, []string{"remote_revision"}) || len(remote.Properties) != 1 || remote.Properties["remote_revision"] == nil || string(remote.AdditionalProperties) != "false" {
		t.Error("remote assignment must accept only remote_revision")
	}
	for _, name := range []string{put, "WorkspaceAgentAssignment", "AssignmentReleaseSettingsInput",
		"AssignmentReleaseSettings", "AgentResourcePreviewAssignmentSettings"} {
		var property struct {
			Ref string `json:"$ref"`
		}
		schema := schemas[name]
		if name == put {
			schema = managed
		}
		if err := json.Unmarshal(schema.Properties["agent_resource_delegation"], &property); err != nil ||
			property.Ref != "#/components/schemas/AgentResourceDelegation" {
			t.Errorf("%s does not reference AgentResourceDelegation: %q (%v)", name, property.Ref, err)
		}
	}
}

func agentResourcePointerExists(document map[string]any, pointer string) bool {
	var target any = document
	for _, part := range strings.Split(pointer, "/") {
		part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
		switch value := target.(type) {
		case map[string]any:
			var ok bool
			target, ok = value[part]
			if !ok {
				return false
			}
		case []any:
			index, err := strconv.Atoi(part)
			if err != nil || index < 0 || index >= len(value) || strconv.Itoa(index) != part {
				return false
			}
			target = value[index]
		default:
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

func agentResourceFixtureDigest(body string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(body)))
}

func TestAgentResourcePackageFixture(t *testing.T) {
	var packaged struct {
		Manifest json.RawMessage `json:"manifest"`
		Ready    json.RawMessage `json:"ready_package"`
		Upload   struct {
			Body   string `json:"body_utf8"`
			SHA256 string `json:"sha256"`
		} `json:"upload"`
	}
	readAgentResourceJSON(t, agentResourceFixtureDir+"package.json", &packaged)
	var spec policyOpenAPI
	readAgentResourceJSON(t, "openapi-v1.json", &spec)
	spec.schemaFields(t, spec.Components.Schemas["AgentResourceReadyPackage"], packaged.Ready)
	spec.schemaFields(t, spec.Components.Schemas["AgentResourcePolicyManifestV2"], packaged.Manifest)
	if got, want := policyProjectionDigest(t, packaged.Manifest, "manifest"); got != want {
		t.Fatalf("manifest digest = %s, want %s", got, want)
	}
	var manifest struct {
		Layers []struct {
			Entries []struct {
				Text    string                      `json:"text_body"`
				TextSHA string                      `json:"text_sha256"`
				Tools   []string                    `json:"required_tools"`
				Package agentResourceFixturePackage `json:"package"`
			}
		} `json:"instruction_layers"`
	}
	if err := json.Unmarshal(packaged.Manifest, &manifest); err != nil {
		t.Fatal(err)
	}
	entry := manifest.Layers[1].Entries[0]
	pkg := entry.Package
	var encoded strings.Builder
	fmt.Fprintf(&encoded, "corgi-agent-resource-package-v1\n%s\t%s\t%s\t%s\ntools\t%d\n",
		pkg.HostType, pkg.Entrypoint, pkg.Version, entry.TextSHA, len(entry.Tools))
	for _, tool := range entry.Tools {
		fmt.Fprintln(&encoded, tool)
	}
	fmt.Fprintf(&encoded, "attachments\t%d\n", len(pkg.Attachments))
	for _, attachment := range pkg.Attachments {
		fmt.Fprintf(&encoded, "%s\t%d\t%s\n", attachment.Path, attachment.Bytes, attachment.SHA256)
	}
	if agentResourceFixtureDigest(entry.Text) != entry.TextSHA || agentResourceFixtureDigest(encoded.String()) != pkg.SHA256 {
		t.Fatal("package metadata does not match the declared digest")
	}
	asset := pkg.Attachments[0]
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
