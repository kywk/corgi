package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	corgi "github.com/whippet/corgi/sdks/go"
	"github.com/whippet/corgi/sdks/go/admin"
)

func TestSubprojectLiveSP3(t *testing.T) {
	const parent = "prj_019b4a2e-7c12-7000-8000-123456789ab0"
	const a = "prj_019b4a2e-7c12-7000-8000-123456789ab1"
	const b = "prj_019b4a2e-7c12-7000-8000-123456789ab2"
	const path = "/v1/projects/testing/subprojects/"
	const management = "/v1/admin/workspaces/demo/"
	const grants = management + "projects/" + a + "/subproject-access"
	const bindings = management + "subproject-bindings/"
	batchID := "batch_" + strings.Repeat("A", 43)
	summary := func(id, external, status string, revision int64) corgi.SubprojectSummary {
		return corgi.SubprojectSummary{ID: id, ExternalProjectID: external, ParentProjectID: parent, Name: "Reviewed", Revision: revision, Status: status, Permissions: corgi.SubprojectPermissions{Access: true}}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := "Bearer consumer-test"
		if strings.HasPrefix(r.URL.Path, management) {
			auth = "Bearer admin-test"
		}
		if r.Header.Get("Authorization") != auth {
			t.Error("unexpected credential scope")
		}
		send := func(v any) {
			if err := json.NewEncoder(w).Encode(v); err != nil {
				t.Error(err)
			}
		}
		switch r.Method + " " + r.URL.Path {
		case "POST " + path + "status-query":
			var req struct{ ExternalProjectIDs []string }
			json.NewDecoder(r.Body).Decode(&req)
			first := summary(a, "demo", "PENDING_CONFIGURATION", 1)
			second := summary(b, "demo-B", "PENDING_CONFIGURATION", 1)
			switch strings.Join(req.ExternalProjectIDs, ",") {
			case "demo,missing,demo-B,demo":
				send(map[string]any{"results": []corgi.SubprojectStatusResult{{Subproject: &first}, {Index: 1, Error: &corgi.SDKError{Code: "project_inaccessible"}}, {Index: 2, Subproject: &second}, {Index: 3, Subproject: &first}}})
			case "demo,demo-B":
				first.Status, first.Revision = "ARCHIVED", 4
				second.Status, second.Revision = "AVAILABLE", 2
				send(map[string]any{"results": []corgi.SubprojectStatusResult{{Subproject: &first}, {Index: 1, Subproject: &second}}})
			default:
				t.Error("unexpected query")
			}
		case "GET " + grants:
			send(map[string]any{"grants": []admin.SubprojectGrant{{ProjectID: a, GrantID: "derived", Derived: true, Revision: 7}}})
		case "PATCH " + grants + "/derived":
			var req admin.UpdateSubprojectGrantRequest
			if json.NewDecoder(r.Body).Decode(&req) != nil || req.Revision != 7 || !req.Rename || !req.Archive || req.Independent || req.Denied {
				t.Error("incorrect grant")
			}
			send(admin.SubprojectGrant{ProjectID: a, GrantID: "derived", Derived: true, Revision: 8, Rename: true, Archive: true})
		case "PATCH " + path + a:
			var req admin.RenameSubprojectRequest
			if json.NewDecoder(r.Body).Decode(&req) != nil || req.Revision != 1 || req.Name != "Reviewed" {
				t.Error("incorrect rename")
			}
			send(summary(a, "demo", "PENDING_CONFIGURATION", 2))
		case "POST " + bindings + "preview", "POST " + bindings + "apply":
			var req admin.SubprojectBatchRequest
			if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Items) != 2 {
				t.Error("incorrect batch")
				return
			}
			apply := strings.HasSuffix(r.URL.Path, "apply")
			out := admin.SubprojectBatchResult{BatchID: batchID}
			for i, item := range req.Items {
				id := []string{a, b}[i]
				rev := int64(2 - i)
				hash := "hash-" + id
				if item.ProjectID != id || item.Revision != rev || item.Activate == nil || !*item.Activate || len(item.Bindings) != 1 || item.Bindings[0] != (admin.SubprojectBinding{Name: "writer", PublicationID: []string{"pubA", "pubB"}[i], PublicationRevision: int64(3 + i), Enabled: true}) {
					t.Error("incorrect binding")
				}
				if apply {
					if req.BatchID != batchID || item.PreviewHash != hash {
						t.Error("incorrect confirmation")
					}
					rev++
				}
				out.Results = append(out.Results, admin.SubprojectBatchRow{Index: i, ProjectID: id, Result: &admin.SubprojectBatchSuccess{Activated: apply, SubprojectBindingsResult: admin.SubprojectBindingsResult{ProjectID: id, Revision: rev, PreviewHash: hash}}})
			}
			send(out)
		case "POST " + path + a + "/archive":
			var req admin.ArchiveSubprojectRequest
			if json.NewDecoder(r.Body).Decode(&req) != nil || req.Revision != 3 {
				t.Error("incorrect archive")
			}
			send(summary(a, "demo", "ARCHIVED", 4))
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	}))
	defer server.Close()
	for k, v := range map[string]string{"SP3_LIVE": "1", "ENDPOINT": server.URL, "ADMIN_ENDPOINT": server.URL, "API_KEY": "consumer-test", "ADMIN_TOKEN": "admin-test", "WORKSPACE": "demo", "PARENT": "testing", "EXTERNAL_ID": "demo", "PUBLICATION_A": "pubA", "PUBLICATION_B": "pubB", "REVISION_A": "3", "REVISION_B": "4"} {
		t.Setenv("CORGI_"+k, v)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result, err := run(ctx)
	if err != nil || result != "SP3_OK "+a+" "+b {
		t.Fatal(result, err)
	}
}
