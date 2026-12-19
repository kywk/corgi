package a2a

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/a2aproject/a2a-go/v2/a2aclient"
	"github.com/whippet/corgi/internal/registry"
)

type roundTrip func(*http.Request) string

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Body != nil {
		defer r.Body.Close()
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(f(r)))}, nil
}

func endpoint(binding string) registry.Interface {
	return registry.Interface{URL: "https://agent.invalid/api", ProtocolVersion: "1.0", Binding: binding, Tenant: "team"}
}

const job = `{"id":"job","contextId":"chat","status":{"state":"TASK_STATE_WORKING"}}`

func TestExchangeRejectsInvalidRequestsBeforeDispatch(t *testing.T) {
	client := &http.Client{Transport: roundTrip(func(*http.Request) string { t.Fatal("unexpected dispatch"); return "" })}
	for _, r := range []Request{
		{Operation: "send", MessageID: "m", Input: json.RawMessage("{")},
		{Operation: "input", TaskID: "job", MessageID: "m", Input: json.RawMessage("{}")},
		{Operation: "auth", ContextID: "chat", MessageID: "m", Input: json.RawMessage("{}")},
		{Operation: "cancel", TaskID: "../job"},
		{Operation: "reconcile", DispatchID: "d", MessageID: "other-1"},
	} {
		if result, err := Exchange(t.Context(), endpoint("HTTP+JSON"), client, r); err != errUnknown || result != nil {
			t.Errorf("%s: %v %v", r.Operation, result, err)
		}
	}
}

func TestExchangeRPCIdentity(t *testing.T) {
	for _, tc := range []struct {
		name    string
		badID   bool
		task    string
		success bool
	}{
		{"matched", false, job, true},
		{"wrong rpc id", true, job, false},
		{"wrong task", false, strings.Replace(job, "job", "other", 1), false},
		{"wrong context", false, strings.Replace(job, "chat", "other", 1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := &http.Client{Transport: roundTrip(func(r *http.Request) string {
				calls++
				var rpc struct{ ID, Method string }
				if json.NewDecoder(r.Body).Decode(&rpc) != nil || rpc.Method != "CancelTask" || rpc.ID == "" {
					t.Fatal(rpc)
				}
				if tc.badID {
					rpc.ID += "x"
				}
				return fmt.Sprintf(`{"jsonrpc":"2.0","id":%q,"result":%s}`, rpc.ID, tc.task)
			})}
			got, err := Exchange(t.Context(), endpoint("JSONRPC"), client, Request{Operation: "cancel", TaskID: "job", ContextID: "chat"})
			if calls != 1 || (tc.success && (err != nil || got == nil)) || (!tc.success && (err != errUnknown || got != nil)) {
				t.Fatalf("calls=%d result=%v err=%v", calls, got, err)
			}
		})
	}
}

func TestLookupRequiresUniqueMatchAcrossPages(t *testing.T) {
	const match = `{"id":"job","contextId":"chat","history":[{"role":"ROLE_USER","messageId":"d-1"}]}`
	for _, tc := range []struct {
		name, second string
		success      bool
	}{
		{"unique", `{"tasks":[]}`, true},
		{"ambiguous", `{"tasks":[` + match + `]}`, false},
		{"incomplete", `{"tasks":[],"nextPageToken":"next"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := a2aclient.AttachServiceParams(t.Context(), a2aclient.ServiceParams{"Authorization": {"Bearer secret"}})
			ctx = a2aclient.AttachHTTPQueryParams(ctx, map[string][]string{"token": {"secret"}})
			calls := 0
			client := &http.Client{Transport: roundTrip(func(r *http.Request) string {
				calls++
				if r.Method != "GET" || r.Header.Get("Authorization") != "" || r.URL.Query().Has("token") {
					t.Fatal("unexpected method or credentials")
				}
				switch calls {
				case 1:
					if r.URL.Path != "/api/team/tasks" {
						t.Fatal(r.URL)
					}
					return `{"tasks":[` + match + `],"nextPageToken":"next"}`
				case 2:
					if r.URL.Query().Get("pageToken") != "next" {
						t.Fatal(r.URL)
					}
					return tc.second
				case 3:
					if !tc.success || r.URL.Path != "/api/team/tasks/job" {
						t.Fatal(r.URL)
					}
					return job
				default:
					t.Fatal("unexpected retry")
					return ""
				}
			})}
			got, err := Exchange(ctx, endpoint("HTTP+JSON"), client, Request{Operation: "reconcile", DispatchID: "d", MessageID: "d-1"})
			if tc.success {
				if err != nil || got == nil || got.TaskInfo().TaskID != "job" || calls != 3 {
					t.Fatal(got, err, calls)
				}
			} else if err != errUnknown || got != nil || calls != 2 {
				t.Fatal(got, err, calls)
			}
		})
	}
}
