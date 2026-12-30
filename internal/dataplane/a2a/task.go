package a2a

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"iter"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/whippet/corgi/internal/artifact"
	"github.com/whippet/corgi/internal/protocol"
	"github.com/whippet/corgi/internal/scheduler"
)

func message(alias string, m *a2a.Message) (protocol.Message, error) {
	if m == nil || m.ID == "" || m.Role != a2a.MessageRoleUser || len(m.Parts) == 0 || m.TaskID != "" && m.ContextID == "" {
		return protocol.Message{}, a2a.ErrInvalidParams
	}
	for _, p := range m.Parts {
		if err := checkPart(p); err != nil {
			return protocol.Message{}, err
		}
	}
	input, err := json.Marshal(taskInput(m.Parts))
	if err != nil {
		return protocol.Message{}, a2a.ErrInvalidParams
	}
	return protocol.Message{Alias: alias, MessageID: m.ID, ContextID: m.ContextID, TaskID: string(m.TaskID), Input: input}, nil
}

func checkPart(p *a2a.Part) error {
	if p == nil {
		return a2a.ErrInvalidParams
	}
	empty := false
	switch p.Content.(type) {
	case a2a.Data, a2a.Text:
	case a2a.URL:
		empty = p.URL() == ""
	case a2a.Raw:
		empty = len(p.Raw()) == 0
	default:
		return a2a.ErrUnsupportedContentType
	}
	if empty {
		return a2a.ErrInvalidParams
	}
	return nil
}

// taskInput unwraps a single data or text part and keeps any other list whole.
func taskInput(parts a2a.ContentParts) any {
	if len(parts) == 1 {
		switch parts[0].Content.(type) {
		case a2a.Data:
			return parts[0].Data()
		case a2a.Text:
			return map[string]any{"text": parts[0].Text()}
		}
	}
	return map[string]any{"parts": parts}
}

var states = map[string]a2a.TaskState{
	"queued":        a2a.TaskStateSubmitted,
	"running":       a2a.TaskStateWorking,
	"cancelling":    a2a.TaskStateWorking,
	"waiting_input": a2a.TaskStateInputRequired,
	"waiting_auth":  a2a.TaskStateAuthRequired,
	"succeeded":     a2a.TaskStateCompleted,
	"failed":        a2a.TaskStateFailed,
	"cancelled":     a2a.TaskStateCanceled,
	"rejected":      a2a.TaskStateRejected,
}

func (h handler) task(ctx context.Context, t protocol.Task) (*a2a.Task, error) {
	state, ok := states[t.Status]
	if !ok {
		return nil, a2a.ErrInternalError
	}
	out := &a2a.Task{ID: a2a.TaskID(t.ID), ContextID: t.ContextID, Status: a2a.TaskStatus{State: state}}
	if !t.UpdatedAt.IsZero() {
		out.Status.Timestamp = &t.UpdatedAt
	}
	for _, result := range t.Artifacts {
		a, err := taskArtifact(result)
		if err != nil {
			return nil, a2a.ErrInternalError
		}
		out.Artifacts = append(out.Artifacts, a)
	}
	if err := h.attach(ctx, t, out); err != nil {
		return nil, a2a.ErrInternalError
	}
	if len(t.Claim) > 0 {
		setMetadata(out, "https://corgi.internal/ext/claim/v1", t.Claim)
	}
	if state == a2a.TaskStateCanceled && len(t.Stop) > 0 {
		setMetadata(out, "https://corgi.internal/ext/stop/v1", t.Stop)
	}
	return out, nil
}

func setMetadata(t *a2a.Task, uri string, value any) {
	if t.Metadata == nil {
		t.Metadata = map[string]any{}
	}
	t.Metadata[uri] = value
}

func taskArtifact(result artifact.Result) (*a2a.Artifact, error) {
	a := &a2a.Artifact{ID: a2a.ArtifactID(result.Artifact)}
	for _, part := range result.Parts {
		p, err := taskPart(part)
		if err != nil {
			return nil, err
		}
		p.MediaType = part.MediaType
		a.Parts = append(a.Parts, p)
	}
	return a, nil
}

func taskPart(part artifact.Output) (*a2a.Part, error) {
	switch part.Kind {
	case "data":
		body, err := scheduler.CanonicalOutput(part.Body)
		return a2a.NewDataPart(body), err
	case "text":
		return a2a.NewTextPart(string(part.Body)), nil
	case "file":
		if part.URL != "" {
			return a2a.NewFileURLPart(a2a.URL(part.URL), part.MediaType), nil
		}
		return a2a.NewRawPart(part.Body), nil
	}
	return nil, a2a.ErrInternalError
}

func (h handler) GetTask(ctx context.Context, r *a2a.GetTaskRequest) (*a2a.Task, error) {
	if r.ID == "" || r.HistoryLength != nil && *r.HistoryLength < 0 {
		return nil, a2a.ErrInvalidParams
	}
	t, err := h.service.Get(ctx, h.alias, string(r.ID), true)
	if err != nil {
		return nil, apiError(err)
	}
	return h.task(ctx, t)
}

func (h handler) CancelTask(ctx context.Context, r *a2a.CancelTaskRequest) (*a2a.Task, error) {
	if r.ID == "" {
		return nil, a2a.ErrInvalidParams
	}
	p, err := h.service.Resolve(ctx, protocol.Target{Alias: h.alias, Action: "cancel", TaskID: string(r.ID)})
	if err != nil {
		return nil, apiError(err)
	}
	if !p.Cancel {
		return nil, a2a.ErrTaskNotCancelable
	}
	t, err := h.service.Cancel(ctx, h.alias, string(r.ID))
	if errors.Is(err, protocol.ErrState) {
		return nil, a2a.ErrTaskNotCancelable
	}
	if err != nil {
		return nil, apiError(err)
	}
	return h.task(ctx, t)
}

