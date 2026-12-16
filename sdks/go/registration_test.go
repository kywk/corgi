//go:build go1.25

package corgi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func registrationOptions(f transportFunc) Options {
	return Options{Endpoint: "https://gateway.example", APIKey: "K", HTTPClient: &http.Client{Transport: f}, Manifest: &ManifestInput{Document: &ManifestDocument{
		ManifestVersion: "1.0", Project: "demo-a", Namespace: "erp", AccessClient: "ac_demo",
		Agents: []ManifestAgent{{Name: "reader", RequiredSkills: []any{"erp.read"}}, {Name: "writer"}},
		Skills: []ManifestResource{{Name: "read", Content: "read body"}, {Name: "write", Content: "write body"}},
	}}}
}

func manifestHello(t *testing.T, missing []ResourceIndex) string {
	t.Helper()
	wire, _ := fixture(t)
	var h PlanResult
	if err := json.Unmarshal(wire["helloA"].Response, &h); err != nil {
		t.Fatal(err)
	}
	p := &h.Projects[0]
	p.Permissions.Actions = []string{"requestAgent", "registerSkill"}
	p.Missing = missing
	p.Agents = []AgentStatus{{Name: "writer", Online: "unknown", Registration: "rejected", Reason: "rejected", Error: &SDKError{Code: "rejected", Message: "declined", TraceID: "trace1", ActionRequired: "consumer"}}}
	b, _ := json.Marshal(h)
	return string(b)
}

const pendingBody = `{"registrationId":"reg_demo","items":[{"itemId":"item_reader","kind":"agent","name":"reader","status":"pending_review","revision":1,"actionRequired":"admin"}],"errors":[{"index":1,"code":"permission_denied","message":"not allowed","actionRequired":"admin","traceId":"trace2","retryable":false}]}`

func TestRegistrationControl(t *testing.T) {
	_, ids := fixture(t)
	m, err := Validate(*registrationOptions(nil).Manifest)
	if err != nil {
		t.Fatal(err)
	}
	missing := m.Resources[:1]
	hello := manifestHello(t, missing)
	expected, _ := m.Registration(missing)
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		var hellos, posts int
		o := registrationOptions(func(r *http.Request) *http.Response {
			body, _ := io.ReadAll(r.Body)
			if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer K" {
				t.Error(r.Method)
			}
			switch r.URL.Path {
			case "/v1/handshake":
				hellos++
				var req struct{ Projects []json.RawMessage }
				want, _ := m.HandshakeProject("manifest")
				if json.Unmarshal(body, &req) != nil || len(req.Projects) != 1 || string(req.Projects[0]) != string(want) || strings.Contains(string(body), "read body") {
					t.Error("unexpected handshake")
				}
				return response(200, hello)
			case "/v1/projects/" + ids["A"] + "/registrations":
				posts++
				if string(body) != string(expected) || strings.Contains(string(body), "write body") {
					t.Error("incorrect supplement")
				}
				if posts == 1 {
					return response(201, pendingBody)
				}
				return response(200, pendingBody)
			default:
				t.Error(r.URL)
				return response(400, "")
			}
		})
		plan, err := Plan(ctx, o)
		if err != nil || hellos != 1 || posts != 0 || plan.Workspace.Name != "Demo" || plan.APIKey.Name != "K" || plan.Projects[0].Agents[0].Reason != "unassigned" || !reflect.DeepEqual(plan.Projects[0].Missing, missing) {
			t.Fatal(plan, err)
		}
		reg, err := Register(ctx, o)
		if err != nil || posts != 1 || reg.Projects[0].Registration.RegistrationID != "reg_demo" || reg.Projects[0].Registration.Errors[0].Category != "AuthorizationError" {
			t.Fatal(reg, err)
		}
		for _, mode := range []string{"auto", "verify-only"} {
			o.Registration = mode
			c, err := Connect(ctx, o)
			if err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
			p := c.Project(ids["A"])
			result, err := p.Result()
			if err != nil || p.IsAvailable() || p.Status().State != Available || posts != 2 || len(result.Agents) != 2 || result.Agents[1].Error.TraceID != "trace1" {
				t.Fatal(result, err)
			}
			result.Agents[1].Error.Code = "mutated"
			if p2, _ := p.Result(); p2.Agents[1].Error.Code != "rejected" {
				t.Fatal("mutable snapshot")
			}
			a := c.Agent("reader")
			if mode == "auto" && a.Status().Registration != "pending_review" || mode == "verify-only" && (result.Registration != nil || a.Status().Reason != "unassigned") {
				t.Fatal(a.Status())
			}
			if _, err = p.ListAgents(ctx, ""); err == nil {
				t.Fatal("discovery allowed")
			}
			if _, err = a.DiscoverCard(ctx); err == nil {
				t.Fatal("card allowed")
			}
			if send(a, "blocked") == nil || send(c.Agent("other"), "blocked") == nil {
				t.Fatal("alias allowed")
			}
			if _, err = a.StreamMessage(ctx, SendMessageRequest{}); err == nil {
				t.Fatal("stream allowed")
			}
			c.Close()
			time.Sleep(time.Minute)
		}
		var sdk *SDKError
		if _, err = Register(ctx, o); !errors.As(err, &sdk) || sdk.Category != "ConfigurationError" || hellos != 4 || posts != 2 {
			t.Fatal(err, hellos, posts)
		}
	})
}

