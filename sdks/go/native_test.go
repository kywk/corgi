//go:build go1.25

package corgi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestNativeMessages(t *testing.T) {
	wire, ids := boundFixture(t)
	for _, source := range []string{"discover", "manifest", "hybrid"} {
		t.Run(source, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var h PlanResult
				json.Unmarshal(wire["helloA"].Response, &h)
				p := &h.Projects[0]
				p.Agents = p.Agents[:1]
				p.Agents[0].Name = "reader"
				p.Agents[0].Ready = false
				p.Agents[0].Reason = "capacity_busy"
				p.Permissions.Actions = append(p.Permissions.Actions, "resume")
				if source == "manifest" {
					p.Permissions.Actions = p.Permissions.Actions[1:]
				}
				hello, _ := json.Marshal(h)
				var calls int
				var first string
				const task = `{"taskId":"T","contextId":"C","status":"input_required","output":{"n":1}}`
				o := registrationOptions(func(r *http.Request) *http.Response {
					if r.URL.Path == "/v1/handshake" {
						return response(200, string(hello))
					}
					calls++
					b, _ := io.ReadAll(r.Body)
					var m map[string]any
					json.Unmarshal(b, &m)
					path := "/v1/projects/" + ids["A"] + "/messages:"
					if r.Method != "POST" || r.Header.Get("Content-Type") != MediaTypeJSON || r.Header.Get("A2A-Version") != "" ||
						r.Header.Get("Authorization") != "Bearer K" || m["name"] != "reader" || m["bindingId"] != "bind_x" ||
						m["bindingRevision"] != float64(1) || m["messageId"] == "" || m["messageId"] == nil ||
						m["message"] != nil || (source != "discover") != (m["manifestHash"] != nil) {
						t.Errorf("%v %s", r.URL, b)
					}
					if calls <= 2 {
						if r.URL.Path != path+"send" || m["input"] != "hi" || m["taskId"] != nil {
							t.Error(r.URL, string(b))
						}
						if calls == 1 {
							first = string(b)
							return response(503, "")
						}
						if first != string(b) {
							t.Error("retry changed payload")
						}
						return response(200, task)
					}
					if m["taskId"] != "T" || m["contextId"] != "C" {
						t.Error(string(b))
					}
					if calls == 3 && r.URL.Path == path+"send" && strings.Contains(string(b), `"input":{"ok":true}`) {
						return response(200, task)
					}
					if calls == 4 && r.URL.Path == path+"stream" && r.Header.Get("Accept") == MediaTypeSSE {
						return response(200, "data: "+task+"\n\ndata: "+strings.Replace(task, "input_required", "completed", 1)+"\n\n")
					}
					t.Error(r.URL, string(b))
					return response(400, "")
				})
				o.Source = source
				if source == "discover" {
					o.Manifest = nil
					o.Projects = []string{"demo-a"}
				}
				ctx := context.Background()
				c, err := Connect(ctx, o)
				if err != nil {
					t.Fatal(err)
				}
				defer c.Close()
				synctest.Wait()
				a := c.Agent("reader")
				req := SendMessageRequest{Message: Message{Parts: []Part{NewTextPart("hi")}}}
				got, err := a.SendMessage(ctx, req)
				if err != nil || got.ID != "T" || got.Status.State != "input_required" || got.Output == nil {
					t.Fatal(got, err)
				}
				if _, err = c.Project(ids["A"]).Agent("reader").ResumeInput(ctx, "T", "C", map[string]any{"ok": true}); err != nil {
					t.Fatal(err)
				}
				req.Message.TaskID = "T"
				req.Message.ContextID = "C"
				stream, err := a.StreamMessage(ctx, req)
				if err != nil {
					t.Fatal(err)
				}
				defer stream.Close()
				if !stream.Next() || stream.Event().Task.ID != "T" || !stream.Next() || stream.Event().Task.Status.State != "completed" || stream.Next() || stream.Err() != nil {
					t.Fatal(stream.Err())
				}
				if _, err = a.ResumeInput(ctx, "T", "wrong", map[string]any{}); err == nil {
					t.Fatal("context changed")
				}
				if calls != 4 {
					t.Fatal(calls)
				}
			})
		})
	}
}

