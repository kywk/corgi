package outbound

import (
	"sync"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/scheduler"
)

func TestAttemptReleaseOwnership(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		name := "expiry"
		if cancel {
			name = "cancel"
		}
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			h, eng, _, _ := setupTestHub(t, time.Second, time.Second)
			agent := scheduler.AgentKey{WorkspaceID: "ws", ProjectID: "pub", AgentID: "w", Role: "worker"}
			task := eng.addTask("ws", "consumer", "task", "w", nil)
			att, err := eng.StartAttempt(ctx, task.TaskKey, "pub", "w", time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			release := func(key scheduler.TaskKey) {
				if cancel {
					_ = h.CancelTask(ctx, key, agent, att.AttemptID)
					return
				}
				_ = h.ReleaseAttempt(ctx, key, agent, att.AttemptID)
			}
			register := func(session string) {
				t.Helper()
				reg := Frame{FrameType: FrameRegister, Payload: makeAgentCardPayload("worker", "worker", "fast", 2, 2, nil)}
				if h.ProcessFrame(ctx, agent, session, reg).FrameType != FrameAck {
					t.Fatal("register")
				}
				for range 2 {
					if _, err := h.ClaimSlot(ctx, "ws", "pub", "w"); err != nil {
						t.Fatal(err)
					}
				}
			}
			check := func(want int) {
				t.Helper()
				st, online, err := h.RuntimeState(ctx, "ws", "pub", "w")
				if err != nil || !online || st.AvailableSlots != want {
					t.Errorf("slots=%d want %d err=%v", st.AvailableSlots, want, err)
				}
			}
			register("gw1:old")
			if err := h.storeAttemptMeta(ctx, att, "pub", "gw1:old"); err != nil {
				t.Fatal(err)
			}
			register("gw2:new")
			release(task.TaskKey)
			check(0)
			att.AttemptID = "next"
			if err := h.storeAttemptMeta(ctx, att, "pub", "gw2:new"); err != nil {
				t.Fatal(err)
			}
			wrong := task.TaskKey
			wrong.ProjectID = "other"
			release(wrong)
			check(0)
			var wg sync.WaitGroup
			for range 8 {
				wg.Go(func() { release(task.TaskKey) })
			}
			wg.Wait()
			if cancel {
				check(0)
			} else {
				check(1)
			}
		})
	}
}

func TestLongPollReregisterDoesNotReleaseNewSlot(t *testing.T) {
	h, eng, _, _ := setupTestHub(t, time.Second, time.Second)
	ctx := t.Context()
	agent := scheduler.AgentKey{WorkspaceID: "ws", ProjectID: "pub", AgentID: "w", Role: "worker"}
	register := func() string {
		t.Helper()
		reg := Frame{FrameType: FrameRegister, Payload: makeAgentCardPayload("worker", "worker", "fast", 1, 1, nil)}
		if h.ProcessFrame(ctx, agent, "lp:w", reg).FrameType != FrameAck {
			t.Fatal("register")
		}
		session, err := h.ClaimSlot(ctx, "ws", "pub", "w")
		if err != nil {
			t.Fatal(err)
		}
		return session
	}
	old := register()
	task := eng.addTask("ws", "consumer", "task", "w", nil)
	att, err := eng.StartAttempt(ctx, task.TaskKey, "pub", "w", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.storeAttemptMeta(ctx, att, "pub", old); err != nil {
		t.Fatal(err)
	}
	register()
	_ = h.CancelTask(ctx, task.TaskKey, agent, att.AttemptID)
	if _, err := h.ClaimSlot(ctx, "ws", "pub", "w"); err == nil {
		t.Fatal("stale LP cancel freed new slot")
	}
}
