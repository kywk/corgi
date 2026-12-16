//go:build go1.25

package corgi

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestSubprojectAC10QueryAndChanges(t *testing.T) {
	data, err := os.ReadFile("../../integration/testdata/subproject/sp3.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct{ Wire map[string]subprojectCase }
	if err = json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	cases := fixture.Wire
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		step := "batch"
		calls := 0
		s, err := NewSubprojectClient(ctx, subprojectOptions("testing", func(r *http.Request) *http.Response {
			calls++
			if step == "hundred" {
				var body struct{ ExternalProjectIDs []string }
				if json.NewDecoder(r.Body).Decode(&body) != nil || len(body.ExternalProjectIDs) != 100 {
					t.Error("invalid query size")
				}
				rows := make([]SubprojectStatusResult, 100)
				for i := range rows {
					rows[i] = SubprojectStatusResult{Index: i, Error: &SDKError{Code: "project_inaccessible"}}
				}
				data, _ := json.Marshal(map[string]any{"results": rows})
				return response(200, string(data))
			}
			return exchangeChild(t, r, cases[step])
		}))
		if err != nil {
			t.Fatal(err)
		}
		ids := []string{"WS-001", "hidden", "WS-001"}
		rows, err := s.SubprojectStatuses(ctx, ids)
		if err != nil || len(rows) != 3 || rows[1].Subproject != nil || rows[1].Error.Code != "project_inaccessible" || rows[1].Error.ExternalProjectID != "hidden" || *rows[0].Subproject != *rows[2].Subproject {
			t.Fatal(rows, err)
		}
		id := rows[0].Subproject.ID
		step = "independent"
		detail, err := s.GetSubproject(ctx, id)
		if err != nil || detail.Total != 1 || len(detail.Agents) != 1 {
			t.Fatal(detail, err)
		}
		for _, name := range []string{"renameForbidden", "archiveForbidden", "denied"} {
			step = name
			switch step {
			case "renameForbidden":
				_, err = s.Rename(ctx, id, "更名", 1)
			case "archiveForbidden":
				_, err = s.Archive(ctx, id, "完成", 2)
			case "denied":
				_, err = s.GetSubproject(ctx, id)
			}
			if api, ok := IsAPIError(err); !ok || api.StatusCode != cases[step].HTTP || api.Retryable {
				t.Fatal(step, err)
			}
		}
		step = "rename"
		updated, err := s.Rename(ctx, id, "更名", 1)
		if err != nil || updated.Revision != 2 || !updated.Permissions.Archive || updated.Name != "更名" {
			t.Fatal(updated, err)
		}
		step = "stale"
		_, err = s.Rename(ctx, id, "更名", 1)
		var sdk *SDKError
		if !errors.As(err, &sdk) || sdk.Code != "revision_conflict" || sdk.HTTPStatus != 409 || sdk.Retryable {
			t.Fatal(err)
		}
		step = "archive"
		archived, err := s.Archive(ctx, id, "完成", 2)
		if err != nil || archived.Status != "ARCHIVED" || archived.Revision != 3 {
			t.Fatal(archived, err)
		}
		step = "hundred"
		ids = strings.Fields(strings.Repeat("hidden ", 100))
		if rows, err = s.SubprojectStatuses(ctx, ids); err != nil || len(rows) != 100 {
			t.Fatal(err)
		}
		for _, bad := range [][]string{nil, append(ids, "extra"), {"bad/id"}} {
			if _, err = s.SubprojectStatuses(ctx, bad); err == nil {
				t.Fatal("invalid IDs accepted")
			}
		}
		if _, err = s.Rename(ctx, id, "", 2); err == nil {
			t.Fatal("empty name")
		}
		if _, err = s.Archive(ctx, id, "reason", 0); err == nil {
			t.Fatal("zero revision")
		}
		time.Sleep(time.Minute)
		if calls != 9 || len(s.c.refs) != 0 {
			t.Fatal(calls, len(s.c.refs))
		}
	})
}

func TestSubprojectAC11Invalidation(t *testing.T) {
	cases := runtimeCases(t)
	for _, mode := range []string{"archive", "hidden", "heartbeat"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := t.Context()
				release := make(chan struct{})
				beats := 0
				s, err := NewSubprojectClient(ctx, subprojectOptions("testing", func(r *http.Request) *http.Response {
					switch r.URL.Path {
					case "/v1/handshake":
						return exchangeChild(t, r, cases["childHello"])
					case cases["archive"].Path:
						return exchangeChild(t, r, cases["archive"])
					case cases["batch"].Path:
						return response(200, `{"results":[{"index":0,"error":{"code":"project_inaccessible","message":"Project inaccessible"}}]}`)
					case cases["partialAvailability"].Path:
						beats++
						v := cases["partialAvailability"]
						if beats == 2 {
							var snapshot ProjectResult
							json.Unmarshal(v.Response, &snapshot)
							snapshot.Agents = snapshot.Agents[:1]
							snapshot.Available = false
							snapshot.Revision++
							v.Response, _ = json.Marshal(snapshot)
							res := exchangeChild(t, r, v)
							res.Header.Set("ETag", `"restricted"`)
							return res
						}
						if beats == 3 {
							if mode == "heartbeat" {
								return response(404, string(cases["project_inaccessible"].Response))
							}
							<-release
							v.Response = []byte(strings.Replace(string(v.Response), `"revision": 2`, `"revision": 4`, 1))
						}
						return exchangeChild(t, r, v)
					}
					t.Errorf("unexpected request %v", r.URL)
					return response(400, "")
				}))
				if err != nil {
					t.Fatal(err)
				}
				a, err := s.Open(ctx, "WS-001")
				if err != nil {
					t.Fatal(err)
				}
				b, err := s.Open(ctx, "WS-001")
				if err != nil {
					t.Fatal(err)
				}
				writer := a.project.Agent("writer")
				if err = a.Refresh(ctx); err != nil || !writer.IsAvailable() {
					t.Fatal(err, writer.Status())
				}
				if err = b.Refresh(ctx); err != nil || writer.IsAvailable() {
					t.Fatal(err, writer.Status())
				}
				result, err := a.project.Result()
				if err != nil || result.Revision != 3 || len(result.Agents) != 1 {
					t.Fatal(err, result)
				}
				done := make(chan error, 1)
				go func() { done <- b.Refresh(ctx) }()
				synctest.Wait()
				state := Unauthorized
				switch mode {
				case "archive":
					state = Archived
					_, err = s.Archive(ctx, a.id, "完成", 2)
				case "hidden":
					_, err = s.SubprojectStatuses(ctx, []string{"WS-001"})
				}
				if err != nil {
					t.Fatal(err)
				}
				close(release)
				if <-done == nil || writer.IsAvailable() || a.project.Status().State != state {
					t.Fatal(a.project.Status())
				}
				if _, err = a.Invoke(ctx, "writer", SendMessageRequest{}); err == nil {
					t.Fatal("stale invocation")
				}
				a.Close()
				b.Close()
				time.Sleep(time.Minute)
				if len(s.c.refs) != 0 || beats != 3 {
					t.Fatal(len(s.c.refs), beats)
				}
			})
		})
	}
}
