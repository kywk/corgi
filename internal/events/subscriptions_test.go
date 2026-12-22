package events

import (
	"errors"
	"testing"

	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/platform/httpkit"
	"github.com/whippet/corgi/internal/testdb"
)

func TestListProjectsKeepsScopeAndOrder(t *testing.T) {
	ctx := t.Context()
	db, err := database.Open(ctx, testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`INSERT INTO identity_workspaces(workspace_id,name) VALUES('w1','a'),('w2','b')`,
		`INSERT INTO catalog_projects(workspace_id,project_id,slug,name) SELECT w,p,'slug-'||p,p FROM (VALUES('w1','p1'),('w1','p2'),('w2','p3')) x(w,p)`,
		`INSERT INTO events_event_subscriptions(workspace_id,project_id,subscription_id,endpoint,secret_ref) SELECT w,p,p||s,'https://example.org','ref' FROM (VALUES('w1','p1'),('w1','p2'),('w2','p3')) x(w,p),(VALUES('-b'),('-a')) y(s)`,
		`INSERT INTO events_subscription_types SELECT workspace_id,project_id,subscription_id,'key.idle' FROM events_event_subscriptions`,
	} {
		if _, err := db.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	// The mismatched pair must not leak p3 through another workspace.
	got, err := Store{Pool: db}.ListProjects(ctx, []ProjectRef{{"w1", "p2"}, {"w1", "p1"}, {"w1", "p3"}})
	if err != nil {
		t.Fatal(err)
	}
	ids := ""
	for _, s := range got {
		ids += s.ID + " "
		if len(s.EventTypes) != 1 || s.EventTypes[0] != "key.idle" {
			t.Fatalf("%+v", s)
		}
	}
	if ids != "p2-a p2-b p1-a p1-b " {
		t.Fatal(ids)
	}
	if got, err := (Store{Pool: db}).ListProjects(ctx, nil); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
}

func TestDisabledSubscriptionSkipsReachability(t *testing.T) {
	sub := EventSubscription{Endpoint: "https://127.0.0.1", Enabled: true}
	if err := sub.checkEndpoint(t.Context()); !errors.Is(err, ErrEndpoint) || !errors.Is(err, httpkit.ErrBlocked) {
		t.Fatal(err)
	}
	sub.Enabled = false
	if err := sub.checkEndpoint(t.Context()); err != nil {
		t.Fatal(err)
	}
	sub.Endpoint = "http://example.org"
	if err := sub.checkEndpoint(t.Context()); !errors.Is(err, ErrEndpoint) {
		t.Fatal(err)
	}
}
