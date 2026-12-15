package integration

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"
)

const keyReviewExample = "../examples/embedded/key-review.json"

func TestGA12PeriodicKeyReview(t *testing.T) {
	cfg := governanceTestConfig(t)
	cfg.HeartbeatInterval, cfg.LeaseTTL = time.Hour, 3*time.Hour
	setup := governanceTestGateway(t, cfg, "", "ga12-setup")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	first := setupGovernanceKey(t, ctx, setup)
	p := project{id: first.Key.Grants[0].ProjectID, workspace: governanceWorkspace}
	admin := api{base: setup, client: http.DefaultClient}
	due := first.Key.LineageID
	overdue := admin.issueKey(t, "ga12-overdue", p).Key.LineageID
	db, err := sql.Open("postgres", cfg.DatabaseURL)
	if err != nil {
		t.Fatal("open review fixture database")
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.ExecContext(ctx, `UPDATE gateway_key_lineages SET created_at=clock_timestamp()-CASE
		WHEN lineage_id=$1 THEN interval '170 days' ELSE interval '195 days' END WHERE lineage_id IN ($1,$2)`, due, overdue); err != nil {
		t.Fatal("set issuance times for due and overdue fixtures")
	}

	events := make(chan keyTransitionEvent, 4)
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var event keyTransitionEvent
		if json.NewDecoder(r.Body).Decode(&event) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		select {
		case events <- event:
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	t.Cleanup(receiver.Close)
	ga10API(t, ctx, setup, http.MethodPut, "/v1/admin/event-subscriptions/ga12-review-receiver", object{
		"url": receiver.URL, "event_types": []string{"review.due", "review.overdue"}, "enabled": true,
	}, 200, nil)

	cfg.HeartbeatInterval, cfg.LeaseTTL = time.Second, 3*time.Second
	base := governanceTestGateway(t, cfg, os.Getenv("GATEWAY_TEST_KEY_REVIEW_ADMIN_DIR"), "ga12-manager")
	peer := governanceTestGateway(t, cfg, "", "ga12-peer")
	expected := map[string]string{"review.due": due, "review.overdue": overdue}
	for len(expected) > 0 {
		select {
		case event := <-events:
			if event.ID == "" || event.Version != 1 || event.ProjectID != "" ||
				event.WorkspaceID != governanceWorkspace || event.Subject.Kind != "key_review" ||
				event.Subject.LineageID != expected[event.Type] || event.Subject.ID == "" || event.Data["review_id"] != event.Subject.ID {
				t.Fatal("review notification differs from the v1 envelope")
			}
			var list struct {
				Reviews []struct {
					ID    string
					DueAt string `json:"due_at"`
				}
			}
			status := "due"
			if event.Type == "review.overdue" {
				status = "overdue"
			}
			ga10API(t, ctx, peer, http.MethodGet, "/v1/admin/key-reviews?status="+status, nil, 200, &list)
			if len(list.Reviews) != 1 || list.Reviews[0].ID != event.Subject.ID || list.Reviews[0].DueAt != event.Data["due_at"] {
				t.Fatal("peer Gateway did not return the review from the delivered event")
			}
			delete(expected, event.Type)
		case <-ctx.Done():
			t.Fatal("review notifications did not arrive from the background worker")
		}
	}
	var eventCount int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM gateway_event_outbox WHERE event_type IN ('review.due','review.overdue')`).Scan(&eventCount); err != nil || eventCount != 2 {
		t.Fatal("shared database has missing or duplicate review events")
	}

	t.Run("Browser", func(t *testing.T) {
		python := os.Getenv("GATEWAY_TEST_BROWSER_PYTHON")
		if os.Getenv("GATEWAY_TEST_KEY_REVIEW_ADMIN_DIR") == "" || python == "" {
			t.Skip("set GATEWAY_TEST_KEY_REVIEW_ADMIN_DIR and GATEWAY_TEST_BROWSER_PYTHON")
		}
		browserCtx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		command := exec.CommandContext(browserCtx, python, "testdata/consumer-key-review-browser.py", base, governanceWorkspace, due, overdue, keyReviewExample)
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("GA12 browser failed: %s", output)
		}
		t.Log(string(output))
	})
}
