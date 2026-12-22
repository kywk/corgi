package store

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/whippet/corgi/internal/artifact"
	"github.com/whippet/corgi/internal/dataplane/a2a"
	"github.com/whippet/corgi/internal/scheduler"
)

func singleConnection(t *testing.T, s Tasks) Tasks {
	t.Helper()
	cfg := s.Pool.Config()
	cfg.MaxConns = 1
	p, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	s.Pool = p
	return s
}

func TestAdmissionAcrossReplicas(t *testing.T) {
	db, s, _ := openDirectStoreTest(t)
	ctx := t.Context()
	if _, err := db.Exec(ctx, `UPDATE catalog_projects SET max_concurrency=1 WHERE project_id='p'`); err != nil {
		t.Fatal(err)
	}
	nodes := []Tasks{singleConnection(t, s), singleConnection(t, s)}
	start := make(chan struct{})
	result := make(chan error, len(nodes))
	for i, node := range nodes {
		admission, err := node.PrepareInitial(ctx, node.Caller)
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			e := scheduler.Engine{DB: node.Pool, TaskTimeout: time.Minute}
			<-start
			_, _, err := e.SubmitInitial(ctx, scheduler.InitialSubmission{
				Admission: admission, MessageID: fmt.Sprint(i), Input: []byte("{}"),
				Task: scheduler.Task{TaskKey: scheduler.TaskKey{WorkspaceID: "w", ProjectID: "p"}, ClientID: "c", Alias: "d1", Revision: 1},
			})
			result <- err
		}()
	}
	close(start)
	accepted, limited := 0, 0
	for range nodes {
		switch err := <-result; {
		case err == nil:
			accepted++
		case errors.Is(err, a2a.ErrRateLimited):
			limited++
		default:
			t.Error(err)
		}
	}
	var tasks, keys int
	if err := db.QueryRow(ctx, `SELECT (SELECT count(*) FROM scheduler_tasks),count(*) FROM scheduler_task_idempotency`).Scan(&tasks, &keys); err != nil {
		t.Fatal(err)
	}
	if accepted != 1 || limited != 1 || tasks != 1 || keys != 1 {
		t.Fatalf("accepted=%d limited=%d tasks=%d keys=%d", accepted, limited, tasks, keys)
	}
}

func TestObjectOutageDoesNotBlockPool(t *testing.T) {
	db, s, _ := openDirectStoreTest(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	e := scheduler.Engine{DB: db, TaskTimeout: time.Minute}
	task, err := e.Submit(ctx, scheduler.Task{TaskKey: scheduler.TaskKey{WorkspaceID: "w", ProjectID: "p"}, ClientID: "c", Alias: "d1", Revision: 1}, []byte("{}"), nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(ctx, `UPDATE scheduler_tasks SET status='completed' WHERE task_id=$1`, task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte("result")))
	_, err = db.Exec(ctx, `INSERT INTO scheduler_task_artifacts(workspace_id,project_id,task_id,artifact_id,part_kind,object_key,sha256,media_type)
 VALUES('w','p',$1,'one','file',$2,$2,'text/plain')`, task.TaskID, digest)
	if err != nil {
		t.Fatal(err)
	}
	s = singleConnection(t, s)
	started := make(chan struct{})
	outage, disconnect := context.WithCancel(ctx)
	defer disconnect()
	s.Objects = resultObjects{get: func(_ context.Context, key string) (io.ReadCloser, error) {
		close(started)
		<-outage.Done()
		return nil, artifact.ErrStorage
	}}
	failed := make(chan error, 1)
	go func() {
		got, err := s.Get(ctx, "d1", task.TaskID, true)
		if len(got.Artifacts) != 0 {
			t.Error("partial delivery")
		}
		failed <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("object read never started")
	}
	if _, err := s.Get(ctx, "d1", task.TaskID, false); err != nil {
		t.Fatal(err)
	}
	disconnect()
	if err := <-failed; !errors.Is(err, artifact.ErrStorage) {
		t.Fatalf("object outage: %v", err)
	}
	s.Objects = resultObjects{get: func(_ context.Context, key string) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("result")), nil
	}}
	got, err := s.Get(ctx, "d1", task.TaskID, true)
	if err != nil || len(got.Artifacts) != 1 || string(got.Artifacts[0].Parts[0].Body) != "result" {
		t.Fatalf("read after recovery: %v", err)
	}
}
