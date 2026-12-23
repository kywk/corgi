package governance

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/catalog"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/testdb"
)

func TestDualReview(t *testing.T) {
	r := DualReview{Status: "pending", RequestedBy: "admin-1"}
	for _, actor := range []string{"admin-1", " ", " admin-1"} {
		if _, err := r.Decide(actor, true); err != ErrReview {
			t.Fatalf("review by %q: %v", actor, err)
		}
	}
	approved, err := r.Decide("admin-2", true)
	if err != nil || approved.Status != "approved" || approved.ReviewedBy != "admin-2" {
		t.Fatalf("%+v %v", approved, err)
	}
}

func TestActionValidation(t *testing.T) {
	for _, a := range []string{ActionPublish, ActionEnable, ActionDisable} {
		if !validAction(a) {
			t.Fatalf("expected valid action %q", a)
		}
	}
	if validAction("delete") {
		t.Fatal("accepted invalid action")
	}
	s := Store{}
	if err := s.SubmitAction(context.Background(), Target{}, Submission{ID: "r1", Actor: "a1", Action: "bogus"}); !errors.Is(err, ErrTransition) {
		t.Fatalf("expected ErrTransition, got %v", err)
	}
}

func TestPublishEnableDisableDualReview(t *testing.T) {
	ctx := t.Context()
	db, err := database.Open(ctx, testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	ids := identity.New(db)
	if err := ids.PutWorkspace(ctx, identity.Workspace{ID: "w", Name: "W", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	cat := catalog.Store{Pool: db}
	q := catalog.Scope{WorkspaceID: "w", ProjectID: "p"}
	if err := cat.CreateProject(ctx, catalog.Project{Scope: q, Slug: "proj", Name: "Project", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := cat.CreateUpstreamAgent(ctx, catalog.UpstreamAgent{
		Agent: catalog.Agent{Scope: q, AgentID: "agt", Name: "Agent"}, Alias: "demo", ConnectionMode: "outbound",
	}); err != nil {
		t.Fatal(err)
	}
	for _, actor := range []string{"req", "rev"} {
		if err := ids.CreateAdmin(ctx, identity.AdminUser{ID: actor, Login: actor, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}

	gov := Store{Pool: db}
	target := Target{WorkspaceID: "w", ProjectID: "p", Alias: "demo", Revision: 1}
	isEnabled := func() bool {
		var on bool
		if err := db.QueryRow(ctx, `SELECT enabled FROM catalog_published_targets WHERE workspace_id='w' AND project_id='p' AND alias='demo'`).Scan(&on); err != nil {
			t.Fatal(err)
		}
		return on
	}

	// Rejecting publish keeps target disabled.
	if err := gov.Submit(ctx, target, "rev-rej", "req"); err != nil {
		t.Fatal(err)
	}
	if err := gov.Review(ctx, target, Decision{ID: "rev-rej", Actor: "req", Approve: true}); !errors.Is(err, ErrReview) {
		t.Fatalf("expected self-review ErrReview, got %v", err)
	}
	if err := gov.Review(ctx, target, Decision{ID: "rev-rej", Actor: "rev"}); err != nil {
		t.Fatal(err)
	}
	if isEnabled() {
		t.Fatal("target enabled after rejection")
	}

	// Approving publish enables target atomically.
	if err := gov.SubmitAction(ctx, target, Submission{ID: "rev-pub", Actor: "req", Action: ActionPublish, Reason: "ready"}); err != nil {
		t.Fatal(err)
	}
	if err := gov.Review(ctx, target, Decision{ID: "rev-pub", Actor: "rev", Approve: true, Reason: "checked"}); err != nil {
		t.Fatal(err)
	}
	if !isEnabled() {
		t.Fatal("target not enabled after publish approval")
	}

	// Disable via dual review sets enabled=false atomically.
	if err := gov.SubmitAction(ctx, target, Submission{ID: "rev-dis", Actor: "req", Action: ActionDisable}); err != nil {
		t.Fatal(err)
	}
	if err := gov.Review(ctx, target, Decision{ID: "rev-dis", Actor: "rev", Approve: true}); err != nil {
		t.Fatal(err)
	}
	if isEnabled() {
		t.Fatal("target still enabled after disable approval")
	}

	// Enable via dual review sets enabled=true atomically.
	if err := gov.SubmitAction(ctx, target, Submission{ID: "rev-en", Actor: "req", Action: ActionEnable}); err != nil {
		t.Fatal(err)
	}
	if err := gov.Review(ctx, target, Decision{ID: "rev-en", Actor: "rev", Approve: true}); err != nil {
		t.Fatal(err)
	}
	if !isEnabled() {
		t.Fatal("target not enabled after enable approval")
	}

	logs, err := gov.AuditLogs(ctx, "w", "p", 20)
	if err != nil || len(logs) < 9 {
		t.Fatalf("expected audit logs, got len=%d err=%v", len(logs), err)
	}

	reviews, err := gov.ListReviews(ctx, "w", "p")
	if err != nil || len(reviews) != 4 {
		t.Fatalf("expected 4 reviews, got %+v err=%v", reviews, err)
	}
	if reviews[0].Request.TargetType != "upstreamAgent" || reviews[0].Request.TargetID != "agt" || reviews[0].RequestedBy != "req" {
		t.Fatalf("unexpected review item: %+v", reviews[0])
	}

	pub := reviews[slices.IndexFunc(reviews, func(r ReleaseReview) bool { return r.ReviewID == "rev-pub" })]
	if pub.Request.Reason != "ready" || pub.Decision != "checked" || pub.ReviewedBy != "rev" || pub.ReviewedAt == nil || pub.RequestedAt.IsZero() {
		t.Fatalf("review reasons are lost: %+v", pub)
	}
	loaded, reqRaw, err := gov.LoadReview(ctx, "w", "p", "rev-pub")
	if err != nil || loaded.Alias != "demo" || loaded.Action != ActionPublish || loaded.ReviewedBy != "rev" || loaded.Status != "approved" {
		t.Fatalf("LoadReview: %+v err=%v", loaded, err)
	}
	var decoded struct {
		TargetType string `json:"targetType"`
		TargetID   string `json:"targetId"`
		Action     string `json:"action"`
		Revision   int64  `json:"revision"`
	}
	if err := json.Unmarshal(reqRaw, &decoded); err != nil || decoded.TargetType != "upstreamAgent" || decoded.TargetID != "agt" || decoded.Action != ActionPublish || decoded.Revision != 1 {
		t.Fatalf("unexpected LoadReview request json: %s err=%v", reqRaw, err)
	}
	if _, _, err := gov.LoadReview(ctx, "w", "p", "missing"); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("expected ErrNoRows for missing review, got %v", err)
	}

	// A rejected draft advances with the next edit, so its old revision cannot be submitted again.
	if err := cat.CreateUpstreamAgent(ctx, catalog.UpstreamAgent{
		Agent: catalog.Agent{Scope: q, AgentID: "agt2", Name: "Agent 2"}, Alias: "demo2", ConnectionMode: "outbound",
	}); err != nil {
		t.Fatal(err)
	}
	target2 := Target{WorkspaceID: "w", ProjectID: "p", Alias: "demo2", Revision: 1}
	if err := gov.Submit(ctx, target2, "rev-stale", "req"); err != nil {
		t.Fatal(err)
	}
	if err := gov.Review(ctx, target2, Decision{ID: "rev-stale", Actor: "rev"}); err != nil {
		t.Fatal(err)
	}
	newName := "Agent 2 v2"
	if _, err := cat.UpdateUpstreamAgent(ctx, catalog.UpstreamAgentUpdate{Scope: q, AgentID: "agt2", ExpectedVersion: 1, Name: &newName}); err != nil {
		t.Fatal(err)
	}
	if err := gov.Submit(ctx, target2, "rev-again", "req"); !errors.Is(err, ErrTransition) {
		t.Fatalf("expected ErrTransition on stale revision, got %v", err)
	}
}

func TestPublicationEvents(t *testing.T) {
	p := newPublishing(t)
	p.direct("a", "https://a.example")
	p.decide("a", 1, ActionPublish)
	p.must(p.gov.SubmitAction(t.Context(), p.target("a", 1), Submission{ID: "no", Actor: "req", Action: ActionDisable}))
	p.must(p.gov.Review(t.Context(), p.target("a", 1), Decision{ID: "no", Actor: "rev"})) // A rejection changes nothing.
	next := p.edit(catalog.UpstreamAgentUpdate{AgentID: "a", AgentCard: json.RawMessage(`{"name":"a","version":"2"}`)})
	p.decide("a", next, ActionPublish)
	p.decide("a", next, ActionDisable)
	p.must(p.gov.Transition(t.Context(), p.target("a", next), "rev", Enabled))
	p.must(p.gov.Transition(t.Context(), p.target("a", next), "rev", Enabled)) // Already enabled.
	rows, err := p.cat.Pool.Query(t.Context(), `SELECT concat_ws(' ',event_type,payload->'subject'->>'alias',payload->'data'->>'revision',payload->'data'->>'enabled') FROM events_event_outbox ORDER BY payload->>'occurredAt'`)
	p.must(err)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	p.must(err)
	want := []string{"publication.changed a 1 true", "publication.changed a 2 true", "publication.changed a 2 false", "publication.changed a 2 true"}
	if !slices.Equal(got, want) {
		t.Fatalf("events = %q", got)
	}
}
