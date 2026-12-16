//go:build go1.25

package corgi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func runtimeCases(t *testing.T) map[string]subprojectCase {
	cases := subprojectCases(t)
	data, err := os.ReadFile("../../integration/testdata/subproject/sp2.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct{ Wire map[string]subprojectCase }
	if err = json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	for k, item := range v.Wire {
		cases[k] = item
	}
	return cases
}

func exchangeChild(t *testing.T, r *http.Request, v subprojectCase) *http.Response {
	t.Helper()
	if r.Method != v.Method || r.URL.RequestURI() != v.Path || r.Header.Get("Authorization") != "Bearer test" || r.Header.Get("Corgi-Manifest-Hash") != "" {
		t.Errorf("unexpected %s %s", r.Method, r.URL)
	}
	if v.Body != nil {
		var got, want any
		if json.NewDecoder(r.Body).Decode(&got) != nil || json.Unmarshal(v.Body, &want) != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("unexpected body %v want %v", got, want)
		}
	}
	res := response(v.HTTP, string(v.Response))
	res.Header.Set("Date", "Thu, 01 Jan 2026 00:00:00 GMT")
	res.Header.Set("ETag", "\"partial\"")
	return res
}

func TestSubprojectAC08Execution(t *testing.T) {
	cases := runtimeCases(t)
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		steps := []string{"childHello", "partialAvailability", "partialDetail", "send", "busy", "agent_not_configured"}
		opts := subprojectOptions("testing", func(r *http.Request) *http.Response {
			if len(steps) == 0 {
				t.Errorf("unexpected %s", r.URL)
				return response(500, "")
			}
			step := steps[0]
			steps = steps[1:]
			if step == "busy" {
				return response(503, `{"error":{"code":"runtime_unavailable","message":"busy","retryable":true}}`)
			}
			return exchangeChild(t, r, cases[step])
		})
		opts.RetryPolicy = nil
		s, err := NewSubprojectClient(ctx, opts)
		if err != nil {
			t.Fatal(err)
		}
		h, err := s.Open(ctx, "WS-001")
		if err != nil {
			t.Fatal(err)
		}
		defer h.Close()
		req := SendMessageRequest{Message: Message{MessageID: "sample-1", Parts: []Part{{Text: "測試"}}}}
		denied := func(name string, httpStatus int) {
			t.Helper()
			_, err := h.Invoke(ctx, name, req)
			var e *SDKError
			if !errors.As(err, &e) || e.Code != "agent_not_configured" || e.ExternalProjectID != "WS-001" || e.AgentName != name || e.Retryable || e.HTTPStatus != httpStatus {
				t.Fatalf("denial %v %+v", err, e)
			}
		}
		denied("writer", 0)
		if err = h.Refresh(ctx); err != nil {
			t.Fatal(err)
		}
		detail, err := h.Status(ctx)
		if err != nil || detail.Status != "PARTIALLY_AVAILABLE" || detail.Available != 1 || detail.Total != 2 || detail.Agents[0].Error.AgentName != "reviewer" {
			t.Fatal(detail, err)
		}
		denied("reviewer", 0)
		task, err := h.Invoke(ctx, "writer", req)
		if err != nil || task.ID != "task_example" {
			t.Fatal(task, err)
		}
		if _, err = h.Invoke(ctx, "writer", req); err == nil {
			t.Fatal("503 replayed")
		} else if api, ok := IsAPIError(err); !ok || api.StatusCode != 503 {
			t.Fatal(err)
		}
		denied("writer", 409)
		denied("writer", 0)
		if len(steps) != 0 {
			t.Fatal(steps)
		}
	})
}

