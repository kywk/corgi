package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/scheduler/outbound"
)

func accInputRequired() outbound.A2AEventPayload {
	return outbound.A2AEventPayload{Status: &outbound.EventStatus{State: "input-required"}}
}

func accNumber(v float64) string { return strconv.FormatInt(int64(v), 10) }

func (r accRes) json201(t *testing.T) map[string]any {
	t.Helper()
	var out map[string]any
	if json.Unmarshal(r.body, &out) != nil {
		t.Fatalf("%d: %s", r.status, r.body)
	}
	return out
}

// awaitLock returns once a query of the pending request waits for the lock.
func (f acc) awaitLock(done <-chan accRes) {
	f.t.Helper()
	for range 500 {
		select {
		case res := <-done:
			f.t.Fatalf("the lookup finished without reading the keys: %d %s", res.status, res.body)
		default:
		}
		if f.count(`SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock' AND query LIKE '%scheduler_task_idempotency%'`) > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.t.Fatal("the lookup never reached the keys")
}

func (f acc) lookupAcrossRevocation(key string) accRes {
	f.t.Helper()
	tx, err := f.g.pool.Begin(f.t.Context())
	if err != nil {
		f.t.Fatal(err)
	}
	// Registered after the pool, so a failed test releases the lock first.
	f.t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	if _, err = tx.Exec(f.t.Context(), `LOCK TABLE scheduler_task_idempotency IN ACCESS EXCLUSIVE MODE`); err != nil {
		f.t.Fatal(err)
	}
	done := make(chan accRes, 1)
	go func() {
		defer close(done)
		done <- f.lookup(accReq{}, "node", key)
	}()
	f.awaitLock(done)
	f.exec(`UPDATE identity_api_keys SET revoked_at=now() WHERE key_id='key'`)
	if err = tx.Commit(f.t.Context()); err != nil {
		f.t.Fatal(err)
	}
	return <-done
}

// withT reports the checks of a subtest to that subtest.
func (f acc) withT(t *testing.T) *mountFixture {
	g := *f.mountFixture
	g.t = t
	return &g
}

func accEncode(messageID string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(messageID))
}
