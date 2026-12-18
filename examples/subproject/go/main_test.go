package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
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
	t.Setenv("CORGI_SP5_LIVE", "")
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

func subprojectFixtures(t *testing.T) (corgi.PlanResult, corgi.SubprojectDetail) {
	t.Helper()
	var hello corgi.PlanResult
	var detail corgi.SubprojectDetail
	for file, dst := range map[string]any{"cases": &hello, "sp2": &detail} {
		data, err := os.ReadFile("../../../integration/testdata/subproject/" + file + ".json")
		if err != nil {
			t.Fatal(err)
		}
		var cases struct {
			Wire map[string]struct{ Response json.RawMessage }
		}
		if err = json.Unmarshal(data, &cases); err != nil {
			t.Fatal(err)
		}
		key := "partialDetail"
		if file == "cases" {
			key = "childHello"
		}
		if err = json.Unmarshal(cases.Wire[key].Response, dst); err != nil {
			t.Fatal(err)
		}
	}
	p := &hello.Projects[0]
	p.Agents, p.Available, p.Revision = detail.Agents, true, detail.Revision
	return hello, detail
}

func TestSubprojectLiveSP4(t *testing.T) {
	hello, detail := subprojectFixtures(t)
	p := &hello.Projects[0]
	originalWriter := detail.Agents[1]
	var opens, reads, beats, sends int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Date", "Thu, 01 Jan 2026 00:00:00 GMT")
		if r.Header.Get("Authorization") != "Bearer example" {
			t.Error("credential changed")
		}
		enc := json.NewEncoder(w)
		switch r.URL.Path {
		case "/v1/handshake":
			opens++
			enc.Encode(hello)
		case "/v1/projects/testing/subprojects/" + detail.ID:
			reads++
			enc.Encode(detail)
		case "/v1/projects/" + detail.ID + "/availability":
			beats++
			if beats >= 2 {
				detail.Revision++
				if beats%2 == 0 {
					detail.Agents[1] = detail.Agents[0]
					detail.Agents[1].Name = "writer"
					detail.Status, detail.Configured, detail.Available = "PENDING_CONFIGURATION", 0, 0
				} else {
					writer := originalWriter
					writer.BindingID = fmt.Sprintf("bind_writer_%d", beats)
					detail.Agents[1] = writer
					detail.Status, detail.Configured, detail.Available = "PARTIALLY_AVAILABLE", 1, 1
				}
			}
			w.Header().Set("ETag", fmt.Sprintf(`"beat%d"`, beats))
			enc.Encode(corgi.ProjectResult{ID: p.ID, AccessClient: p.AccessClient, Revision: detail.Revision, Available: detail.Available > 0, Agents: detail.Agents})
		case "/v1/projects/" + detail.ID + "/messages:send":
			var message struct{ Name, BindingID string }
			if json.NewDecoder(r.Body).Decode(&message) != nil || message.Name != "writer" || message.BindingID != detail.Agents[1].BindingID || detail.Available == 0 {
				t.Error("invalid invocation")
			}
			sends++
			fmt.Fprintf(w, `{"taskId":"task_%d","contextId":"ctx","status":"queued"}`, sends)
		default:
			t.Error("unexpected endpoint", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c, err := corgi.NewSubprojectClient(ctx, corgi.Options{Endpoint: srv.URL, AllowInsecureHTTP: true, APIKey: "example", Projects: []string{"testing"}})
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	in := strings.NewReader("PENDING\nB2\nENABLE\nA3\nENABLE\nCLOSE\n")
	if err = liveSP4(ctx, c, "WS-001", in, &out); err != nil {
		t.Fatal(err, out.String())
	}
	want := "SP4_A1 " + detail.ID + " task_1\nSP4_PENDING\nSP4_B2\nSP4_SENT task_2\nSP4_A3\nSP4_RETURN task_3\nSP4_CLOSED\n"
	if out.String() != want || opens != 1 || sends != 3 || beats != 5 || reads != 6 {
		t.Fatal(out.String(), opens, sends, beats, reads)
	}
}

func TestSubprojectLiveSP5(t *testing.T) {
	for _, scenario := range []string{"success", "wrong history", "still readable", "wrong command"} {
		t.Run(scenario, func(t *testing.T) {
			hello, detail := subprojectFixtures(t)
			p := hello.Projects[0]
			const base = "/v1/projects/testing/subprojects"
			child := "/v1/projects/" + detail.ID
			history := child + "/agents/writer/http/tasks/"
			writer := detail.Agents[1]
			var creates, opens, reads, beats, sends int
			var ids []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Date", "Thu, 01 Jan 2026 00:00:00 GMT")
				if r.Header.Get("Authorization") != "Bearer example" {
					t.Error("credential changed")
				}
				enc := json.NewEncoder(w)
				switch r.Method + " " + r.URL.Path {
				case "POST " + base:
					creates++
					initial := detail.SubprojectSummary
					initial.Status, initial.Revision, initial.Available, initial.Configured = "PENDING_CONFIGURATION", 1, 0, 0
					enc.Encode(initial)
				case "POST /v1/handshake":
					opens++
					enc.Encode(hello)
				case "GET " + base + "/" + detail.ID:
					reads++
					if reads == 4 {
						detail.Revision++
						detail.Status = "ARCHIVED"
					}
					enc.Encode(detail)
				case "GET " + child + "/availability":
					beats++
					detail.Revision++
					if beats == 1 {
						detail.Agents[1] = detail.Agents[0]
						detail.Agents[1].Name = "writer"
						detail.Status, detail.Configured, detail.Available = "PENDING_CONFIGURATION", 0, 0
					} else {
						writer.BindingID = "bind_target"
						detail.Agents[1] = writer
						detail.Status, detail.Configured, detail.Available = "PARTIALLY_AVAILABLE", 1, 1
					}
					w.Header().Set("ETag", fmt.Sprintf(`"beat%d"`, beats))
					enc.Encode(corgi.ProjectResult{ID: p.ID, AccessClient: p.AccessClient, Revision: detail.Revision, Available: detail.Available > 0, Agents: detail.Agents})
				case "POST " + child + "/messages:send":
					var msg struct{ Name, BindingID string }
					if json.NewDecoder(r.Body).Decode(&msg) != nil || msg.Name != "writer" || msg.BindingID != writer.BindingID || reads != 1 && reads != 3 {
						t.Error("unexpected send")
					}
					sends++
					fmt.Fprintf(w, `{"taskId":"task_%d","contextId":"ctx","status":"queued"}`, sends)
				case "GET " + history + "task_1", "GET " + history + "task_2":
					if reads != 4 || r.Header.Get("A2A-Version") != "1.0" {
						t.Error("unexpected history request")
					}
					id := strings.TrimPrefix(r.URL.Path, history)
					ids = append(ids, id)
					if len(ids) > 2 && !(scenario == "still readable" && len(ids) == 4) {
						w.WriteHeader(404)
						return
					}
					if scenario == "wrong history" && len(ids) == 2 {
						id = "task_1"
					}
					enc.Encode(map[string]string{"id": id})
				default:
					t.Error("unexpected request", r.URL.Path)
					w.WriteHeader(404)
				}
			}))
			opts := corgi.Options{Endpoint: srv.URL, AllowInsecureHTTP: true, APIKey: "example", Projects: []string{"testing"}}
			var out strings.Builder
			commands := "ENABLED\nMOVED\nRECONFIGURED\nARCHIVED\nREVOKED\n"
			if scenario == "wrong command" {
				commands = "MOVED\n"
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			err := liveSP5(ctx, opts, "WS-001", strings.NewReader(commands), &out)
			srv.Close()
			want := "SP5_CREATED " + detail.ID + "\n"
			if creates != 1 {
				t.Fatal(creates)
			}
			if scenario == "wrong command" {
				if err == nil || opens != 0 || out.String() != want {
					t.Fatal(err, opens, out.String())
				}
				return
			}
			want += "SP5_A1 task_1\nSP5_PENDING\nSP5_B2 task_2\n"
			historyIDs := "task_1,task_2"
			if scenario != "wrong history" {
				want += "SP5_ARCHIVED\n"
				historyIDs += ",task_1,task_2"
			}
			if scenario == "success" {
				want += "SP5_OK\n"
			}
			if (err == nil) != (scenario == "success") || out.String() != want || opens != 1 || sends != 2 || beats != 2 || reads != 4 || strings.Join(ids, ",") != historyIDs {
				t.Fatal(err, out.String(), opens, sends, beats, reads, ids)
			}
		})
	}
}