func TestSubprojectAC01Handshake(t *testing.T) {
	cases := runtimeCases(t)
	var hello PlanResult
	if err := json.Unmarshal(cases["childHello"].Response, &hello); err != nil {
		t.Fatal(err)
	}
	child := hello.Projects[0]
	opts := subprojectOptions(child.ID, func(r *http.Request) *http.Response { return exchangeChild(t, r, cases["directHello"]) })
	plan, err := Plan(t.Context(), opts)
	if err != nil || *plan.Projects[0].ParentProjectID != *child.ParentProjectID {
		t.Fatal(plan, err)
	}
	for name, edit := range map[string]func(*ProjectResult){
		"self":    func(p *ProjectResult) { p.ParentProjectID = &p.ID },
		"missing": func(p *ProjectResult) { p.ParentProjectID = nil },
		"wrong":   func(p *ProjectResult) { id := "prj_019b4a2e-7c12-7000-8000-123456789ab9"; p.ParentProjectID = &id },
		"create":  func(p *ProjectResult) { p.Permissions.CreateSubproject = true },
		"index":   func(p *ProjectResult) { n := 1; p.Index = &n },
	} {
		t.Run(name, func(t *testing.T) {
			hello.Projects[0] = child
			edit(&hello.Projects[0])
			b, _ := json.Marshal(hello)
			s, err := NewSubprojectClient(t.Context(), subprojectOptions(*child.ParentProjectID, func(*http.Request) *http.Response { return response(200, string(b)) }))
			if err != nil {
				t.Fatal(err)
			}
			var problem *SDKError
			if _, err = s.Open(t.Context(), "WS-001"); !errors.As(err, &problem) || problem.Code != "invalid_response" || problem.ExternalProjectID != "WS-001" {
				t.Fatal(err)
			}
		})
	}
	for _, code := range []string{"unauthenticated", "credential_suspended", "project_inaccessible"} {
		t.Run(code, func(t *testing.T) {
			v := cases[code]
			if code == "project_inaccessible" {
				v.HTTP = 200
				hello.Projects = []ProjectResult{}
				var mixed PlanResult
				if err := json.Unmarshal(cases["mixedVisibility"].Response, &mixed); err != nil {
					t.Fatal(err)
				}
				// Go sends one selector per request. Rebase the hidden row.
				hello.Errors = mixed.Errors
				*hello.Errors[0].Index = 0
				v.Response, _ = json.Marshal(hello)
			}
			s, err := NewSubprojectClient(t.Context(), subprojectOptions("testing", func(*http.Request) *http.Response { return response(v.HTTP, string(v.Response)) }))
			if err != nil {
				t.Fatal(err)
			}
			var problem *SDKError
			if _, err = s.Open(t.Context(), "hidden"); !errors.As(err, &problem) || problem.Code != code || problem.ExternalProjectID != "hidden" || problem.Retryable {
				t.Fatal(err)
			}
			if problem.HTTPStatus != v.HTTP || v.HTTP == 401 && !s.c.invalid {
				t.Fatal(problem)
			}
		})
	}
}

func TestSubprojectAC09Lifecycle(t *testing.T) {
	cases := runtimeCases(t)
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		var page SubprojectPage
		for i := 1; i <= 100; i++ {
			page.Subprojects = append(page.Subprojects, SubprojectSummary{ID: fmt.Sprintf("prj_019b4a2e-7c12-7000-8000-%012d", i), ParentProjectID: "prj_019b4a2e-7c12-7000-8000-123456789ab0", ExternalProjectID: fmt.Sprint(i), Status: "PENDING_CONFIGURATION", Revision: 1})
		}
		body, _ := json.Marshal(page)
		var hellos, beats atomic.Int32
		release := make(chan struct{})
		opts := subprojectOptions("testing", func(r *http.Request) *http.Response {
			switch r.URL.RequestURI() {
			case "/v1/projects/testing/subprojects?limit=100":
				return response(200, string(body))
			case "/v1/handshake":
				hellos.Add(1)
				var req struct {
					Projects []struct {
						Subproject struct{ ExternalProjectID string }
					}
				}
				if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Projects) != 1 {
					t.Error("invalid selector")
					return response(400, "")
				}
				for _, item := range page.Subprojects[:3] {
					if req.Projects[0].Subproject.ExternalProjectID == item.ExternalProjectID {
						return response(200, strings.ReplaceAll(string(cases["childHello"].Response), "prj_019b4a2e-7c12-7000-8000-123456789ab1", item.ID))
					}
				}
			default:
				for _, item := range page.Subprojects[:3] {
					if r.URL.RequestURI() == "/v1/projects/"+item.ID+"/availability" {
						beats.Add(1)
						<-release
						var result ProjectResult
						json.Unmarshal(cases["partialAvailability"].Response, &result)
						result.ID = item.ID
						return snapshotResponse(result, "partial")
					}
				}
			}
			t.Errorf("unexpected %v", r.URL)
			return response(400, "")
		})
		s, err := NewSubprojectClient(ctx, opts)
		if err != nil {
			t.Fatal(err)
		}
		list, err := s.ListSubprojects(ctx, ListSubprojectsQuery{Limit: 100})
		if err != nil || len(list.Subprojects) != 100 {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Second)
		if hellos.Load()+beats.Load() != 0 {
			t.Fatal("list started discovery")
		}
		open := func(id string) *Subproject {
			h, err := s.Open(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			return h
		}
		a, b, c, duplicate := open("1"), open("2"), open("3"), open("1")
		a.Close()
		a.Close()
		time.Sleep(12 * time.Second)
		synctest.Wait()
		refreshed := make(chan error, 1)
		go func() { refreshed <- duplicate.Refresh(ctx) }()
		synctest.Wait()
		if hellos.Load() != 3 || beats.Load() != 3 {
			t.Fatal(hellos.Load(), beats.Load())
		}
		b.Close()
		c.Close()
		old := b.project
		reopened := open("2")
		close(release)
		if err := <-refreshed; err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if old.Status().State != Closed || reopened.project.Status().Available || !duplicate.project.Status().Available {
			t.Fatal("late response or shared close")
		}
		duplicate.Close()
		reopened.Close()
		time.Sleep(time.Minute)
		synctest.Wait()
		if hellos.Load() != 4 || beats.Load() != 3 || len(s.c.refs) != 0 {
			t.Fatal(hellos.Load(), beats.Load(), len(s.c.refs))
		}
		if err := a.Refresh(ctx); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	})
}

