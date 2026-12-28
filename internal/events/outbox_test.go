package events

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/testdb"
)

func openStore(t *testing.T) (Store, *pgxpool.Pool) {
	t.Helper()
	db, err := database.Open(t.Context(), testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	for _, q := range []string{
		`INSERT INTO identity_workspaces(workspace_id,name) VALUES('w','W')`,
		`INSERT INTO catalog_projects(workspace_id,project_id,slug,name) VALUES('w','p','p','P'),('w','q','q','Q')`,
		`INSERT INTO events_event_subscriptions(workspace_id,project_id,subscription_id,endpoint,secret_ref,enabled)
 VALUES('w','p','on','https://example.org/hook','ref',true),('w','p','off','https://example.org','ref',false),('w','q','other','https://example.org','ref',true)`,
		`INSERT INTO events_subscription_types SELECT workspace_id,project_id,subscription_id,'task.done' FROM events_event_subscriptions`,
	} {
		if _, err := db.Exec(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	return Store{Pool: db}, db
}

func enqueue(t *testing.T, db *pgxpool.Pool, e Event) error {
	t.Helper()
	return pgx.BeginFunc(t.Context(), db, func(tx pgx.Tx) error { return EnqueueTx(t.Context(), tx, e) })
}

func TestDeliveryLeaseRetryAndCompletion(t *testing.T) {
	s, db := openStore(t)
	ctx := t.Context()
	if err := enqueue(t, db, Event{WorkspaceID: "w", ProjectID: "p", Type: "task.done"}); err == nil {
		t.Fatal("accepted an event without an ID")
	}
	for _, e := range []Event{
		{WorkspaceID: "w", ProjectID: "p", ID: "1", Type: "task.done", Subject: []byte(`{}`), Data: []byte(`{}`)},
		{WorkspaceID: "w", ProjectID: "p", ID: "2", Type: "ignored", Subject: []byte(`{}`), Data: []byte(`{}`)},
	} {
		if err := enqueue(t, db, e); err != nil {
			t.Fatal(err)
		}
	}
	claim := func(want int) []delivery {
		t.Helper()
		jobs, err := s.claim(ctx, 10)
		if err != nil || len(jobs) != want {
			t.Fatalf("claimed %+v, want %d: %v", jobs, want, err)
		}
		return jobs
	}
	expire := func() {
		t.Helper()
		if _, err := db.Exec(ctx, "UPDATE events_event_deliveries SET next_attempt_at=now()"); err != nil {
			t.Fatal(err)
		}
	}
	// Only the enabled subscriber in the same project and event type receives it.
	stale := claim(1)[0]
	if stale.Subscription != "on" || stale.EventID != "1" || stale.Attempts != 1 {
		t.Fatalf("%+v", stale)
	}
	claim(0) // leased
	expire()
	retry := claim(1)[0]
	if retry.Attempts != 2 {
		t.Fatalf("%+v", retry)
	}
	// A completion from the expired lease must not settle the newer claim.
	if err := s.finish(ctx, stale, result{status: 204}); err != nil {
		t.Fatal(err)
	}
	expire()
	last := claim(1)[0]
	if err := s.finish(ctx, last, result{failure: "HTTP 503", status: 503, delay: time.Hour}); err != nil {
		t.Fatal(err)
	}
	claim(0) // waiting for the retry delay
	expire()
	if err := s.finish(ctx, claim(1)[0], result{status: 204}); err != nil {
		t.Fatal(err)
	}
	expire()
	claim(0)
	var delivered bool
	var failure *string
	if err := db.QueryRow(ctx, "SELECT delivered_at IS NOT NULL,last_error FROM events_event_deliveries").Scan(&delivered, &failure); err != nil || !delivered || failure != nil {
		t.Fatal(delivered, failure, err)
	}
}

func TestSubscriptionUpdateAndDeleteStayInScope(t *testing.T) {
	s, db := openStore(t)
	ctx := t.Context()
	if err := enqueue(t, db, Event{WorkspaceID: "w", ProjectID: "p", ID: "1", Type: "task.done", Subject: []byte(`{}`), Data: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.claim(ctx, 1); err != nil {
		t.Fatal(err)
	}
	actor, err := s.Get(ctx, "w", "p", "on")
	if err != nil {
		t.Fatal(err)
	}
	actor.ProjectID, actor.Enabled = "q", false
	if err := s.Update(ctx, actor); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal("updated through another project:", err)
	}
	for _, bad := range []EventSubscription{{}, {WorkspaceID: "w", ProjectID: "p", ID: "on", SecretRef: "x", EventTypes: []string{" "}}} {
		if s.Update(ctx, bad) == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
	if err := s.Delete(ctx, "w", "q", "on"); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal("deleted through another project:", err)
	}
	if err := s.Delete(ctx, "w", "p", "on"); err != nil {
		t.Fatal(err)
	}
	got, err := s.List(ctx, "w", "p")
	if err != nil || !slices.EqualFunc(got, []string{"off"}, func(e EventSubscription, id string) bool { return e.ID == id }) {
		t.Fatal(got, err)
	}
}
