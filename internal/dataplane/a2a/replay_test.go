//go:build replay

package a2a

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
)

// TestReplayAdmission measures the real REST binding with an in-process stub.
// It excludes discovery, storage, dispatch, networking and model execution.
func TestReplayAdmission(t *testing.T) {
	dir, rev := os.Getenv("CORGI_REPLAY_DIR"), os.Getenv("CORGI_REPLAY_VERSION")
	if !filepath.IsAbs(dir) || !regexp.MustCompile("^[0-9a-f]{7,40}$").MatchString(rev) {
		t.Fatal("set CORGI_REPLAY_DIR and CORGI_REPLAY_VERSION")
	}
	rest, _ := clients(t, &service{})
	samples := make([]map[string]any, 0, 100)
	for i := -5; i < 100; i++ {
		m := a2a.NewMessage(a2a.MessageRoleUser, a2a.NewDataPart(map[string]string{"text": "notes"}))
		req := &a2a.SendMessageRequest{Message: m, Config: &a2a.SendMessageConfig{ReturnImmediately: true}}
		start := time.Now()
		res, err := rest.SendMessage(t.Context(), req)
		ms := float64(time.Since(start)) / float64(time.Millisecond)
		task, ok := res.(*a2a.Task)
		if err != nil || !ok || task.ID == "" || task.Status.State != a2a.TaskStateSubmitted {
			t.Fatalf("sample %d: expected submitted task, error %v", i, err)
		}
		if i < 0 {
			continue
		}
		samples = append(samples, map[string]any{
			"schema": 1, "service": "corgi", "version": rev, "trace": fmt.Sprintf("%08x", i+1),
			"group": "warm", "outcome": "ok", "elapsedMs": ms, "clockErrorMs": 0,
			"spans": []map[string]any{{"stage": "accept", "startMs": 0, "endMs": ms}},
		})
	}
	writeAdmissionSamples(t, dir, samples)
}

func writeAdmissionSamples(t *testing.T, dir string, samples []map[string]any) {
	f, err := os.CreateTemp(dir, "admission-*.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	enc := json.NewEncoder(f)
	for _, row := range samples {
		if err := enc.Encode(row); err != nil {
			f.Close()
			t.Fatal(err)
		}
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	t.Log(f.Name())
}
