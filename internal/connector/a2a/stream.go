package a2a

import (
	"context"
	"iter"
	"net/http"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2aclient"
	"github.com/whippet/corgi/internal/registry"
)

const fallbackPollInterval = 200 * time.Millisecond

// Stream opens an upstream A2A SSE stream via SendStreamingMessage or SubscribeToTask
// when streaming is true, falling back to SendMessage/GetTask when upstream does
// not advertise streaming capabilities.
func Stream(ctx context.Context, route registry.Interface, streaming bool, client *http.Client, r Request) iter.Seq2[a2a.Event, error] {
	return func(yield func(a2a.Event, error) bool) {
		sctx, c, err := newClient(ctx, route, client, r)
		if err != nil {
			yield(nil, err)
			return
		}
		defer c.Destroy()

		x := exchange{ctx: sctx, client: c, request: r, yield: yield}
		switch r.Operation {
		case "send", "input", "auth":
			x.send(streaming)
		case "reconcile", "subscribe":
			x.subscribe(streaming)
		default:
			yield(nil, errUnknown)
		}
	}
}

type exchange struct {
	ctx     context.Context
	client  *a2aclient.Client
	request Request
	yield   func(a2a.Event, error) bool
}

func (x exchange) send(streaming bool) {
	msg, err := x.request.buildSendMessage()
	if err != nil {
		x.yield(nil, err)
		return
	}
	if streaming {
		x.forward(x.client.SendStreamingMessage(x.ctx, &a2a.SendMessageRequest{Message: msg}))
		return
	}
	res, err := x.client.SendMessage(x.ctx, &a2a.SendMessageRequest{Message: msg})
	if err != nil || res == nil {
		x.yield(nil, errUnknown)
		return
	}
	x.follow(res)
}

func (x exchange) subscribe(streaming bool) {
	id := a2a.TaskID(x.request.TaskID)
	if id == "" {
		x.yield(nil, errUnknown)
		return
	}
	if streaming {
		x.forward(x.client.SubscribeToTask(x.ctx, &a2a.SubscribeToTaskRequest{ID: id}))
		return
	}
	task, err := x.client.GetTask(x.ctx, &a2a.GetTaskRequest{ID: id})
	if err != nil || task == nil {
		x.yield(nil, errUnknown)
		return
	}
	x.follow(task)
}

func (x exchange) forward(events iter.Seq2[a2a.Event, error]) {
	forwardEvents(events, x.request.TaskID, x.request.ContextID, x.yield)
}

// follow yields the first result, then polls an unfinished task.
func (x exchange) follow(first a2a.Event) {
	if !validateTaskInfo(first.TaskInfo(), x.request.TaskID, x.request.ContextID) {
		x.yield(nil, errUnknown)
		return
	}
	if !x.yield(first, nil) {
		return
	}
	if task, ok := first.(*a2a.Task); ok && !streamDoneState(task.Status.State) {
		pollTask(x.ctx, x.client, task, x.yield)
	}
}

func forwardEvents(seq iter.Seq2[a2a.Event, error], expectedTask, expectedContext string, yield func(a2a.Event, error) bool) {
	seenTask := expectedTask
	seenContext := expectedContext
	for ev, err := range seq {
		if err != nil || ev == nil {
			yield(nil, errUnknown)
			return
		}
		info := ev.TaskInfo()
		if !validateTaskInfo(info, seenTask, seenContext) {
			yield(nil, errUnknown)
			return
		}
		if seenTask == "" && info.TaskID != "" {
			seenTask = string(info.TaskID)
		}
		if seenContext == "" && info.ContextID != "" {
			seenContext = info.ContextID
		}
		if !yield(ev, nil) {
			return
		}
	}
}

func pollTask(ctx context.Context, c *a2aclient.Client, last *a2a.Task, yield func(a2a.Event, error) bool) {
	ticker := time.NewTicker(fallbackPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			yield(nil, ctx.Err())
			return
		case <-ticker.C:
		}
		next, err := c.GetTask(ctx, &a2a.GetTaskRequest{ID: last.ID})
		if err != nil || next == nil || !validateTaskInfo(next.TaskInfo(), string(last.ID), last.ContextID) {
			yield(nil, errUnknown)
			return
		}
		if next.Status.State == last.Status.State && len(next.Artifacts) == len(last.Artifacts) {
			continue
		}
		if !yieldUpdate(next, yield) || streamDoneState(next.Status.State) {
			return
		}
		last = next
	}
}

// yieldUpdate reports artifacts only once the task stops changing.
func yieldUpdate(t *a2a.Task, yield func(a2a.Event, error) bool) bool {
	if streamDoneState(t.Status.State) {
		for _, art := range t.Artifacts {
			if art != nil && !yield(&a2a.TaskArtifactUpdateEvent{TaskID: t.ID, ContextID: t.ContextID, Artifact: art, LastChunk: true}, nil) {
				return false
			}
		}
	}
	return yield(&a2a.TaskStatusUpdateEvent{TaskID: t.ID, ContextID: t.ContextID, Status: t.Status, Metadata: t.Metadata}, nil)
}

func streamDoneState(s a2a.TaskState) bool {
	switch s {
	case a2a.TaskStateCompleted, a2a.TaskStateFailed, a2a.TaskStateCanceled, a2a.TaskStateRejected, a2a.TaskStateInputRequired, a2a.TaskStateAuthRequired:
		return true
	default:
		return false
	}
}
