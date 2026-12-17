package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	corgi "github.com/whippet/corgi/sdks/go"
)

func TestTaskBudget(t *testing.T) {
	const amount = "9007199254740993"
	reason := strings.Repeat("🌱", 256)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if r.URL.Path != "/v1/admin/workspaces/ws/task-budgets" || r.Header.Get("Cookie") == "" {
			t.Error(r.URL)
		}
		if n == 1 {
			if r.Method != "GET" || r.URL.RawQuery != "at=2026-01-01T00%3A00%3A00Z&currency=USD&period=month&scope=parent&subject_id=p%3A1" {
				t.Error(r.URL)
			}
		} else {
			var body map[string]any
			want := map[string]any{"scope": "parent", "subject_id": "p:1", "period": "month", "currency": "USD", "mode": "hard", "limit_minor": amount, "expected_version": float64(0), "reason": reason}
			if r.Method != "PUT" || r.URL.RawQuery != "" || json.NewDecoder(r.Body).Decode(&body) != nil || !reflect.DeepEqual(body, want) {
				t.Error("invalid update")
			}
			if n == 3 {
				w.WriteHeader(409)
				return
			}
		}
		w.Write([]byte(`{"scope":"parent","subject_id":"p:1","period":"month","currency":"USD","from":"2026-01-01T00:00:00Z","before":"2026-02-01T00:00:00Z","mode":"none","limit_minor":"0","version":0,"settled_minor":"9007199254740993","reserved_minor":"2","state":"normal"}`))
	}))
	defer srv.Close()
	c, err := NewClient(Config{BaseURL: srv.URL, AllowInsecureHTTP: true})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSessionCookie("fixture")
	ctx := context.Background()
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	b, err := c.GetTaskBudget(ctx, "ws", TaskBudgetQuery{"parent", "p:1", "month", "USD", &at})
	if err != nil || b.Mode != "none" || b.SubjectID != "p:1" || b.SettledMinor != amount || b.ReservedMinor != "2" || !b.From.Equal(at) {
		t.Fatal(b, err)
	}
	req := PutTaskBudgetRequest{"parent", "p:1", "month", "USD", "hard", amount, b.Version, reason}
	if out, err := c.PutTaskBudget(ctx, "ws", req); err != nil || out.State != "normal" {
		t.Fatal(out, err)
	}
	_, err = c.PutTaskBudget(ctx, "ws", req)
	if api, ok := corgi.IsAPIError(err); !ok || api.StatusCode != 409 {
		t.Fatal(err)
	}
	for _, invalid := range []string{"p+1", strings.Repeat("x", 129)} {
		if _, err := c.GetTaskBudget(ctx, "ws", TaskBudgetQuery{"parent", invalid, "month", "USD", nil}); err == nil {
			t.Fatal("accepted invalid subject")
		}
	}
	req.LimitMinor = "9223372036854775808"
	if _, err := c.PutTaskBudget(ctx, "ws", req); err == nil {
		t.Fatal("accepted overflowing limit")
	}
	req.LimitMinor = amount
	for _, invalid := range []string{" ", reason + "a", "a\x00b"} {
		req.Reason = invalid
		if _, err = c.PutTaskBudget(ctx, "ws", req); err == nil {
			t.Fatal("accepted invalid reason")
		}
	}
	if calls.Load() != 3 {
		t.Fatal(calls.Load())
	}
}
