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

func TestSubprojectGovernance(t *testing.T) {
	data, err := os.ReadFile("../../../integration/testdata/subproject/sp3.json")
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
	const parent = "prj_019b4a2e-7c12-7000-8000-123456789ab0"
	const child = "prj_019b4a2e-7c12-7000-8000-123456789ab1"
	const grant = "019b4a2e-7c12-4000-8000-123456789aba"
	ctx := context.Background()
	for _, name := range []string{"grantCreate", "grantList", "grantRevoke", "grantStale", "grantCrossWorkspace", "impact", "adminRename", "adminArchive", "batchPreview", "batchApply", "applyReplay", "duplicateProject", "missingBatchId"} {
		t.Run(name, func(t *testing.T) {
			v := cases.Wire[name]
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer admin-test" || r.Method != v.Method || r.URL.RequestURI() != v.Path {
					t.Error("incorrect management request")
				}
				if v.Body != nil {
					var got, want any
					if json.NewDecoder(r.Body).Decode(&got) != nil || json.Unmarshal(v.Body, &want) != nil || !reflect.DeepEqual(got, want) {
						t.Errorf("unexpected body %v", got)
					}
				}
				w.WriteHeader(v.HTTP)
				w.Write(v.Response)
			}))
			defer srv.Close()
			c, err := NewClient(Config{BaseURL: srv.URL, AllowInsecureHTTP: true, TokenProvider: corgi.StaticTokenProvider("admin-test")})
			if err != nil {
				t.Fatal(err)
			}
			switch name {
			case "grantCreate", "grantCrossWorkspace":
				var req CreateSubprojectGrantRequest
				if err = json.Unmarshal(v.Body, &req); err != nil {
					t.Fatal(err)
				}
				out, err := c.CreateSubprojectGrant(ctx, "demo", child, req)
				if name == "grantCrossWorkspace" {
					if api, ok := corgi.IsAPIError(err); !ok || api.Code != "project_inaccessible" || api.StatusCode != 404 {
						t.Fatal(err)
					}
				} else if err != nil || out.GrantID != grant || out.ProjectID != child || out.Revision != 1 || !out.Independent {
					t.Fatal(out, err)
				}
			case "grantList":
				grants, err := c.ListSubprojectGrants(ctx, "demo", child)
				if err != nil || len(grants) != 1 || grants[0].GrantID != grant || grants[0].SourceWorkspaceID != "demo" || grants[0].AccessClient != "ac_audit" {
					t.Fatal(grants, err)
				}
			case "grantRevoke", "grantStale":
				out, err := c.UpdateSubprojectGrant(ctx, "demo", child, grant, UpdateSubprojectGrantRequest{Revision: 1, Reason: "結束查核"})
				if name == "grantStale" {
					if api, ok := corgi.IsAPIError(err); !ok || api.Code != "revision_conflict" || api.StatusCode != 409 {
						t.Fatal(err)
					}
				} else if err != nil || out.Revision != 2 || out.Independent || out.Denied || out.Rename || out.Archive {
					t.Fatal(out, err)
				}
			case "impact":
				rows, err := c.SubprojectAccessImpact(ctx, "demo", parent, "ac_audit")
				if err != nil || len(rows) != 1 || rows[0].ProjectID != child || !rows[0].Independent {
					t.Fatal(rows, err)
				}
			case "adminRename":
				out, err := c.RenameSubproject(ctx, "demo", child, RenameSubprojectRequest{Name: "更名", Revision: 1})
				if err != nil || out.Name != "更名" || out.Revision != 2 {
					t.Fatal(out, err)
				}
			case "adminArchive":
				out, err := c.ArchiveSubproject(ctx, "demo", child, ArchiveSubprojectRequest{Reason: "完成", Revision: 2})
				if err != nil || out.Status != "ARCHIVED" || out.Revision != 3 {
					t.Fatal(out, err)
				}
			default:
				var req SubprojectBatchRequest
				if err = json.Unmarshal(v.Body, &req); err != nil {
					t.Fatal(err)
				}
				call := c.ApplySubprojectBindingsBatch
				if name == "batchPreview" || name == "duplicateProject" {
					call = c.PreviewSubprojectBindingsBatch
				}
				out, err := call(ctx, "demo", req)
				if v.HTTP == 400 {
					if err == nil {
						t.Fatal("invalid request accepted")
					}
					if _, ok := corgi.IsAPIError(err); ok {
						t.Fatal("expected local rejection")
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				rows := out.Results
				switch name {
				case "batchPreview":
					if len(rows) != 3 || rows[1].Result.PreviewHash == "" || rows[1].Result.Activated {
						t.Fatal(rows)
					}
					req.Items[0].Activate = nil
					if _, err = call(ctx, "demo", req); err == nil {
						t.Fatal("missing activate")
					}
				case "batchApply":
					if len(rows) != 3 || !rows[0].Result.Activated || rows[1].Error.Code != "project_inaccessible" || rows[2].Error.Code != "revision_conflict" {
						t.Fatal(rows)
					}
				case "applyReplay":
					if rows[0].Error.Code != "revision_conflict" {
						t.Fatal(rows)
					}
				}
			}
		})
	}
}

func TestSubprojectIndependentBindings(t *testing.T) {
	const batchID = "batch_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Error("invalid body")
			return
		}
		rows, batch := body["items"].([]any)
		item := body
		if batch {
			if _, ok := body["accessClient"]; ok {
				t.Error("batch-wide access client")
			}
			item = rows[0].(map[string]any)
		}
		if item["accessClient"] != "ac_audit" {
			t.Error("lost independent source")
		}
		revision := int64(1)
		if r.URL.Path == "/v1/admin/workspaces/demo/subproject-bindings/apply" {
			if item["previewHash"] != "reviewed" {
				t.Error("lost preview")
			}
			revision++
		}
		result := SubprojectBindingsResult{ProjectID: "child", Revision: revision, PreviewHash: "reviewed"}
		if batch {
			json.NewEncoder(w).Encode(SubprojectBatchResult{BatchID: batchID, Results: []SubprojectBatchRow{{ProjectID: "child", Result: &SubprojectBatchSuccess{SubprojectBindingsResult: result}}}})
		} else {
			json.NewEncoder(w).Encode(result)
		}
	}))
	defer srv.Close()
	c, err := NewClient(Config{BaseURL: srv.URL, AllowInsecureHTTP: true, TokenProvider: corgi.StaticTokenProvider("admin-test")})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	req := SubprojectBindingsRequest{AccessClient: "ac_audit", ProjectID: "child", Revision: 1, Bindings: []SubprojectBinding{{Name: "writer", PublicationID: "pub", PublicationRevision: 1, Enabled: true}}}
	activate := false
	batch := SubprojectBatchRequest{Items: []SubprojectBatchItem{{SubprojectBindingsRequest: req, Activate: &activate}}}
	preview, err := c.PreviewSubprojectBindings(ctx, "demo", req)
	if err != nil {
		t.Fatal(err)
	}
	req.PreviewHash = preview.PreviewHash
	if _, err = c.ApplySubprojectBindings(ctx, "demo", req); err != nil {
		t.Fatal(err)
	}
	plan, err := c.PreviewSubprojectBindingsBatch(ctx, "demo", batch)
	if err != nil {
		t.Fatal(err)
	}
	batch.BatchID = plan.BatchID
	batch.Items[0].PreviewHash = plan.Results[0].Result.PreviewHash
	if _, err = c.ApplySubprojectBindingsBatch(ctx, "demo", batch); err != nil {
		t.Fatal(err)
	}
}