func (h handler) ListTasks(ctx context.Context, r *a2a.ListTasksRequest) (*a2a.ListTasksResponse, error) {
	if h.recovery != nil {
		return h.recoverTasks(ctx)
	}
	if r.PageSize < 0 || r.PageSize > 100 || r.HistoryLength != nil && *r.HistoryLength < 0 {
		return nil, a2a.ErrInvalidParams
	}
	q, err := h.taskQuery(r)
	if err != nil {
		return nil, err
	}
	page, err := h.service.List(ctx, q)
	if err != nil {
		return nil, apiError(err)
	}
	out := &a2a.ListTasksResponse{Tasks: make([]*a2a.Task, 0, len(page.Tasks)), TotalSize: page.Total, PageSize: q.Limit, NextPageToken: page.Next}
	for _, t := range page.Tasks {
		if r.IncludeArtifacts && t.Terminal() {
			t, err = h.service.Get(ctx, h.alias, t.ID, true)
			if err != nil {
				return nil, apiError(err)
			}
		}
		item, err := h.task(ctx, t)
		if err != nil {
			return nil, err
		}
		out.Tasks = append(out.Tasks, item)
	}
	return out, nil
}

func (h handler) taskQuery(r *a2a.ListTasksRequest) (protocol.Query, error) {
	q := protocol.Query{Alias: h.alias, ContextID: r.ContextID, Cursor: r.PageToken, Limit: cmp.Or(r.PageSize, 50)}
	if r.StatusTimestampAfter != nil {
		q.Since = *r.StatusTimestampAfter
	}
	if r.Status == "" {
		return q, nil
	}
	for status, state := range states {
		if status != "cancelling" && state == r.Status {
			q.Status = status
			return q, nil
		}
	}
	return q, a2a.ErrInvalidParams
}

func (h handler) SendStreamingMessage(ctx context.Context, r *a2a.SendMessageRequest) iter.Seq2[a2a.Event, error] {
	return func(yield func(a2a.Event, error) bool) {
		yield = h.recordedUsage(yield)
		msg, _, err := h.prepareSend(ctx, r, true)
		if err != nil {
			yield(nil, err)
			return
		}
		if ss, ok := h.service.(streamingService); ok && (r.Config == nil || r.Config.PushConfig == nil) {
			if ss.SendStream(withParts(ctx, r.Message.Parts), msg, h.attach, yield) {
				return
			}
		}
		t, err := h.submit(ctx, r, msg)
		if err != nil {
			yield(nil, err)
			return
		}
		if !t.Terminal() {
			initial, err := h.task(ctx, t)
			if err != nil {
				yield(nil, err)
				return
			}
			if !yield(initial, nil) {
				return
			}
		}
		h.stream(ctx, t.ID, &t, yield)
	}
}

func (h handler) SubscribeToTask(ctx context.Context, r *a2a.SubscribeToTaskRequest) iter.Seq2[a2a.Event, error] {
	return func(yield func(a2a.Event, error) bool) {
		if r.ID == "" {
			yield(nil, a2a.ErrInvalidParams)
			return
		}
		p, err := h.service.Resolve(ctx, protocol.Target{Alias: h.alias, Action: "read", TaskID: string(r.ID)})
		if err != nil {
			yield(nil, apiError(err))
			return
		}
		if !p.Streaming {
			yield(nil, a2a.ErrUnsupportedOperation)
			return
		}
		yield = h.authorizedEvents(ctx, h.recordedUsage(yield))
		if ss, ok := h.service.(streamingService); ok {
			if ss.SubscribeStream(ctx, h.alias, string(r.ID), h.attach, yield) {
				return
			}
		}
		h.stream(ctx, string(r.ID), nil, yield)
	}
}

func (h handler) stream(ctx context.Context, id string, sent *protocol.Task, yield func(a2a.Event, error) bool) {
	w := taskWatch{sent: sent, first: true, yield: yield}
	err := h.service.Watch(ctx, h.alias, id, func(t protocol.Task) error {
		item, err := h.task(ctx, t)
		if err != nil {
			return err
		}
		return w.update(t, item)
	})
	if w.stopped || err == nil {
		return
	}
	if errors.Is(err, a2a.ErrUnsupportedOperation) {
		yield(nil, a2a.ErrUnsupportedOperation)
	} else {
		yield(nil, apiError(err))
	}
}

// taskWatch turns task versions into events. sent is the task already reported
// to the client, or nil for a new subscription.
type taskWatch struct {
	sent           *protocol.Task
	first, stopped bool
	yield          func(a2a.Event, error) bool
}

func (w *taskWatch) emit(event a2a.Event) error {
	if !w.yield(event, nil) {
		w.stopped = true
		return context.Canceled
	}
	return nil
}

func (w *taskWatch) update(t protocol.Task, item *a2a.Task) error {
	if w.first {
		w.first = false
		switch {
		case w.sent == nil && t.Terminal():
			return a2a.ErrUnsupportedOperation
		case w.sent == nil || w.sent.Terminal():
			return w.emit(item)
		case t.Version == w.sent.Version && t.Status == w.sent.Status:
			return nil
		}
	}
	for _, a := range item.Artifacts {
		if err := w.emit(&a2a.TaskArtifactUpdateEvent{TaskID: item.ID, ContextID: item.ContextID, Artifact: a, LastChunk: true}); err != nil {
			return err
		}
	}
	return w.emit(&a2a.TaskStatusUpdateEvent{TaskID: item.ID, ContextID: item.ContextID, Status: item.Status, Metadata: item.Metadata})
}