func TestControlRetryCancel(t *testing.T) {
	hello := manifestHello(t, []ResourceIndex{})
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		var calls int
		var body string
		o := registrationOptions(func(r *http.Request) *http.Response {
			if r.URL.Path == "/v1/handshake" {
				return response(200, hello)
			}
			b, _ := io.ReadAll(r.Body)
			if body != "" && body != string(b) {
				t.Error("changed submission")
			}
			body = string(b)
			calls++
			res := response(429, `{"error":{"code":"rate_limited","message":"wait","retryable":true,"reasons":["quota"],"traceId":"trace","actionRequired":"none","retryAfter":14}}`)
			res.Header.Set("Retry-After", "12")
			return res
		})
		start := time.Now()
		_, err := Register(ctx, o)
		var sdk *SDKError
		if calls != 3 || time.Since(start) != 28*time.Second || !errors.As(err, &sdk) || sdk.Category != "RateLimitError" || sdk.RetryAfter != 14 || sdk.TraceID != "trace" || len(sdk.Reasons) != 1 || !sdk.Retryable {
			t.Fatal(calls, time.Since(start), err)
		}
		o.MaxAttempts = 1
		if _, err = Register(ctx, o); err == nil || calls != 4 {
			t.Fatal(err, calls)
		}
		o.MaxAttempts = 3
		short, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		if _, err = Register(short, o); !errors.Is(err, context.DeadlineExceeded) || calls != 5 {
			t.Fatal(err, calls)
		}
		c, err := Connect(ctx, o)
		if err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		c.Close()
		time.Sleep(time.Minute)
		if calls != 6 {
			t.Fatal(calls)
		}
	})
}

func TestControlScope(t *testing.T) {
	wire, ids := fixture(t)
	ctx := context.Background()
	var calls int
	body := string(wire["helloA"].Response)
	o := registrationOptions(func(r *http.Request) *http.Response {
		calls++
		return response(200, body)
	})
	o.Source = "hybrid"
	o.Manifest.Document.Project = ids["A"]
	body = strings.Replace(body, `"slug": "demo-a"`, `"slug": null`, 1)
	r, err := Plan(ctx, o)
	if err != nil || len(r.Projects[0].Agents) != 2 || r.Projects[0].Slug != nil {
		t.Fatal(r, err)
	}
	var sdk *SDKError
	for _, tc := range []struct{ body, code string }{
		{strings.Replace(body, "ac_demo", "ac_other", 1), "access_client_mismatch"},
		{strings.Replace(body, `"discover"`, `"requestAgent"`, 1), "permission_denied"},
		{strings.Replace(body, `"agents": []`, `"agents": [{"name":"reader","bindingId":"bind_x","bindingRevision":1},{"name":"reader","bindingId":"bind_y","bindingRevision":2}]`, 1), "version_conflict"},
		{`{"projects":["demo-a"]}`, "invalid_response"},
	} {
		body = tc.body
		if _, err = Register(ctx, o); !errors.As(err, &sdk) || sdk.Code != tc.code {
			t.Fatal(tc.code, err)
		}
	}
	o.ProjectOptions = []ProjectOptions{{Manifest: o.Manifest}, {Ref: "invalid--slug"}}
	o.Manifest = nil
	if _, err = Connect(ctx, o); !errors.As(err, &sdk) || sdk.Category != "ConfigurationError" || calls != 5 {
		t.Fatal(err, calls)
	}
}

