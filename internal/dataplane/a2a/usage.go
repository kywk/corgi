package a2a

import (
	"context"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/whippet/corgi/internal/billing"
	"github.com/whippet/corgi/internal/protocol"
)

const UsageURI = billing.UsageExtURI

// TaskUsage is the ledger record of what the Agent reported for the latest
// attempt. Fields that the Agent did not report are absent.
type TaskUsage struct {
	AttemptID     string `json:"attemptId"`
	ModelProfile  string `json:"modelProfile,omitempty"`
	InputTokens   *int64 `json:"inputTokens,omitempty"`
	OutputTokens  *int64 `json:"outputTokens,omitempty"`
	EstimatedCost string `json:"estimatedCost"`
	Currency      string `json:"currency"`
}

// Usage loads the record for this caller's task, or nil when there is none.
type Usage func(context.Context, protocol.Task) (*TaskUsage, error)

func (h handler) attachUsage(ctx context.Context, t protocol.Task, out *a2a.Task) error {
	if h.usage == nil {
		return protocol.ErrMissing
	}
	usage, err := h.usage(ctx, t)
	if err == nil && usage != nil {
		out.Metadata[UsageURI] = usage
	}
	return err
}

// recordedUsage guards a stream that forwards upstream events. Once usage/v1 is
// negotiated, its key carries ledger records only, never what the Agent sent.
func (h handler) recordedUsage(send func(a2a.Event, error) bool) func(a2a.Event, error) bool {
	if !h.extensions[UsageURI] {
		return send
	}
	return func(event a2a.Event, err error) bool {
		if event != nil {
			dropReportedUsage(event)
		}
		return send(event, err)
	}
}

func dropReportedUsage(event a2a.Event) {
	keepRecord(event.Meta())
	switch v := event.(type) {
	case *a2a.Message:
		keepPartRecords(v.Parts)
	case *a2a.Task:
		dropMessageUsage(v.Status.Message)
		for _, m := range v.History {
			dropMessageUsage(m)
		}
		for _, artifact := range v.Artifacts {
			dropArtifactUsage(artifact)
		}
	case *a2a.TaskStatusUpdateEvent:
		dropMessageUsage(v.Status.Message)
	case *a2a.TaskArtifactUpdateEvent:
		dropArtifactUsage(v.Artifact)
	}
}

func dropMessageUsage(m *a2a.Message) {
	if m != nil {
		keepRecord(m.Metadata)
		keepPartRecords(m.Parts)
	}
}

func dropArtifactUsage(a *a2a.Artifact) {
	if a != nil {
		keepRecord(a.Metadata)
		keepPartRecords(a.Parts)
	}
}

func keepPartRecords(parts a2a.ContentParts) {
	for _, p := range parts {
		if p != nil {
			keepRecord(p.Metadata)
		}
	}
}

// Metadata decoded from an upstream never holds a *TaskUsage.
func keepRecord(metadata map[string]any) {
	if _, recorded := metadata[UsageURI].(*TaskUsage); !recorded {
		delete(metadata, UsageURI)
	}
}
