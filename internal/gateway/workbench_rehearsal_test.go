package gateway

import (
	"testing"

	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/internal/modelmeter"
)

func TestWorkbenchRehearsalDelivery(t *testing.T) {
	direct := WorkbenchTarget{Type: "agent", ID: "direct"}
	group := WorkbenchTarget{Type: "group", ID: "group"}
	for _, test := range []struct {
		name, fault, outcome, reason, injected string
		first, advance                         bool
	}{
		{name: "normal", fault: "normal", first: true, outcome: "succeeded"},
		{name: "first", fault: "first_connect_timeout", first: true, outcome: modelNotSent,
			reason: modelmeter.ProviderConnectFailed, injected: "connect_timeout", advance: true},
		{name: "backup", fault: "first_connect_timeout", outcome: "succeeded"},
		{name: "all", fault: "all_connect_timeout", outcome: modelNotSent,
			reason: modelmeter.ProviderConnectFailed, injected: "connect_timeout", advance: true},
		{name: "unknown", fault: "response_timeout", first: true, outcome: modelUnknown,
			reason: "outcome_unknown", injected: "response_timeout"},
	} {
		t.Run(test.name, func(t *testing.T) {
			completion, injected := simulateWorkbenchDelivery(test.fault, test.first)
			if completion.outcome != test.outcome || completion.reason != test.reason || injected != test.injected ||
				completion.canAdvance(direct) || completion.canAdvance(group) != test.advance {
				t.Fatalf("unexpected delivery evidence or fallback: %+v, %q", completion, injected)
			}
		})
	}
}

func TestWorkbenchRehearsalSnapshotMetadata(t *testing.T) {
	manifest := &agentresources.Manifest{Entries: []agentresources.Entry{{
		Source: "workbench_group_shared", TextBody: "resource body",
		Package: &agentresources.Package{Attachments: []agentresources.Attachment{{Path: "guide.md", AssetID: "asset-id"}}},
	}}}
	candidate := workbenchCandidate{
		WorkbenchAttemptConfiguration: WorkbenchAttemptConfiguration{Snapshot: CompanyAgentSnapshot{
			ModelID: "assist", AgentRevision: 2, AssignmentRevision: 3, PolicyVersion: 4, Resources: manifest,
		}},
		Model: workbenchDispatchModel{ProviderID: "provider", ModelID: "model", Version: 5},
	}
	snapshot := rehearsalSnapshot(candidate)
	entry := snapshot.Resources.Entries[0]
	if snapshot.ModelAlias != "assist" || snapshot.ModelID != "model" || snapshot.CompanyRevision != 2 ||
		snapshot.AssignmentRevision != 3 || entry.Source != "workbench_group_shared" || entry.TextBody != "" ||
		entry.Package.Attachments[0].AssetID != "" || entry.Package.Attachments[0].Path != "guide.md" {
		t.Fatalf("unexpected metadata: %+v, %+v", snapshot, entry)
	}
	original := manifest.Entries[0]
	if original.TextBody != "resource body" || original.Package.Attachments[0].AssetID != "asset-id" {
		t.Fatal("rehearsal metadata mutated the resolved snapshot")
	}
}
