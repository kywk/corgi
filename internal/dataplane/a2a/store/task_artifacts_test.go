package store

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/artifact"
)

type resultRows struct {
	pgx.Rows
	items  []artifactRow
	closed bool
	err    error
}

func (r *resultRows) Close()     { r.closed = true }
func (r *resultRows) Next() bool { return len(r.items) > 0 }
func (r *resultRows) Err() error { return r.err }
func (r *resultRows) Scan(dst ...any) error {
	a := r.items[0]
	r.items = r.items[1:]
	*dst[0].(*string) = a.id
	*dst[1].(*string) = a.kind
	*dst[2].(*json.RawMessage) = a.body
	*dst[3].(*string) = a.object
	*dst[4].(*string) = a.hash
	*dst[5].(*string) = a.media
	return nil
}

type resultObjects struct {
	artifact.Objects
	get func(context.Context, string) (io.ReadCloser, error)
}

func (o resultObjects) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	return o.get(ctx, key)
}

func mixedRows() *resultRows {
	return &resultRows{items: []artifactRow{
		{id: "z", object: "first", hash: fmt.Sprintf("%x", sha256.Sum256([]byte("first")))},
		{id: "b", kind: "text", body: json.RawMessage(`"inline"`)},
		{id: "a", object: "last", hash: fmt.Sprintf("%x", sha256.Sum256([]byte("last")))},
	}}
}

func TestTaskArtifactsOrder(t *testing.T) {
	rows := mixedRows()
	var keys []string
	s := Tasks{Objects: resultObjects{get: func(ctx context.Context, key string) (io.ReadCloser, error) {
		if !rows.closed {
			t.Fatal("object read while rows open")
		}
		keys = append(keys, key)
		return io.NopCloser(strings.NewReader(key)), nil
	}}}
	got, err := s.taskArtifacts(t.Context(), "task", rows)
	if err != nil || len(got) != 3 || strings.Join(keys, ",") != "first,last" {
		t.Fatal(got, err, keys)
	}
	for i, want := range []string{"first", "inline", "last"} {
		if got[i].Task != "task" || got[i].Artifact != string("zba"[i]) || string(got[i].Parts[0].Body) != want {
			t.Fatal(got[i])
		}
	}
}

func TestTaskArtifactsFailure(t *testing.T) {
	rows := mixedRows()
	rows.err = errors.New("interrupted rows")
	got, err := (Tasks{}).taskArtifacts(t.Context(), "task", rows)
	if err != rows.err || !rows.closed || got != nil {
		t.Fatal(got, err)
	}
	s := Tasks{Objects: resultObjects{get: func(ctx context.Context, key string) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("first")), nil
	}}}
	got, err = s.taskArtifacts(t.Context(), "task", mixedRows())
	if !errors.Is(err, artifact.ErrStorage) || got != nil {
		t.Fatal(got, err)
	}
}

func TestTaskArtifactsTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		s := Tasks{Objects: resultObjects{get: func(ctx context.Context, key string) (io.ReadCloser, error) {
			calls++
			r, w := io.Pipe()
			t.Cleanup(func() { w.Close() })
			return r, nil
		}}}
		got, err := s.taskArtifacts(t.Context(), "task", mixedRows())
		if !errors.Is(err, context.DeadlineExceeded) || got != nil || calls != 1 {
			t.Fatal(got, err, calls)
		}
	})
}
