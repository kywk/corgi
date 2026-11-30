package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestA2AInvalidParams(t *testing.T) {
	g := &Gateway{a2a: &a2aAgent{}}
	for _, tc := range []struct {
		method  string
		params  string
		message string
	}{
		{"SendMessage", `{"message":{"parts":[{"metadata":{"model_route":"override"}}]}}`, "A2A metadata cannot set execution or pricing fields"},
		{"GetTask", `{"id":"task","unknown":true}`, "Expected a valid params object"},
		{"CancelTask", `{"id":"task","metadata":[]}`, "Expected a metadata object"},
		{"ListTasks", `{"page_size":1,"pageSize":2}`, "Duplicate A2A field: pageSize"},
	} {
		t.Run(tc.method, func(t *testing.T) {
			body := `{"jsonrpc":"2.0","id":1,"method":"` + tc.method + `","params":` + tc.params + `}`
			r := httptest.NewRequest(http.MethodPost, A2APath, strings.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("A2A-Version", "1.0")
			w := httptest.NewRecorder()
			g.ServeHTTP(w, r)

			var response a2aRPCResponse
			if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if w.Code != http.StatusOK || response.Error == nil || response.Error.Code != -32602 || response.Error.Message != tc.message {
				t.Fatalf("got HTTP %d %s, want HTTP 200 and -32602 with message %q", w.Code, w.Body, tc.message)
			}
		})
	}
}
