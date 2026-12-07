package gateway

import (
	"context"
	"database/sql"
	"net/url"
	"strings"
	"testing"
	"time"
)

func listenDSN(t *testing.T, base, application string) string {
	t.Helper()
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("application_name", application)
	u.RawQuery = q.Encode()
	return u.String()
}

func startNotifier(t *testing.T, dsn string, fallback time.Duration) *pgNotifier {
	t.Helper()
	p := newPGNotifier(dsn, fallback)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { p.run(ctx); close(done) }()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	waitFor(t, "LISTEN connection", p.ListenerUp)
	return p
}

func takeWithin(t *testing.T, s *Subscription, d time.Duration) (Notification, bool) {
	t.Helper()
	select {
	case <-s.Ready():
		return s.Take()
	case <-time.After(d):
		return Notification{}, false
	}
}

func TestSessionNotifyIsPublishedOnlyAtCommit(t *testing.T) {
	f := newPostgresFixture(t)
	p := startNotifier(t, f.config.DatabaseURL, time.Hour)
	key := SessionKey{SessionKindNode, "notify-commit-node"}
	sub := p.Subscribe(key, "")
	defer sub.Close()
	other := p.Subscribe(SessionKey{SessionKindNode, "someone-else"}, "")
	defer other.Close()
	ctx := context.Background()
	db, err := sql.Open("postgres", f.config.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Notify(ctx, tx, Notification{Key: key, Reason: WakeWork}); err != nil {
		t.Fatal(err)
	}
	if _, ok := takeWithin(t, sub, 300*time.Millisecond); ok {
		t.Fatal("notification was published before the transaction committed")
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	n, ok := takeWithin(t, sub, 3*time.Second)
	if !ok || n.Reason != WakeWork || n.Key != key {
		t.Fatalf("committed notification = %v %v", n, ok)
	}
	if _, ok := takeWithin(t, other, 100*time.Millisecond); ok {
		t.Fatal("notification reached another identity")
	}

	tx, err = db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := NotifyTx(ctx, tx, Notification{Key: key, Reason: WakeLease}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if _, ok := takeWithin(t, sub, 300*time.Millisecond); ok {
		t.Fatal("rolled back notification was delivered")
	}
	if err := NotifyTx(ctx, db, Notification{Key: key, Reason: WakeRecheck}); err == nil {
		t.Fatal("recheck must not be sendable")
	}
}

func TestSessionNotifyReachesOtherInstancesAndSkipsOwnReplacement(t *testing.T) {
	f := newPostgresFixture(t)
	a := startNotifier(t, f.config.DatabaseURL, time.Hour)
	b := startNotifier(t, f.config.DatabaseURL, time.Hour)
	key := SessionKey{SessionKindModelProvider, "notify-provider"}
	subA, subB := a.Subscribe(key, "sess-1"), b.Subscribe(key, "sess-1")
	defer subA.Close()
	defer subB.Close()
	db, err := sql.Open("postgres", f.config.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := a.Notify(context.Background(), db, Notification{Key: key, SessionID: "sess-1", Reason: WakeReplaced}); err != nil {
		t.Fatal(err)
	}
	if n, ok := takeWithin(t, subB, 3*time.Second); !ok || n.Reason != WakeReplaced {
		t.Fatalf("other instance got %v %v", n, ok)
	}
	if _, ok := takeWithin(t, subA, 300*time.Millisecond); ok {
		t.Fatal("the sending instance replaced its own new transport")
	}
	if err := a.Notify(context.Background(), db, Notification{Key: key, SessionID: "sess-1", Reason: WakeCall}); err != nil {
		t.Fatal(err)
	}
	for name, sub := range map[string]*Subscription{"sender": subA, "other": subB} {
		if n, ok := takeWithin(t, sub, 3*time.Second); !ok || n.Reason != WakeCall {
			t.Fatalf("%s instance got %v %v", name, n, ok)
		}
	}
}

// When LISTEN is down every waiter re-reads its state on a short period, and
// notifications work again after the listener reconnects.
func TestSessionNotifyFallsBackToPollingWhileListenIsDown(t *testing.T) {
	f := newPostgresFixture(t)
	app := "corgi-notify-fallback"
	p := startNotifier(t, listenDSN(t, f.config.DatabaseURL, app), 50*time.Millisecond)
	key := SessionKey{SessionKindNode, "notify-fallback-node"}
	sub := p.Subscribe(key, "s")
	defer sub.Close()
	admin, err := sql.Open("postgres", f.config.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	ctx := context.Background()
	var killed int
	if err := admin.QueryRowContext(ctx, `SELECT count(*) FROM (
		SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE application_name=$1) AS t`, app).Scan(&killed); err != nil || killed == 0 {
		t.Fatalf("terminate the LISTEN backend: %d %v", killed, err)
	}
	waitFor(t, "listener to notice the loss", func() bool { return !p.ListenerUp() })
	// Down: the waiter is woken for a recheck on a short period, repeatedly.
	rechecks := 0
	for deadline := time.Now().Add(900 * time.Millisecond); rechecks < 3 && time.Now().Before(deadline); {
		if n, ok := takeWithin(t, sub, 200*time.Millisecond); ok {
			if n.Reason != WakeRecheck {
				t.Fatalf("fallback reason = %q", n.Reason)
			}
			rechecks++
		}
	}
	if rechecks < 3 {
		t.Fatalf("got %d rechecks while LISTEN was down", rechecks)
	}
	waitFor(t, "listener to reconnect", p.ListenerUp)
	// A notification sent after the reconnect is delivered normally.
	for drained := false; !drained; {
		_, drained = func() (Notification, bool) {
			_, ok := takeWithin(t, sub, 200*time.Millisecond)
			return Notification{}, !ok
		}()
	}
	if err := NotifyTx(ctx, admin, Notification{Key: key, SessionID: "s", Reason: WakeLease}); err != nil {
		t.Fatal(err)
	}
	if n, ok := takeWithin(t, sub, 3*time.Second); !ok || n.Reason != WakeLease {
		t.Fatalf("after reconnect got %v %v", n, ok)
	}
}

func TestGatewayWiresSessionNotifierAndMetrics(t *testing.T) {
	f := newPostgresFixture(t)
	ctx := context.Background()
	g, err := OpenWithMetrics(ctx, f.config, AdminConfig{})
	if err != nil {
		t.Fatal(err)
	}
	closed := false
	defer func() {
		if !closed {
			g.Close()
		}
	}()
	waitFor(t, "gateway LISTEN connection", g.sessions.listener.ListenerUp)
	key := SessionKey{SessionKindNode, "wired-node"}
	sub := g.sessions.Notifier().Subscribe(key, "")
	defer sub.Close()
	if err := g.sessions.Notifier().Notify(ctx, g.db, Notification{Key: key, Reason: WakePolicy}); err != nil {
		t.Fatal(err)
	}
	if n, ok := takeWithin(t, sub, 3*time.Second); !ok || n.Reason != WakePolicy {
		t.Fatalf("gateway notifier got %v %v", n, ok)
	}
	var out metricText
	g.sessions.metrics.write(&out)
	if !strings.Contains(out.String(), "\ncorgi_gateway_notify_listener_up 1\n") {
		t.Error("listener gauge is not 1")
	}
	if err := g.Close(); err != nil {
		t.Fatal(err)
	}
	closed = true
}
