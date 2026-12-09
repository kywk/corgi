package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/whippet/corgi/runtime"
)

func TestHostSuspendedSubmission(t *testing.T) {
	const key = "first-note"
	calls := 0
	suspended := true
	h := host{client: &http.Client{Transport: localTransport{handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/v1/targets" {
			w.Write([]byte(`{"publication_revision":1,"targets":[{"type":"agent","id":"embedded-notes"}]}`))
			return
		}
		calls++
		var body map[string]any
		want := map[string]any{
			"target": map[string]any{"type": "agent", "id": agentID},
			"input":  map[string]any{"task": "Synthetic input"}, "idempotency_key": key,
		}
		if r.Method != http.MethodPost || r.URL.Path != "/v1/tasks" ||
			json.NewDecoder(r.Body).Decode(&body) != nil || !reflect.DeepEqual(body, want) {
			t.Error("unexpected submission")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if suspended {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": "credential_suspended"}})
			return
		}
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]string{"task_id": "task-sample"})
	})}}}
	id, err := h.submit(context.Background(), key, "Synthetic input")
	var fault *runtime.APIError
	if id != "" || !errors.As(err, &fault) || fault.Code != "credential_suspended" ||
		!strings.Contains(err.Error(), "沿用原冪等鍵") || calls != 1 {
		t.Fatal("host did not stop submission and identify the suspension")
	}
	suspended = false
	if id, err := h.submit(context.Background(), key, "Synthetic input"); err != nil || id != "task-sample" || calls != 2 {
		t.Fatal("host could not explicitly resubmit after the Key was resumed")
	}
}
