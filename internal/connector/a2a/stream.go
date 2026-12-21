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

		switch r.Operation {
		case "send", "input", "auth":
			msg, err := r.buildSendMessage()
			if err != nil {
				yield(nil, err)
				return
			}
			if streaming {
				forwardEvents(c.SendStreamingMessage(sctx, &a2a.SendMessageRequest{Message: msg}), r.TaskID, r.ContextID, yield)
				return
			}
			res, err := c.SendMessage(sctx, &a2a.SendMessageRequest{Message: msg})
			if err != nil || res == nil || !validateTaskInfo(res.TaskInfo(), r.TaskID, r.ContextID) {
				yield(nil, errUnknown)
				return
			}
			if !yield(res, nil) {
				return
			}
			if task, ok := res.(*a2a.Task); ok && !streamDoneState(task.Status.State) {
				pollTask(sctx, c, task, yield)
			}
		case "reconcile", "subscribe":
			if r.TaskID == "" {
				yield(nil, errUnknown)
				return
			}
			if streaming {
				forwardEvents(c.SubscribeToTask(sctx, &a2a.SubscribeToTaskRequest{ID: a2a.TaskID(r.TaskID)}), r.TaskID, r.ContextID, yield)
				return
			}
			task, err := c.GetTask(sctx, &a2a.GetTaskRequest{ID: a2a.TaskID(r.TaskID)})
			if err != nil || task == nil || !validateTaskInfo(task.TaskInfo(), r.TaskID, r.ContextID) {
				yield(nil, errUnknown)
				return
			}
			if !yield(task, nil) || streamDoneState(task.Status.State) {
				return
			}
			pollTask(sctx, c, task, yield)
		default:
			yield(nil, errUnknown)
		}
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
		if streamDoneState(next.Status.State) {
			for _, art := range next.Artifacts {
				if art == nil {
					continue
				}
				if !yield(&a2a.TaskArtifactUpdateEvent{TaskID: next.ID, ContextID: next.ContextID, Artifact: art, LastChunk: true}, nil) {
					return
				}
			}
		}
		if !yield(&a2a.TaskStatusUpdateEvent{TaskID: next.ID, ContextID: next.ContextID, Status: next.Status, Metadata: next.Metadata}, nil) {
			return
		}
		if streamDoneState(next.Status.State) {
			return
		}
		last = next
	}
}

func streamDoneState(s a2a.TaskState) bool {
	switch s {
	case a2a.TaskStateCompleted, a2a.TaskStateFailed, a2a.TaskStateCanceled, a2a.TaskStateRejected, a2a.TaskStateInputRequired, a2a.TaskStateAuthRequired:
		return true
	default:
		return false
	}
}