func TestNativeRejection(t *testing.T) {
	wire, _ := boundFixture(t)
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		c := connectTest(t, []string{"demo-a"}, func(r *http.Request) *http.Response {
			if r.URL.Path == "/v1/handshake" {
				return response(200, string(wire["helloA"].Response))
			}
			if r.Method == "GET" {
				if calls == 1 {
					var h PlanResult
					json.Unmarshal(wire["helloA"].Response, &h)
					return snapshotResponse(h.Projects[0], "updated")
				}
				return response(503, "")
			}
			calls++
			if calls == 1 {
				return response(409, `{"error":{"code":"version_conflict","traceId":"tr"}}`)
			}
			return response(403, `{"error":{"code":"resource_revoked"}}`)
		})
		defer c.Close()
		synctest.Wait()
		a := c.Agent("x")
		var e *SDKError
		if err := send(a, "one"); !errors.As(err, &e) || e.TraceID != "tr" || e.Category != "VersionConflictError" {
			t.Fatal(err)
		}
		if a.IsAvailable() || calls != 1 || a.Refresh(context.Background()) != nil {
			t.Fatal(a.Status(), calls)
		}
		if send(a, "two") == nil || a.IsAvailable() || send(a, "three") == nil || calls != 2 {
			t.Fatal(a.Status(), calls)
		}
		time.Sleep(90 * time.Second)
		if c.Agent("y").IsAvailable() {
			t.Fatal("expired")
		}
	})
}

func TestNativePinsAndStreamIsolation(t *testing.T) {
	wire, _ := boundFixture(t)
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		c := connectTest(t, []string{"demo-a"}, func(r *http.Request) *http.Response {
			if r.URL.Path == "/v1/handshake" {
				return response(200, strings.Replace(string(wire["helloA"].Response), `"invoke"`, `"invoke","resume"`, 1))
			}
			calls++
			if !strings.HasSuffix(r.URL.Path, "/messages:stream") {
				t.Error(r.URL)
			}
			return response(200, "data: "+`{"taskId":"t","contextId":"c","status":"working"}`+"\n\ndata: "+`{"taskId":"other","contextId":"c","status":"completed"}`+"\n\n")
		})
		defer c.Close()
		synctest.Wait()
		ctx := context.Background()
		a := c.Agent("x")
		req := SendMessageRequest{Message: Message{Parts: []Part{NewTextPart("hi")}}}
		if task, err := a.SendAndWait(ctx, req); err == nil || task.ID != "t" {
			t.Fatal(task, err)
		}
		if _, err := a.ResumeInput(ctx, "t", "other", map[string]any{}); err == nil {
			t.Fatal("changed context")
		}
		if _, err := c.Agent("y").ResumeInput(ctx, "t", "c", map[string]any{}); err == nil {
			t.Fatal("changed binding")
		}
		p := c.Project("")
		c.mu.Lock()
		target := p.targets["x"]
		target.BindingRevision++
		p.targets["x"] = target
		c.mu.Unlock()
		req.Message.TaskID = "t"
		req.Message.ContextID = "c"
		if _, err := a.StreamMessage(ctx, req); err == nil {
			t.Fatal("switched stream revision")
		}
		if _, err := a.ResumeInput(ctx, "t", "c", map[string]any{}); err == nil {
			t.Fatal("switched send revision")
		}
		if calls != 1 {
			t.Fatal(calls)
		}
	})
}