func TestPlanProjectErrorsKeepInputIndexes(t *testing.T) {
	wire, ids := fixture(t)
	requests := 0
	o := registrationOptions(func(r *http.Request) *http.Response {
		requests++
		if requests == 1 {
			return response(200, string(wire["helloC"].Response))
		}
		return response(200, string(wire["helloA"].Response))
	})
	o.Manifest = nil
	o.ProjectOptions = []ProjectOptions{{Ref: ids["C"]}, {Ref: "demo-a"}}
	result, err := Plan(context.Background(), o)
	var problem *SDKError
	if !errors.As(err, &problem) || problem.Category != "AuthorizationError" || len(result.Errors) != 1 || *result.Errors[0].Index != 0 || len(result.Projects) != 1 || *result.Projects[0].Index != 1 || result.Projects[0].ID != ids["A"] {
		t.Fatal(result, err)
	}
}

func TestNoSubmissionForPendingOrInvalidIndex(t *testing.T) {
	m, err := Validate(*registrationOptions(nil).Manifest)
	if err != nil {
		t.Fatal(err)
	}
	bad := m.Resources[0]
	bad.ContentHash = m.Resources[1].ContentHash
	invalid := manifestHello(t, []ResourceIndex{bad})
	pending := manifestHello(t, []ResourceIndex{})
	synctest.Test(t, func(t *testing.T) {
		var requests int
		o := registrationOptions(func(r *http.Request) *http.Response {
			requests++
			if requests == 1 {
				return response(200, invalid)
			}
			return response(200, pending)
		})
		var sdk *SDKError
		if _, err := Register(context.Background(), o); !errors.As(err, &sdk) || sdk.Code != "hash_mismatch" {
			t.Fatal(err)
		}
		o.Manifest.Document.Agents = o.Manifest.Document.Agents[1:]
		c, err := Connect(context.Background(), o)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		synctest.Wait()
		if requests != 2 || c.Agent("writer").Status().Registration != "rejected" {
			t.Fatal(requests, c.Agent("writer").Status())
		}
	})
}

func TestAC01ProjectBoundary(t *testing.T) {
	raw, err := os.ReadFile("../../integration/testdata/subproject/handshake.json")
	if err != nil {
		t.Fatal(err)
	}
	var sample struct {
		Request  map[string]any
		Response json.RawMessage
	}
	if err := json.Unmarshal(raw, &sample); err != nil {
		t.Fatal(err)
	}
	opts := registrationOptions(func(r *http.Request) *http.Response {
		var got map[string]any
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil || !reflect.DeepEqual(got, sample.Request) {
			t.Errorf("unexpected handshake: %v (%v)", got, err)
		}
		return response(200, string(sample.Response))
	})
	opts.Manifest = nil
	opts.Projects = []string{"accounting"}
	plan, err := Plan(t.Context(), opts)
	if err != nil || len(plan.Projects) != 1 {
		t.Fatal(plan, err)
	}
	p := plan.Projects[0]
	if p.ID != "prj_019b4a2e-7c12-7000-8000-123456789abc" || p.ParentProjectID != nil || p.Permissions.CreateSubproject {
		t.Fatal(p)
	}
	var forged PlanResult
	if err := json.Unmarshal(sample.Response, &forged); err != nil {
		t.Fatal(err)
	}
	forged.Projects[0].Permissions.CreateSubproject = true
	sample.Response, err = json.Marshal(forged)
	if err != nil {
		t.Fatal(err)
	}
	var problem *SDKError
	if _, err := Plan(t.Context(), opts); !errors.As(err, &problem) || problem.Code != "invalid_response" {
		t.Fatalf("unexpected error: %v", err)
	}
}