func TestSP7FreshProcess(t *testing.T) {
	hello, detail := subprojectFixtures(t)
	base := "/v1/projects/" + detail.ID + "/requirements/writer/tasks/"
	receipt := fmt.Sprintf(`{"receiptId":"receipt","taskId":"done","nodeId":"worker","attemptId":"attempt","leaseVersion":1,"resultDigest":"%s","issuedAt":"2026-01-01T00:00:00Z","expiresAt":"2026-01-02T00:00:00Z"}`, strings.Repeat("a", 64))
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Date", "Thu, 01 Jan 2026 00:00:00 GMT")
		if r.Header.Get("Authorization") != "Bearer example" {
			t.Error("wrong credentials")
		}
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/handshake":
			calls = append(calls, "open")
			json.NewEncoder(w).Encode(hello)
		case "GET " + base + "done":
			calls = append(calls, "read")
			fmt.Fprintf(w, `{"taskId":"done","contextId":"ctx","status":"completed","output":{"summary":"fixture result"},"executionReceipt":%s}`, receipt)
		case "POST " + base + "done/receipt:verify":
			calls = append(calls, "verify")
			var proof corgi.ExecutionReceipt
			if json.NewDecoder(r.Body).Decode(&proof) != nil || proof.ReceiptID != "receipt" {
				t.Error("missing proof")
			}
			fmt.Fprint(w, `{"valid":true}`)
		case "POST " + base + "pending:cancel":
			calls = append(calls, "cancel")
			fmt.Fprint(w, `{"taskId":"pending","contextId":"ctx2","status":"canceled"}`)
		default:
			t.Error(r.URL)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cmd := exec.Command("bash", "run.sh")
	cmd.Env = append(os.Environ(), "CORGI_ENDPOINT="+srv.URL, "CORGI_API_KEY=example", "CORGI_PARENT=testing", "CORGI_EXTERNAL_ID=WS-001", "CORGI_SP7_TASK_ID=done", "CORGI_SP7_CANCEL_ID=pending", "CORGI_SP5_LIVE=")
	out, err := cmd.CombinedOutput()
	srv.Close()
	if err != nil || string(out) != "SP7_OK\n" || strings.Join(calls, ",") != "open,read,verify,cancel" {
		t.Fatal(err, string(out), calls)
	}
}