func TestExternalRejectsGatewayAlias(t *testing.T) {
	const base = "https://gateway.example/prefix/v1/projects/demo/agents/x"
	client, err := NewClient(Config{TokenProvider: StaticTokenProvider("K"), HTTPClient: &http.Client{Transport: transportFunc(func(r *http.Request) *http.Response {
		if r.Method != "GET" {
			t.Error(r.URL)
		}
		return response(200, `{"supportedInterfaces":[{"protocolVersion":"1.0","protocolBinding":"HTTP+JSON","url":"`+base+`/http"}]}`)
	})}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = client.FromHTTPBaseURL(base + "/http"); err == nil {
		t.Fatal("direct alias")
	}
	if _, err = client.FromCardURL(base + "/.well-known/agent-card.json"); err == nil {
		t.Fatal("alias card")
	}
	agent, err := client.FromCardURL("https://gateway.example/card")
	if err != nil {
		t.Fatal(err)
	}
	if err = send(agent, "card"); err == nil {
		t.Fatal("alias from card")
	}
}

func TestNativeAdmission(t *testing.T) {
	wire, _ := boundFixture(t)
	for _, tc := range []struct {
		name   string
		change func(*AgentStatus)
	}{
		{"missing-version", func(a *AgentStatus) { a.BindingRevision = 0 }},
		{"oversize-version", func(a *AgentStatus) { a.BindingRevision = 1 << 53 }},
		{"missing-binding", func(a *AgentStatus) { a.BindingID = "" }},
		{"unavailable", func(a *AgentStatus) { a.Available = false }},
		{"pending", func(a *AgentStatus) { a.PendingApproval = true }},
		{"expired", func(a *AgentStatus) { a.StatusValidUntil = time.Unix(1, 0) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var h PlanResult
				if err := json.Unmarshal(wire["helloA"].Response, &h); err != nil {
					t.Fatal(err)
				}
				tc.change(&h.Projects[0].Agents[0])
				b, _ := json.Marshal(h)
				c := connectTest(t, []string{"demo-a"}, func(r *http.Request) *http.Response {
					if r.URL.Path != "/v1/handshake" {
						t.Error(r.URL)
					}
					return response(200, string(b))
				})
				defer c.Close()
				synctest.Wait()
				a := c.Agent("x")
				req := SendMessageRequest{Message: Message{Parts: []Part{NewTextPart("hi")}}}
				if a.IsAvailable() || send(a, "blocked") == nil {
					t.Fatal(a.Status())
				}
				if _, err := a.StreamMessage(context.Background(), req); err == nil {
					t.Fatal("stream allowed")
				}
			})
		})
	}
}

func TestTaskBudgetDenials(t *testing.T) {
	wire, ids := boundFixture(t)
	for code, status := range map[string]int{"task_budget_exhausted": 409, "task_price_unavailable": 403} {
		t.Run(code, func(t *testing.T) {
			a2a := ParseAPIError(&http.Response{StatusCode: 403}, []byte(`{"error":{"code":403,"details":[{"reason":"`+code+`"},{"reason":"PERMISSION_DENIED"}]}}`))
			if a2a.Code != code || a2a.Retryable {
				t.Fatal(a2a)
			}
			synctest.Test(t, func(t *testing.T) {
				calls := 0
				c := connectTest(t, []string{"demo-a"}, func(r *http.Request) *http.Response {
					if r.URL.Path == "/v1/handshake" {
						return response(200, string(wire["helloA"].Response))
					}
					if r.URL.Path != "/v1/projects/"+ids["A"]+"/messages:send" {
						t.Errorf("unexpected path %s", r.URL.Path)
					}
					calls++
					return response(status, `{"error":{"code":"`+code+`","retryable":true}}`)
				})
				defer c.Close()
				synctest.Wait()
				a := c.Agent("x")
				err := send(a, "budget")
				var e *SDKError
				if !errors.As(err, &e) || e.Code != code || e.Retryable || calls != 1 || !a.IsAvailable() {
					t.Fatal(err, calls, a.Status())
				}
			})
		})
	}
}
