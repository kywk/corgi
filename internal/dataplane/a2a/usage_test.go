package a2a

import (
	"testing"

	"github.com/a2aproject/a2a-go/v2/a2a"
)

func forged() map[string]any { return map[string]any{UsageURI: "x", "kept": true} }

// Every place in an event that can hold metadata must lose the reported usage.
func TestDropReportedUsage(t *testing.T) {
	var places []map[string]any
	meta := func() map[string]any {
		m := forged()
		places = append(places, m)
		return m
	}
	parts := func() a2a.ContentParts {
		p := a2a.NewTextPart("t")
		p.Metadata = meta()
		return a2a.ContentParts{p, nil}
	}
	message := func() *a2a.Message { return &a2a.Message{Metadata: meta(), Parts: parts()} }
	artifact := func() *a2a.Artifact { return &a2a.Artifact{Metadata: meta(), Parts: parts()} }
	h := handler{extensions: map[string]bool{UsageURI: true}}
	send := h.recordedUsage(func(a2a.Event, error) bool { return true })
	for _, event := range []a2a.Event{
		message(),
		&a2a.Task{Metadata: meta(), Status: a2a.TaskStatus{Message: message()}, History: []*a2a.Message{message(), nil}, Artifacts: []*a2a.Artifact{artifact(), nil}},
		&a2a.TaskStatusUpdateEvent{Metadata: meta(), Status: a2a.TaskStatus{Message: message()}},
		&a2a.TaskArtifactUpdateEvent{Metadata: meta(), Artifact: artifact()},
		&a2a.TaskArtifactUpdateEvent{}, &a2a.Task{}, nil,
	} {
		send(event, nil)
	}
	for i, m := range places {
		if _, found := m[UsageURI]; found || m["kept"] != true {
			t.Errorf("place %d = %v", i, m)
		}
	}

	record := &a2a.Task{Metadata: map[string]any{UsageURI: &TaskUsage{AttemptID: "a"}}}
	send(record, nil)
	untouched := &a2a.Task{Metadata: forged()}
	handler{}.recordedUsage(func(a2a.Event, error) bool { return true })(untouched, nil)
	if record.Metadata[UsageURI] == nil || untouched.Metadata[UsageURI] == nil {
		t.Fatal("dropped a ledger record, or changed a stream without usage/v1")
	}
}
