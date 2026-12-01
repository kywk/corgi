package legacy_test

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/whippet/corgi"
	"github.com/whippet/corgi/runtime"
)

func TestAgentResourcesLegacy(t *testing.T) {
	data, err := os.ReadFile("baseline.json")
	if err != nil {
		t.Fatal(err)
	}
	fixture := readJSON[struct {
		CompanyAgent json.RawMessage `json:"company_agent"`
		Assignment   struct {
			ProjectID   string          `json:"project_id"`
			WorkspaceID string          `json:"workspace_id"`
			AtSubmit    json.RawMessage `json:"at_submit"`
			Cases       map[string]struct {
				Patch  json.RawMessage `json:"patch"`
				Skills []string        `json:"expected_effective_skills"`
			}
		}
		Task struct {
			Submit struct {
				AgentID     string `json:"agent_id"`
				WorkspaceID string `json:"workspace_id"`
				Input       json.RawMessage
			}
			Snapshot    json.RawMessage `json:"agent_snapshot"`
			AfterSubmit struct {
				CompanyAgentPatch json.RawMessage `json:"company_agent_patch"`
				AssignmentPatch   json.RawMessage `json:"assignment_patch"`
			} `json:"after_submit"`
		}
		Node struct {
			Registration struct{ Agent json.RawMessage }
			Claim        struct{ Assignment json.RawMessage }
		}
		Stdio struct {
			CheckIn struct {
				Status          string
				NodeID          string `json:"node_id"`
				ContractVersion int    `json:"contract_version"`
			} `json:"check_in"`
			Claim struct {
				Status     string
				Assignment map[string]any
			}
		}
	}](t, data)
	agent := roundTrip[gateway.CompanyAgent](t, fixture.CompanyAgent)
	snapshot := roundTrip[gateway.CompanyAgentSnapshot](t, fixture.Task.Snapshot)

	for _, test := range []struct {
		name               string
		selected, resolved []string
	}{
		{"inherited", nil, []string{"notes.format", "notes.review"}},
		{"explicit_zero", []string{}, []string{}},
		{"approved_subset", []string{"notes.format"}, []string{"notes.format"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			input := fixture.Assignment.Cases[test.name]
			selection := roundTrip[gateway.AgentCustomization](t, input.Patch)
			if !reflect.DeepEqual(selection.Skills, test.selected) || !reflect.DeepEqual(input.Skills, test.resolved) {
				t.Fatalf("selected skills = %#v, expected effective skills = %#v", selection.Skills, input.Skills)
			}
			if test.name == "inherited" && !reflect.DeepEqual(agent.Skills, input.Skills) {
				t.Fatalf("catalog skills = %#v, expected inherited skills = %#v", agent.Skills, input.Skills)
			}
		})
	}

	t.Run("snapshot", func(t *testing.T) {
		subset := fixture.Assignment.Cases["approved_subset"]
		selection := readJSON[gateway.AgentCustomization](t, subset.Patch)
		assignment := roundTrip[gateway.WorkspaceAgentAssignment](t, fixture.Assignment.AtSubmit)
		versionedAgent := agent
		versionedAgent.Revision = 1
		if assignment.ProjectID != fixture.Assignment.ProjectID || assignment.WorkspaceID != fixture.Assignment.WorkspaceID ||
			assignment.AgentID != agent.ID || assignment.Revision != 4 || !assignment.AllowProjectCustomization ||
			!reflect.DeepEqual(assignment.Agent, versionedAgent) || !reflect.DeepEqual(assignment.Customization, selection) {
			t.Fatalf("unexpected submission-time assignment: %+v", assignment)
		}
		if snapshot.AgentID != assignment.AgentID || snapshot.AgentRevision != assignment.Agent.Revision ||
			snapshot.AssignmentRevision != assignment.Revision || snapshot.PolicyVersion != 1 ||
			snapshot.Harness == "" || snapshot.Harness != agent.Harness || snapshot.DomainInstructions != selection.DomainInstructions ||
			!reflect.DeepEqual(snapshot.Skills, subset.Skills) || snapshot.Capability != agent.Capability ||
			snapshot.ModelRoute != agent.ModelRoute || snapshot.Pricing != agent.Pricing || !reflect.DeepEqual(snapshot.Tools, agent.Tools) {
			t.Fatalf("unexpected submitted snapshot: %+v", snapshot)
		}
		changedAgent := agent
		if err := json.Unmarshal(fixture.Task.AfterSubmit.CompanyAgentPatch, &changedAgent); err != nil {
			t.Fatal(err)
		}
		changedSelection := roundTrip[gateway.AgentCustomization](t, fixture.Task.AfterSubmit.AssignmentPatch)
		if changedAgent.Harness == snapshot.Harness || changedSelection.DomainInstructions == snapshot.DomainInstructions ||
			!reflect.DeepEqual(changedSelection.Skills, []string{}) {
			t.Fatal("post-submission edits must change the manual text and select zero skills")
		}
	})

	t.Run("node_and_stdio", func(t *testing.T) {
		node := roundTrip[gateway.Agent](t, fixture.Node.Registration.Agent)
		ready := fixture.Stdio.CheckIn
		if node.Kind != "worker" || node.Mode != "self_managed" || node.ModelRoute != "external" || node.Status != "online" ||
			ready.Status != "ready" || ready.NodeID != node.ID || ready.ContractVersion != 1 {
			t.Fatalf("unexpected node and check-in: %+v, %+v", node, ready)
		}
		claim := readJSON[runtime.Assignment](t, fixture.Node.Claim.Assignment)
		submit := fixture.Task.Submit
		if claim.ProjectID != fixture.Assignment.ProjectID || claim.WorkspaceID != fixture.Assignment.WorkspaceID ||
			claim.WorkspaceID != submit.WorkspaceID || claim.AgentID != submit.AgentID || claim.AgentID != snapshot.AgentID ||
			!reflect.DeepEqual(readJSON[any](t, claim.Input), readJSON[any](t, submit.Input)) ||
			claim.Harness != snapshot.Harness || claim.DomainInstructions != snapshot.DomainInstructions ||
			!reflect.DeepEqual(claim.Skills, snapshot.Skills) || !reflect.DeepEqual(claim.Tools, snapshot.Tools) || claim.LeaseVersion < 1 {
			t.Fatalf("node claim does not carry the submitted snapshot: %+v", claim)
		}

		public := fixture.Stdio.Claim
		nodeFields := readJSON[map[string]any](t, fixture.Node.Claim.Assignment)
		shared := []string{"task_id", "attempt_id", "expires_at", "project_id", "workspace_id", "agent_id", "capability",
			"input", "background", "harness", "domain_instructions", "skills"}
		if public.Status != "assigned" || len(public.Assignment) != len(shared)+1 {
			t.Fatalf("unexpected stdio claim shape: %+v", public)
		}
		for _, field := range shared {
			value, found := public.Assignment[field]
			if !found || !reflect.DeepEqual(value, nodeFields[field]) {
				t.Errorf("stdio %s = %v, want %v from node claim", field, value, nodeFields[field])
			}
		}
		tools, ok := public.Assignment["tools"].([]any)
		if !ok || len(tools) != 1 || len(claim.Tools) != 1 {
			t.Fatalf("expected one tool in each claim: node %v, stdio %v", claim.Tools, tools)
		}
		tool, ok := tools[0].(map[string]any)
		description, hasDescription := tool["description"].(string)
		schema, hasSchema := tool["input_schema"].(map[string]any)
		if !ok || tool["tool_id"] != claim.Tools[0] || !hasDescription || description == "" || !hasSchema || schema["type"] != "object" {
			t.Fatalf("unexpected stdio tool: %v", tools[0])
		}
	})

	t.Run("zero_skills_delivery", func(t *testing.T) {
		zero := fixture.Assignment.Cases["explicit_zero"].Skills
		if zero == nil || len(zero) != 0 {
			t.Fatal("expected a non-nil empty skill selection")
		}
		stored := encodeJSON(t, gateway.CompanyAgentSnapshot{Skills: zero})
		if string(stored["skills"]) != "[]" {
			t.Errorf("stored zero skills = %s, want []", stored["skills"])
		}
		wire := encodeJSON(t, gateway.AssignmentWork{Skills: zero})
		if _, present := wire["skills"]; present {
			t.Errorf("node assignment serialized empty skills: %s", wire["skills"])
		}
	})
}

func readJSON[T any](t *testing.T, data []byte) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatalf("decode %T: %v", value, err)
	}
	return value
}

func encodeJSON(t *testing.T, value any) map[string]json.RawMessage {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return readJSON[map[string]json.RawMessage](t, data)
}

func roundTrip[T any](t *testing.T, data json.RawMessage) T {
	t.Helper()
	var value T
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&value); err != nil {
		t.Fatalf("decode %T: %v", value, err)
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(readJSON[any](t, data), readJSON[any](t, encoded)) {
		t.Fatalf("%T round trip differs\ngot  %s\nwant %s", value, encoded, data)
	}
	return value
}
