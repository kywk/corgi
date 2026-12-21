package dispatch

import (
	"context"
	"time"

	"github.com/whippet/corgi/internal/scheduler"
	"github.com/whippet/corgi/internal/scheduler/outbound"
)

type ChildState struct {
	Status  scheduler.Status
	Version int64
}

func (s pgStore) GetTaskState(ctx context.Context, key scheduler.TaskKey) (ChildState, error) {
	var state ChildState
	err := s.pool.QueryRow(ctx, `SELECT status, version FROM scheduler_tasks
 WHERE workspace_id = $1 AND project_id = $2 AND task_id = $3`,
		key.WorkspaceID, key.ProjectID, key.TaskID).Scan(&state.Status, &state.Version)
	return state, err
}

type childSubscription struct {
	hub    OutboundHub
	id     string
	events <-chan outbound.TaskEvent
	cancel func()
	retry  <-chan time.Time
	delay  time.Duration
}

func (sub *childSubscription) close() {
	if sub.cancel != nil {
		sub.cancel()
	}
	sub.events, sub.cancel = nil, nil
}

func (sub *childSubscription) reconnect() {
	sub.close()
	sub.delay = min(5*time.Second, max(250*time.Millisecond, 2*sub.delay))
	sub.retry = time.After(sub.delay)
}

func (sub *childSubscription) subscribe(ctx context.Context) {
	if sub.hub == nil {
		return
	}
	sub.retry = nil
	events, cancel, err := sub.hub.SubscribeTaskEvents(ctx, sub.id)
	if err != nil {
		sub.reconnect()
		return
	}
	sub.events, sub.cancel = events, cancel
}

// Progress must not postpone reconciliation if the final notification was lost.
func (sub *childSubscription) wait(ctx context.Context, tick <-chan time.Time) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick:
			return nil
		case <-sub.retry:
			sub.subscribe(ctx)
			return nil
		case ev, ok := <-sub.events:
			if !ok {
				sub.reconnect()
				return nil
			}
			sub.delay = 0
			// The hub publishes a task-only hint on both edges of a notification gap.
			if ev.Final || isChildReady(scheduler.Status(ev.Status)) || (ev.Status == "" && ev.Artifact == nil) {
				return nil
			}
		}
	}
}

func (s *Service) waitForChild(ctx context.Context, key scheduler.TaskKey, sub *childSubscription) (ChildTaskSnapshot, error) {
	ticker := time.NewTicker(s.pollInterval)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return ChildTaskSnapshot{}, err
		}
		state, err := s.store.GetTaskState(ctx, key)
		if err != nil {
			return ChildTaskSnapshot{}, err
		}
		if isChildReady(state.Status) {
			snap, err := s.store.GetTaskSnapshot(ctx, key)
			if err != nil {
				return ChildTaskSnapshot{}, err
			}
			// Snapshot fields come from separate queries. A supplement can resume
			// the task between reads, invalidating even a matching snapshot header.
			after, err := s.store.GetTaskState(ctx, key)
			if err != nil {
				return ChildTaskSnapshot{}, err
			}
			if after == state && snap.Task.Version == state.Version && snap.Task.Status == state.Status {
				return snap, nil
			}
			continue
		}
		if err := sub.wait(ctx, ticker.C); err != nil {
			return ChildTaskSnapshot{}, err
		}
	}
}
