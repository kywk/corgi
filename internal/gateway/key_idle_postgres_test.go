package gateway

import (
	"testing"
	"time"
)

func TestPA12Idle(t *testing.T) {
	g := keyFixture(t)
	v := prodIssue(t, g)
	token := v["token"].(string)
	now := time.Now().AddDate(0, 0, 91)
	g.clock = func() time.Time { return now }
	preview, err := previewKeyLifecycle(t.Context(), g.db, g.clock)
	if err != nil || len(preview) != 1 || preview[0].Action != "key.idle" {
		t.Fatal(preview, err)
	}
	for range 2 {
		if err := g.sweepKeyLifecycle(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	now = now.AddDate(0, 0, 30)
	if err := g.sweepKeyLifecycle(t.Context()); err != nil {
		t.Fatal(err)
	}
	resolvePA12(t, g, token, "beta", "/", errCredentialSuspended)
	var n int
	if err := g.db.QueryRow("SELECT count(*) FROM gateway_event_outbox WHERE event_type='key.idle'").Scan(&n); err != nil || n != 1 {
		t.Fatal(n, err)
	}
}
