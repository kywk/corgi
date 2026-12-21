package dispatch

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/whippet/corgi/internal/scheduler"
	"github.com/whippet/corgi/internal/scheduler/outbound"
)

type waitStore struct {
	Store
	states           []ChildState
	reads, snapshots int
}

func (s *waitStore) GetTaskState(context.Context, scheduler.TaskKey) (ChildState, error) {
	state := s.states[min(s.reads, len(s.states)-1)]
	s.reads++
	return state, nil
}

func (s *waitStore) GetTaskSnapshot(context.Context, scheduler.TaskKey) (ChildTaskSnapshot, error) {
	s.snapshots++
	state := s.states[min(s.reads-1, len(s.states)-1)]
	return ChildTaskSnapshot{Task: scheduler.Task{Status: state.Status, Version: state.Version}}, nil
}

func TestWaitForChildQueryCount(t *testing.T) {
	for _, status := range []scheduler.Status{scheduler.InputRequired, scheduler.Canceled, scheduler.Completed} {
		t.Run(string(status), func(t *testing.T) {
			events := make(chan outbound.TaskEvent, 102)
			for range 100 {
				events <- outbound.TaskEvent{Status: string(scheduler.Working)}
			}
			events <- outbound.TaskEvent{Status: string(status)}
			events <- outbound.TaskEvent{Final: true}
			store := &waitStore{states: []ChildState{{scheduler.Working, 1}, {status, 2}}}
			svc := Service{store: store, pollInterval: time.Hour}
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			snap, err := svc.waitForChild(ctx, scheduler.TaskKey{}, &childSubscription{events: events})
			if err != nil || snap.Task.Status != status || len(events) != 1 {
				t.Fatalf("status=%s remaining=%d err=%v", snap.Task.Status, len(events), err)
			}
			// Previously the initial read and each of 101 wakeups loaded a snapshot.
			if store.reads != 3 || store.snapshots != 1 {
				t.Fatalf("state=%d snapshots=%d", store.reads, store.snapshots)
			}
		})
	}
}

func TestWaitForChildRechecksSupplementAndLostEvent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &waitStore{states: []ChildState{
			{scheduler.Working, 1}, {scheduler.InputRequired, 2}, {scheduler.Submitted, 3},
			{scheduler.Working, 4}, {scheduler.Canceled, 5},
		}}
		events := make(chan outbound.TaskEvent, 1)
		events <- outbound.TaskEvent{TaskID: "child"}
		svc := Service{store: store, pollInterval: time.Second}
		start := time.Now()
		snap, err := svc.waitForChild(t.Context(), scheduler.TaskKey{TaskID: "child"}, &childSubscription{events: events})
		if err != nil || snap.Task.Status != scheduler.Canceled || time.Since(start) != time.Second {
			t.Fatalf("status=%s elapsed=%v err=%v", snap.Task.Status, time.Since(start), err)
		}
		if store.reads != 6 || store.snapshots != 2 {
			t.Fatalf("state=%d snapshots=%d", store.reads, store.snapshots)
		}
	})
}

type waitHub struct {
	OutboundHub
	attempts, closed int
}

func (h *waitHub) SubscribeTaskEvents(context.Context, string) (<-chan outbound.TaskEvent, func(), error) {
	h.attempts++
	if h.attempts == 2 {
		return nil, nil, errors.New("offline")
	}
	events := make(chan outbound.TaskEvent)
	if h.attempts == 1 {
		close(events)
	}
	return events, func() { h.closed++ }, nil
}

func TestWaitForChildReconnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub := &waitHub{}
		sub := &childSubscription{hub: hub}
		sub.subscribe(t.Context())
		store := &waitStore{states: []ChildState{{scheduler.Working, 1}, {scheduler.Working, 1}, {scheduler.Working, 1}, {scheduler.Completed, 2}}}
		svc := Service{store: store, pollInterval: time.Hour}
		start := time.Now()
		_, err := svc.waitForChild(t.Context(), scheduler.TaskKey{}, sub)
		sub.close()
		if err != nil || time.Since(start) != 750*time.Millisecond || hub.attempts != 3 || hub.closed != 2 {
			t.Fatalf("elapsed=%v attempts=%d closed=%d err=%v", time.Since(start), hub.attempts, hub.closed, err)
		}
	})
}

func TestWaitForChildContextCanceled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(time.Second, cancel)
		store := &waitStore{states: []ChildState{{scheduler.Working, 1}}}
		svc := Service{store: store, pollInterval: time.Hour}
		_, err := svc.waitForChild(ctx, scheduler.TaskKey{}, &childSubscription{})
		if !errors.Is(err, context.Canceled) || store.snapshots != 0 || store.reads != 1 {
			t.Fatalf("state=%d snapshots=%d err=%v", store.reads, store.snapshots, err)
		}
	})
}
