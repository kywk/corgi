package contracts

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

func decodePolicyObject(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	var value map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		t.Fatal(err)
	}
	return value
}

func policyProjectionDigest(t *testing.T, raw json.RawMessage, kind string) (string, string) {
	t.Helper()
	value := decodePolicyObject(t, raw)
	projection := value
	field := "manifest_sha256"
	if kind == "snapshot" {
		projection = value["resolution"].(map[string]any)
		field = "policy_snapshot_digest"
	}
	want := value[field].(string)
	delete(value, field)
	for _, layer := range projection["instruction_layers"].([]any) {
		for _, entry := range layer.(map[string]any)["entries"].([]any) {
			fields := entry.(map[string]any)
			delete(fields, "text_body")
			delete(fields, "name")
			if pack, ok := fields["package"].(map[string]any); ok {
				fields["package_sha256"] = pack["sha256"]
				delete(fields, "package")
			}
		}
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return agentResourceFixtureDigest("corgi-agent-resource-policy-" + kind + "-v2\n" + string(encoded)), want
}

type fixturePolicyClaim struct {
	Assignment struct {
		TaskID    string          `json:"task_id"`
		AttemptID string          `json:"attempt_id"`
		Lease     int             `json:"lease_version"`
		Manifest  json.RawMessage `json:"agent_resources"`
		Tools     json.RawMessage `json:"tools"`
	} `json:"assignment"`
}

func TestAgentResourcePolicyRuntimeManifest(t *testing.T) {
	var fixture struct {
		Preview  json.RawMessage
		HTTP     fixturePolicyClaim `json:"http_claim"`
		MCP      fixturePolicyClaim `json:"mcp_claim"`
		Loaded   json.RawMessage    `json:"loaded_receipt"`
		HTTPLoad json.RawMessage    `json:"http_loaded_request"`
		MCPLoad  json.RawMessage    `json:"mcp_loaded_arguments"`
		MCPReady struct {
			Arguments, StructuredContent json.RawMessage
		} `json:"mcp_check_in"`
		HostProof policyWireCase `json:"host_proof_rejection"`
	}
	readAgentResourceJSON(t, policyFixtureDir+"runtime.json", &fixture)
	checkPolicyMetadata(t, fixture.Preview)
	var preview struct {
		Snapshot json.RawMessage `json:"policy_resolution"`
	}
	if err := json.Unmarshal(fixture.Preview, &preview); err != nil {
		t.Fatal(err)
	}
	snapshotDigest, declared := policyProjectionDigest(t, preview.Snapshot, "snapshot")
	if snapshotDigest != declared {
		t.Errorf("snapshot digest = %s, want %s", snapshotDigest, declared)
	}
	httpPayload := fixture.HTTP.Assignment.Manifest
	httpManifest := decodePolicyObject(t, httpPayload)
	mcpManifest := decodePolicyObject(t, fixture.MCP.Assignment.Manifest)
	if !reflect.DeepEqual(httpManifest, mcpManifest) {
		t.Error("Worker MCP must receive the HTTP assignment's exact manifest")
	}
	manifestDigest, declared := policyProjectionDigest(t, httpPayload, "manifest")
	if manifestDigest != declared || httpManifest["policy_snapshot_digest"] != snapshotDigest {
		t.Errorf("manifest digest or snapshot binding differs: %s, want %s", manifestDigest, declared)
	}
	for _, receipt := range []json.RawMessage{fixture.Loaded, fixture.HTTPLoad, fixture.MCPLoad} {
		loaded := decodePolicyObject(t, receipt)
		if loaded["policy_snapshot_digest"] != snapshotDigest || loaded["manifest_sha256"] != manifestDigest {
			t.Error("loaded wire payload must bind both digests")
		}
	}
	if fixture.MCP.Assignment.Lease != 0 {
		t.Error("MCP host must not receive the private lease version")
	}
	var httpTools []any
	var mcpTools []struct {
		ID string `json:"tool_id"`
	}
	if err := json.Unmarshal(fixture.HTTP.Assignment.Tools, &httpTools); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(fixture.MCP.Assignment.Tools, &mcpTools); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(httpTools, httpManifest["tool_allowlist"]) {
		t.Error("HTTP tools must match the effective allowlist")
	}
	for _, tool := range mcpTools {
		if !slices.Contains(httpTools, any(tool.ID)) {
			t.Errorf("MCP exposes tool %q outside the allowlist", tool.ID)
		}
	}

	var manifest struct {
		TextSize int `json:"resolved_text_size_bytes"`
		Layers   []struct {
			Layer   string
			Entries []struct {
				Text     string `json:"text_body"`
				Bytes    int    `json:"text_size_bytes"`
				Digest   string `json:"text_sha256"`
				Required bool
				Name     string
				Ref      struct {
					ID       string `json:"resource_id"`
					Revision int
				}
			}
		} `json:"instruction_layers"`
	}
	if err := json.Unmarshal(httpPayload, &manifest); err != nil {
		t.Fatal(err)
	}
	if len(manifest.Layers) != 2 || manifest.Layers[0].Layer != "platform_required" || manifest.Layers[1].Layer != "standard" ||
		len(manifest.Layers[0].Entries) != 2 || len(manifest.Layers[1].Entries) < 2 {
		t.Fatalf("invalid layer order: %+v", manifest.Layers)
	}
	var bytes int
	refs := make(map[string]int)
	for i, layer := range manifest.Layers {
		for _, entry := range layer.Entries {
			if entry.Required != (i == 0) || len(entry.Text) != entry.Bytes || agentResourceFixtureDigest(entry.Text) != entry.Digest {
				t.Errorf("incorrect layer, byte length or digest for %q", entry.Ref.ID)
			}
			bytes += entry.Bytes
			if entry.Ref.ID != "" {
				if prev, ok := refs[entry.Ref.ID]; ok {
					t.Errorf("duplicate resource %q with revisions %d and %d", entry.Ref.ID, prev, entry.Ref.Revision)
				}
				refs[entry.Ref.ID] = entry.Ref.Revision
			}
		}
	}
	if bytes != manifest.TextSize || refs["arp-summary"] != 3 || refs["arp-mask"] != 2 || refs["arp-project-mask"] != 1 {
		t.Errorf("incorrect byte total or fixed refs: %d, %v", bytes, refs)
	}
	if manifest.Layers[0].Entries[1].Name != manifest.Layers[1].Entries[1].Name {
		t.Error("the two skills must retain their same display name and separate IDs")
	}

	var spec policyOpenAPI
	readAgentResourceJSON(t, "openapi-v1.json", &spec)
	finishSchema := spec.Components.Schemas["FinishAttemptRequest"]
	_, proofProperty := finishSchema.Properties["step_evidence"]
	_, proofInRequest := decodePolicyObject(t, fixture.HostProof.Request)["step_evidence"]
	if proofProperty || string(finishSchema.AdditionalProperties) != "false" || !proofInRequest || fixture.HostProof.Status != 400 {
		t.Error("finish must reject Worker-provided step evidence")
	}
	for name, wire := range map[string]json.RawMessage{
		"AgentResourcePreview":                   fixture.Preview,
		"AgentResourcePolicySnapshot":            preview.Snapshot,
		"AgentResourcePolicyManifestV2":          httpPayload,
		"AgentResourceLoadedReceipt":             fixture.Loaded,
		"AgentResourceLoadedRequest":             fixture.HTTPLoad,
		"AgentResourceMCPLoadedArguments":        fixture.MCPLoad,
		"AgentResourcePolicyMCPCheckInArguments": fixture.MCPReady.Arguments,
		"AgentResourcePolicyMCPReady":            fixture.MCPReady.StructuredContent,
	} {
		spec.schemaFields(t, spec.Components.Schemas[name], wire)
	}
}

type fixturePolicyStep struct {
	StepID           string `json:"step_id"`
	Type             string `json:"step_type"`
	ContractRevision int    `json:"contract_revision"`
	ResourceID       string `json:"resource_id"`
	PolicyRevision   int    `json:"policy_revision"`
	ProfileID        string `json:"profile_id"`
	ProfileRevision  int    `json:"profile_revision"`
	ProfileSHA       string `json:"profile_sha256"`
}

func TestAgentResourcePolicyVerifiedResult(t *testing.T) {
	var fixture struct {
		HTTP       fixturePolicyClaim `json:"http_claim"`
		HTTPFinish struct {
			Output string
			Lease  int `json:"lease_version"`
		} `json:"http_finish"`
		Verified struct {
			Output    string
			OutputSHA string `json:"output_sha256"`
			ResultRef string `json:"result_ref"`
		} `json:"verified_result"`
		Checks map[string]struct {
			Actor, Setup, Reason string
			Artifacts            json.RawMessage
		} `json:"delivery_checks"`
		Published struct {
			UserID    string `json:"user_id"`
			ResultRef string `json:"result_ref"`
		} `json:"published_task"`
		Evidence []struct {
			fixturePolicyStep
			TaskID    string `json:"task_id"`
			AttemptID string `json:"attempt_id"`
			Lease     int    `json:"lease_version"`
			Snapshot  string `json:"policy_snapshot_digest"`
			InputSHA  string `json:"input_sha256"`
			OutputSHA string `json:"output_sha256"`
		} `json:"step_evidence"`
	}
	var scenario struct {
		Profiles []struct {
			ID       string `json:"profile_id"`
			Revision int    `json:"profile_revision"`
			Literals []string
		}
	}
	readAgentResourceJSON(t, policyFixtureDir+"runtime.json", &fixture)
	readAgentResourceJSON(t, policyFixtureDir+"scenario.json", &scenario)
	claim := fixture.HTTP.Assignment
	var manifest struct {
		ResultMode string              `json:"result_mode"`
		Snapshot   string              `json:"policy_snapshot_digest"`
		Steps      []fixturePolicyStep `json:"required_steps"`
	}
	if err := json.Unmarshal(claim.Manifest, &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.ResultMode != "gateway_verified" || len(manifest.Steps) != 1 || len(fixture.Evidence) != 1 || len(scenario.Profiles) != 1 {
		t.Fatal("expected one fixed server step and corresponding evidence")
	}
	profile, proof := scenario.Profiles[0], fixture.Evidence[0]
	if proof.fixturePolicyStep != manifest.Steps[0] || proof.ProfileID != profile.ID ||
		proof.ProfileRevision != profile.Revision || proof.ContractRevision != 1 || proof.Type != "redact_literals" ||
		proof.TaskID != claim.TaskID || proof.AttemptID != claim.AttemptID ||
		proof.Lease != claim.Lease || proof.Lease != fixture.HTTPFinish.Lease || proof.Snapshot != manifest.Snapshot {
		t.Error("evidence must bind the deployed step, profile, task, attempt, lease and policy snapshot")
	}
	slices.Sort(profile.Literals)
	var wire strings.Builder
	wire.WriteString("corgi-agent-resource-redaction-profile-v1\n")
	for _, literal := range profile.Literals {
		wire.WriteString(strconv.Itoa(len(literal)) + "\t" + literal + "\n")
	}
	if agentResourceFixtureDigest(wire.String()) != proof.ProfileSHA {
		t.Error("fixed profile digest differs")
	}
	sort.SliceStable(profile.Literals, func(i, j int) bool { return len(profile.Literals[i]) > len(profile.Literals[j]) })
	var replacements []string
	for _, literal := range profile.Literals {
		replacements = append(replacements, literal, "[REDACTED]")
		if strings.Contains(fixture.Verified.Output, literal) {
			t.Errorf("verified bytes still contain fixture literal %q", literal)
		}
	}
	input := fixture.HTTPFinish.Output
	want := strings.NewReplacer(replacements...).Replace(input)
	if fixture.Verified.Output != want || fixture.Verified.ResultRef != fixture.Published.ResultRef ||
		agentResourceFixtureDigest(input) != proof.InputSHA || agentResourceFixtureDigest(want) != proof.OutputSHA ||
		proof.OutputSHA != fixture.Verified.OutputSHA {
		t.Error("published reference and evidence must bind the server-verified bytes")
	}
	for name, reason := range map[string]string{
		"explicit-old-pin-conflicts":      "resource_reference_conflict",
		"post-verify-substitution-denied": "resource_policy_result_mismatch",
		"result-hidden-from-other-user":   "not_found",
	} {
		c := fixture.Checks[name]
		if c.Setup == "" || c.Actor == "" || (c.Actor == fixture.Published.UserID) == (reason == "not_found") || c.Reason != reason || len(c.Artifacts) != 0 {
			t.Errorf("%s must withhold artifacts with reason %s", name, reason)
		}
	}
	delivered := fixture.Checks["result-delivered-to-original-user"]
	var artifacts []struct {
		ID    string `json:"artifactId"`
		Parts []struct{ Text string }
	}
	decodeStrictFixture(t, delivered.Artifacts, &artifacts)
	if delivered.Actor != fixture.Published.UserID || delivered.Reason != "" || len(artifacts) != 1 || artifacts[0].ID == "" || len(artifacts[0].Parts) != 1 || artifacts[0].Parts[0].Text != want {
		t.Error("only the original principal may receive the verified artifact")
	}

}

func TestAgentResourcePolicyRuntimeEligibility(t *testing.T) {
	var scenario struct {
		Nodes []struct {
			ID       string   `json:"node_id"`
			Approved []string `json:"approved_host_capabilities"`
			Declared struct {
				Versions     []int    `json:"manifest_versions"`
				Capabilities []string `json:"runtime_capabilities"`
			} `json:"agent_resource_capabilities"`
		}
	}
	var fixture struct {
		Admission []struct {
			Name      string
			NodeID    string   `json:"node_id"`
			Version   int      `json:"manifest_version"`
			Requires  []string `json:"required_host_capabilities"`
			Eligible  bool
			QueueCode string `json:"queue_reason"`
		}
		ToolCases []struct {
			Name             string
			Sets             [][]string
			Expected, Denied []string
		} `json:"tool_constraints"`
	}
	readAgentResourceJSON(t, policyFixtureDir+"scenario.json", &scenario)
	readAgentResourceJSON(t, policyFixtureDir+"runtime.json", &fixture)
	for _, c := range fixture.Admission {
		t.Run(c.Name, func(t *testing.T) {
			found := false
			for _, node := range scenario.Nodes {
				if node.ID != c.NodeID {
					continue
				}
				found = true
				eligible := c.Version == 0 || slices.Contains(node.Declared.Versions, c.Version)
				for _, capability := range c.Requires {
					eligible = eligible && slices.Contains(node.Approved, capability) && slices.Contains(node.Declared.Capabilities, capability)
				}
				if eligible != c.Eligible || !eligible && c.QueueCode != "resource_policy_host_not_ready" {
					t.Errorf("eligibility mismatch: declared %v, approved %v, want %t",
						node.Declared, node.Approved, c.Eligible)
				}
				break
			}
			if !found {
				t.Fatalf("unknown fixture node %q", c.NodeID)
			}
		})
	}
	for _, c := range fixture.ToolCases {
		t.Run(c.Name, func(t *testing.T) {
			effective := slices.Clone(c.Sets[0])
			for _, restriction := range c.Sets[1:] {
				effective = slices.DeleteFunc(effective, func(id string) bool { return !slices.Contains(restriction, id) })
			}
			slices.Sort(effective)
			if !slices.Equal(effective, c.Expected) || slices.ContainsFunc(c.Denied, func(id string) bool { return slices.Contains(effective, id) }) {
				t.Errorf("effective tools %v do not match expectations %v", effective, c.Expected)
			}
		})
	}
}

func TestAgentResourcePolicyEmergencyRaceFixture(t *testing.T) {
	var fixture struct {
		Race struct {
			DisableID   string   `json:"disable_id"`
			BeforeFence []string `json:"before_fence"`
			AfterFence  []struct {
				Action, Code string
				Status       int
			} `json:"after_fence"`
			Disconnected string `json:"disconnected_target_state"`
			Reclaimed    string `json:"reclaimed_target_state"`
			RevivesLease bool   `json:"revives_old_lease"`
			Restored     struct {
				Settings struct {
					Clears []string `json:"clear_emergency_disable_ids"`
				}
			} `json:"restored_policy"`
		} `json:"emergency_race"`
	}
	readAgentResourceJSON(t, policyFixtureDir+"runtime.json", &fixture)
	race := fixture.Race
	if !slices.Contains(race.BeforeFence, "issue-grant") || race.Disconnected != "cancel_requested" ||
		race.Reclaimed != "cancel_confirmed" || race.RevivesLease || !slices.Contains(race.Restored.Settings.Clears, race.DisableID) {
		t.Error("revocation, requested cancellation and confirmed reclamation must be independent")
	}
	blocked := map[string]string{
		"new-claim": "", "consume-old-grant": "stale_lease", "download-attachment": "stale_lease",
		"late-success-finish": "stale_lease", "replay-accepted-finish": "resource_policy_emergency_disabled",
		"read-finished-result": "resource_policy_emergency_disabled",
	}
	for _, event := range race.AfterFence {
		code, ok := blocked[event.Action]
		expectedStatus := 409
		if code == "" {
			expectedStatus = 204
		}
		if !ok || event.Code != code || event.Status != expectedStatus {
			t.Errorf("operation after emergency fence must be blocked: %+v", event)
		}
		delete(blocked, event.Action)
	}
	if len(blocked) != 0 {
		t.Errorf("missing blocked operations: %v", blocked)
	}
}
