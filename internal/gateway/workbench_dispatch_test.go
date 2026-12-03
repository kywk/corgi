package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"
)

type pw06Fixture struct {
	V1 struct {
		Steps map[string]struct {
			Body submitTask `json:"body"`
		} `json:"steps"`
	} `json:"v1"`
	Proposal struct {
		Publication struct {
			Revision  int64    `json:"revision"`
			DirectIDs []string `json:"direct_agent_ids"`
			Groups    map[string]struct {
				Strategy string   `json:"strategy"`
				Agents   []string `json:"agent_ids"`
			} `json:"groups"`
		} `json:"publication"`
		Bindings map[string]struct {
			Provider string `json:"provider_id"`
			Model    string `json:"model_id"`
		} `json:"bindings"`
		Submissions map[string]struct {
			Request  WorkbenchTaskSubmission `json:"request"`
			Attempts []struct {
				AgentID string `json:"agent_id"`
				Outcome string `json:"outcome"`
			} `json:"attempts"`
		} `json:"submissions"`
	} `json:"proposal"`
}

func readPW06Fixture(t *testing.T) pw06Fixture {
	t.Helper()
	data, err := os.ReadFile("../../contracts/fixtures/project-workbench/api/dispatch.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture pw06Fixture
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	return fixture
}

func TestPW06TaskIntentMatchesLegacy(t *testing.T) {
	f := readPW06Fixture(t)
	legacy := f.V1.Steps["submit-agent"].Body
	legacy.Input = json.RawMessage(`{"text":"合成筆記","format":"short"}`)
	typed := WorkbenchTaskSubmission{Target: WorkbenchTaskTarget{"agent", legacy.AgentID},
		Input: json.RawMessage(`{"format":"short","text":"合成筆記"}`), IdempotencyKey: legacy.IdempotencyKey}
	var err error
	legacy.Input, err = canonicalJSON(legacy.Input)
	if err != nil {
		t.Fatal(err)
	}
	typed.Input, err = canonicalJSON(typed.Input)
	if err != nil {
		t.Fatal(err)
	}
	hash := taskSubmissionHash("alice", legacy, nil)
	if !bytes.Equal(hash, workbenchSubmissionHash("alice", legacy.WorkspaceID, typed)) {
		t.Fatal("equivalent legacy and typed direct requests have different replay hashes")
	}
	if bytes.Equal(hash, workbenchSubmissionHash("bob", legacy.WorkspaceID, typed)) ||
		bytes.Equal(hash, workbenchSubmissionHash("alice", "other", typed)) {
		t.Fatal("the original user and workspace must participate in the intent")
	}
	typed.Target.Type = "group"
	if bytes.Equal(hash, workbenchSubmissionHash("alice", legacy.WorkspaceID, typed)) {
		t.Fatal("same ID in the group namespace must conflict")
	}
}

type pw06CandidateSource struct {
	workbenchDispatchSource
	revoked string
}

func (s pw06CandidateSource) resolve(_ *operation, _ Scope, _ WorkbenchTaskTarget, member string, _ int64, _ time.Time) (CompanyAgentSnapshot, error) {
	return CompanyAgentSnapshot{AgentID: member, ModelID: member, ModelRequests: 1, ModelRoute: routeGateway}, nil
}

func (s pw06CandidateSource) binding(_ *operation, _ Scope, _, model string) (workbenchDispatchModel, error) {
	if s.revoked == model {
		return workbenchDispatchModel{}, errPolicy
	}
	return workbenchDispatchModel{ProviderID: model, ModelID: "fixture", Version: 1}, nil
}

func TestPW06SelectAuthorizedCandidate(t *testing.T) {
	f := readPW06Fixture(t)
	direct := f.Proposal.Submissions["direct-not-sent"].Request.Target
	group := f.Proposal.Submissions["group-after-revocation"].Request.Target
	order := f.Proposal.Publication.Groups[group.ID].Agents
	op := operation{ctx: context.Background(), gateway: &Gateway{workbenchDispatch: pw06CandidateSource{revoked: direct.ID}}}
	scope := Scope{ProjectID: "project", WorkspaceID: "team"}
	chosen, skipped, err := op.selectWorkbenchCandidate(scope, "legacy", group, 4, time.Time{}, order, 0)
	if err != nil || chosen.Snapshot.AgentID != order[1] || chosen.index != 1 || len(skipped) != 1 ||
		skipped[0] != (workbenchSkippedAgent{order[0], "policy_denied"}) {
		t.Fatalf("chosen %+v, skipped %+v, error %v", chosen, skipped, err)
	}
	if _, _, err := op.selectWorkbenchCandidate(scope, "legacy", direct, 4, time.Time{}, []string{direct.ID}, 0); !errors.Is(err, errPolicy) {
		t.Fatalf("direct target with a revoked binding: %v", err)
	}
}

func TestPW06OnlyConfirmedNonDeliveryCanRetry(t *testing.T) {
	for _, tc := range []struct {
		name     string
		evidence workbenchDeliveryEvidence
		reported bool
		want     string
	}{
		{"confirmed", workbenchDeliveryEvidence{providerNotSent: true}, true, modelNotSent},
		{"lost response", workbenchDeliveryEvidence{unresolvedModel: true}, false, modelUnknown},
		{"consumed grant", workbenchDeliveryEvidence{providerNotSent: true, toolUsed: true}, true, modelUnknown},
		{"earlier model round sent", workbenchDeliveryEvidence{providerNotSent: true, possiblySent: true}, true, modelFailed},
		{"no Gateway evidence", workbenchDeliveryEvidence{}, true, modelFailed},
		{"no worker confirmation", workbenchDeliveryEvidence{providerNotSent: true}, false, modelFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.evidence.completion("failed", tc.reported); got.outcome != tc.want {
				t.Errorf("completion got %+v, want %s", got, tc.want)
			}
		})
	}
}
