package gateway

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestReplacementPublisherCoalescesPerSession(t *testing.T) {
	var mu sync.Mutex
	var got []Notification
	pub := newReplacementPublisher(func(_ context.Context, n Notification) error {
		mu.Lock()
		got = append(got, n)
		mu.Unlock()
		return nil
	})
	n := Notification{Key: SessionKey{SessionKindNode, "n1"}, SessionID: "s1", Reason: WakeReplaced}
	// Enqueue before the worker runs: the three announcements of one session coalesce.
	pub.enqueue(n)
	pub.enqueue(n)
	pub.enqueue(n)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { pub.run(ctx); close(done) }()
	deadline := time.Now().Add(2 * time.Second)
	for {
		mu.Lock()
		l := len(got)
		mu.Unlock()
		if l > 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 {
		t.Fatalf("published %d announcements, want 1", len(got))
	}
}

func TestSessionExpireDueThrottles(t *testing.T) {
	g := &Gateway{}
	if !g.sessionExpireDue() {
		t.Fatal("first call must be due")
	}
	if g.sessionExpireDue() {
		t.Fatal("second call within the interval must not be due")
	}
	g.sessionExpireAt.Store(time.Now().Add(-2 * sessionExpireEvery).UnixNano())
	if !g.sessionExpireDue() {
		t.Fatal("call after the interval must be due")
	}
}
