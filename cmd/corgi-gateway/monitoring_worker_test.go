package main

import (
	"context"
	"testing"
	"time"
)

func TestMonitoringGroupDispatchToRollup(t *testing.T) {
	f := newConsumerFixture(t)
	agent, w := f.outbound("worker", "worker")
	group := f.group("team", agent)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	db := f.g.pool
	// Simulate a competing projector while a real outbound task completes.
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context())
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(1347571530, 1)"); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- f.g.runMonitoring(ctx, 50*time.Millisecond) }()
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(time.Second):
			t.Error("monitoring did not stop")
		}
	}()
	// Sampling must keep running even while projection cannot progress.
	for {
		var sampled bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM monitoring_capacity_intervals WHERE agent_id=$1)`, agent).Scan(&sampled); err != nil {
			t.Fatal(err)
		}
		if sampled {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	task := f.mountFixture.send(projectID, "team", "", 200)
	req, _ := w.request()
	w.complete(req, nil)
	var pending bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM monitoring_events
 WHERE task_id=$1 AND event_kind='terminal' AND processed_at IS NULL)`, task.ID).Scan(&pending); err != nil || !pending {
		t.Fatalf("pending terminal event = %v, err = %v", pending, err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	for {
		var ready bool
		err := db.QueryRow(ctx, `SELECT EXISTS(SELECT FROM monitoring_events WHERE task_id=$1 AND event_kind='terminal' AND processed_at IS NOT NULL)
 AND (SELECT count(DISTINCT (grain,basis))=6 AND sum(samples)=6 FROM monitoring_rollups
 WHERE project_id=$2 AND dimensions->>'group_id'=$3 AND dimensions->>'outcome'='success'
 AND basis IN ('completed','ended'))`, task.ID, projectID, group).Scan(&ready)
		if err != nil {
			t.Fatal(err)
		}
		if ready {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
}