func TestSubprojectAC08States(t *testing.T) {
	cases := runtimeCases(t)
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		var detail SubprojectDetail
		if err := json.Unmarshal(cases["partialDetail"].Response, &detail); err != nil {
			t.Fatal(err)
		}
		var snapshot ProjectResult
		var state string
		opts := subprojectOptions("testing", func(r *http.Request) *http.Response {
			switch r.URL.Path {
			case "/v1/handshake":
				return exchangeChild(t, r, cases["childHello"])
			case cases["partialDetail"].Path:
				if state == "denied" {
					return response(404, string(cases["project_inaccessible"].Response))
				}
				body, _ := json.Marshal(detail)
				return response(200, string(body))
			case cases["partialAvailability"].Path:
				item := cases["partialAvailability"]
				item.Response, _ = json.Marshal(snapshot)
				return exchangeChild(t, r, item)
			}
			t.Errorf("unexpected %v", r.URL)
			return response(400, "")
		})
		s, err := NewSubprojectClient(ctx, opts)
		if err != nil {
			t.Fatal(err)
		}
		h, err := s.Open(ctx, "WS-001")
		if err != nil {
			t.Fatal(err)
		}
		defer h.Close()
		for i, next := range []string{"PENDING_CONFIGURATION", "PARTIALLY_AVAILABLE", "AVAILABLE", "UNAVAILABLE", "SUSPENDED", "AVAILABLE", "ARCHIVED"} {
			state = next
			detail.Status, detail.Revision = state, int64(i+2)
			snapshot = ProjectResult{}
			if err = json.Unmarshal(cases["partialAvailability"].Response, &snapshot); err != nil {
				t.Fatal(err)
			}
			snapshot.Revision = detail.Revision
			writer, reviewer := snapshot.Agents[1], snapshot.Agents[0]
			switch state {
			case "PENDING_CONFIGURATION":
				writer = reviewer
				writer.Name = "writer"
			case "AVAILABLE":
				reviewer = writer
				reviewer.Name, reviewer.BindingID = "reviewer", "bind_reviewer"
			case "UNAVAILABLE", "SUSPENDED", "ARCHIVED":
				writer.Available, writer.Ready, writer.Online, writer.Reason = false, false, "offline", "agent_offline"
				if state != "UNAVAILABLE" {
					writer.Reason, reviewer.Reason = "project_suspended", "project_suspended"
				}
			}
			snapshot.Agents = []AgentStatus{reviewer, writer}
			snapshot.Available = writer.Available
			detail.Agents = snapshot.Agents
			detail.Available, detail.Configured = 0, 0
			for _, a := range detail.Agents {
				if a.Available {
					detail.Available++
				}
				if a.BindingID != "" {
					detail.Configured++
				}
			}
			got, err := h.Status(ctx)
			if err != nil || got.Status != state || got.Configured != detail.Configured || got.Available != detail.Available {
				t.Fatal(got, err)
			}
			if err = h.Refresh(ctx); err != nil || h.project.Agent("writer").IsAvailable() != writer.Available || h.project.Agent("reviewer").IsAvailable() != reviewer.Available {
				t.Fatal(err, h.project.Status())
			}
		}
		state = "denied"
		if _, err = h.Status(ctx); err == nil || h.project.Status().State != Unauthorized || h.project.Agent("writer").IsAvailable() {
			t.Fatal(err, h.project.Status())
		}
	})
}
