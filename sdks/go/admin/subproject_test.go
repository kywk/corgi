package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"

	corgi "github.com/whippet/corgi/sdks/go"
)

func TestSubprojectPolicies(t *testing.T) {
	const parent = "/v1/admin/workspaces/demo/projects/parent"
	const client = "/v1/admin/workspaces/demo/access-clients/ac_erp"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" || r.Header.Get("Authorization") != "Bearer admin-test" {
			t.Error("unexpected query or credentials")
		}
		var want map[string]any
		switch r.Method + " " + r.URL.Path {
		case "GET " + parent + "/subprojects":
			w.Write([]byte(`{"revision":1,"limit":100,"activeCount":1,"pendingCount":1,"latestRejection":{"at":"2026-01-01T00:00:00Z","code":"forbidden"},"clients":[{"accessClient":"ac_erp","name":"ERP","createSubproject":true,"rateLimit":10,"revision":3}],"subprojects":[{"id":"child","workspaceId":"demo","accessClient":"ac_erp","externalProjectId":"WS-001","createdAt":"2026-01-01T00:00:00Z","lastUsedAt":null}]}`))
			return
		case "PATCH " + parent + "/subproject-policy":
			want = map[string]any{"revision": 1.0, "limit": 120.0, "accessClient": "ac_erp", "createSubproject": false}
		case "PATCH " + client + "/subproject-policy":
			want = map[string]any{"revision": 3.0, "rateLimit": 12.0}
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			return
		}
		var got map[string]any
		if json.NewDecoder(r.Body).Decode(&got) != nil {
			t.Error("invalid body")
		}
		if got["revision"] == 2.0 {
			w.WriteHeader(409)
			w.Write([]byte(`{"error":{"code":"revision_conflict","message":"stale"}}`))
			return
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %v want %v", got, want)
		}
		w.Write([]byte(`{"revision":4,"auditId":"audit-1"}`))
	}))
	defer srv.Close()
	c, err := NewClient(Config{BaseURL: srv.URL, AllowInsecureHTTP: true, TokenProvider: corgi.StaticTokenProvider("admin-test")})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	overview, err := c.ListSubprojects(ctx, "demo", "parent")
	if err != nil || overview.LatestRejection == nil || overview.LatestRejection.Code != "forbidden" || overview.Limit != 100 || overview.ActiveCount != 1 || overview.PendingCount != 1 || len(overview.Clients) != 1 || len(overview.Subprojects) != 1 {
		t.Fatal(overview, err)
	}
	row, policy := overview.Subprojects[0], overview.Clients[0]
	if row.ExternalProjectID != "WS-001" || row.WorkspaceID != "demo" || row.CreatedAt.IsZero() || row.LastUsedAt != nil || !policy.CreateSubproject || policy.RateLimit != 10 {
		t.Fatal(row, policy)
	}
	limit, allow := 120, false
	result, err := c.UpdateSubprojectPolicy(ctx, "demo", "parent", UpdateSubprojectPolicyRequest{Revision: overview.Revision, Limit: &limit, AccessClient: policy.AccessClient, CreateSubproject: &allow})
	if err != nil || result.AuditID != "audit-1" || result.Revision != 4 {
		t.Fatal(result, err)
	}
	rate := UpdateAccessClientSubprojectPolicyRequest{Revision: policy.Revision, RateLimit: 12}
	result, err = c.UpdateAccessClientSubprojectPolicy(ctx, "demo", policy.AccessClient, rate)
	if err != nil || result.AuditID != "audit-1" || result.Revision != 4 {
		t.Fatal(result, err)
	}
	rate.Revision = 2
	_, err = c.UpdateAccessClientSubprojectPolicy(ctx, "demo", policy.AccessClient, rate)
	if api, ok := corgi.IsAPIError(err); !ok || api.Code != "revision_conflict" || api.Retryable {
		t.Fatal(err)
	}
	rate.RateLimit = 0
	if _, err = c.UpdateAccessClientSubprojectPolicy(ctx, "demo", policy.AccessClient, rate); err == nil {
		t.Fatal("zero rate")
	}
	zero := 0
	for _, bad := range []UpdateSubprojectPolicyRequest{{Revision: 1}, {Limit: &limit}, {Revision: 1, Limit: &zero}, {Revision: 1, AccessClient: "ac_erp"}, {Revision: 1, CreateSubproject: &allow}} {
		if _, err = c.UpdateSubprojectPolicy(ctx, "demo", "parent", bad); err == nil {
			t.Fatal(bad)
		}
	}
}

func TestSubprojectBindings(t *testing.T) {
	data, err := os.ReadFile("../../../integration/testdata/subproject/sp2.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases struct {
		Wire map[string]struct {
			Method, Path   string
			Body, Response json.RawMessage
			HTTP           int
		}
	}
	if err = json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"preview", "apply", "revision_conflict", "invalid_state", "project_inaccessible", "forbidden"} {
		t.Run(name, func(t *testing.T) {
			v := cases.Wire[name]
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var got, want any
				if r.Method != v.Method || r.URL.RequestURI() != v.Path || json.NewDecoder(r.Body).Decode(&got) != nil || json.Unmarshal(v.Body, &want) != nil || !reflect.DeepEqual(got, want) {
					t.Errorf("unexpected %v %v", r.URL, got)
				}
				w.WriteHeader(v.HTTP)
				w.Write(v.Response)
			}))
			defer srv.Close()
			c, err := NewClient(Config{BaseURL: srv.URL, AllowInsecureHTTP: true, TokenProvider: corgi.StaticTokenProvider("admin-test")})
			if err != nil {
				t.Fatal(err)
			}
			var req SubprojectBindingsRequest
			if err = json.Unmarshal(v.Body, &req); err != nil {
				t.Fatal(err)
			}
			call := c.ApplySubprojectBindings
			if name == "preview" {
				call = c.PreviewSubprojectBindings
			}
			out, err := call(context.Background(), "demo", req)
			if v.HTTP != 200 {
				if api, ok := corgi.IsAPIError(err); !ok || api.Code != name || api.StatusCode != v.HTTP {
					t.Fatal(err)
				}
				return
			}
			if err != nil || out.ProjectID != req.ProjectID || len(out.Bindings) != 2 || out.PreviewHash == "" || len(out.Publications) != 1 || out.Publications[0].Alias != "compose" || out.Publications[0].ProviderID != "provider_local" || out.Publications[0].ModelID != "writer_model" {
				t.Fatal(out, err)
			}
			writer := out.Bindings[1]
			if name == "preview" && (writer.Proposed == nil || *writer.Proposed != req.Bindings[0] || writer.Enabled) {
				t.Fatal(writer)
			}
			if name == "apply" && (!writer.Enabled || writer.BindingRevision != 1 || out.Revision != 2 || out.AuditID == "") {
				t.Fatal(out)
			}
		})
	}
}
