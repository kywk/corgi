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
	"testing/iotest"
	"testing/synctest"
	"time"
)

type subprojectCase struct {
	Method, Path             string
	Headers, ResponseHeaders map[string]string
	HTTP                     int
	Body, Response           json.RawMessage
}

func subprojectCases(t *testing.T) map[string]subprojectCase {
	t.Helper()
	data, err := os.ReadFile("../../integration/testdata/subproject/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases struct{ Wire map[string]subprojectCase }
	if err = json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	return cases.Wire
}

func subprojectOptions(parent string, f transportFunc) Options {
	return Options{Endpoint: "https://gateway.example", APIKey: "test", Projects: []string{parent}, HTTPClient: &http.Client{Transport: f}, RetryPolicy: &RetryPolicy{DisableRetries: true}}
}

func TestSubprojectVectors(t *testing.T) {
	cases := subprojectCases(t)
	for name, v := range cases {
		// The typed request cannot inject extra fields, and an omitted key is generated.
		create := v.Method == "POST" && strings.HasSuffix(v.Path, "/subprojects")
		read := v.Method == "GET" && strings.Contains(v.Path, "/subprojects")
		if (!create && !read) || strings.HasPrefix(name, "inject") || name == "missingKey" {
			continue
		}
		t.Run(name, func(t *testing.T) {
			segments := strings.Split(v.Path, "/")
			calls := 0
			opts := subprojectOptions(segments[3], func(r *http.Request) *http.Response {
				calls++
				if r.Method != v.Method || r.URL.RequestURI() != v.Path || r.Header.Get("Authorization") != "Bearer test" || r.Header.Get("Idempotency-Key") != v.Headers["Idempotency-Key"] {
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
				}
				if v.Method == "POST" {
					var got, want any
					if json.NewDecoder(r.Body).Decode(&got) != nil || json.Unmarshal(v.Body, &want) != nil || !reflect.DeepEqual(got, want) {
						t.Errorf("unexpected body %v", got)
					}
				}
				res := response(v.HTTP, string(v.Response))
				for k, h := range v.ResponseHeaders {
					res.Header.Set(k, h)
				}
				return res
			})
			client, err := NewSubprojectClient(t.Context(), opts)
			if err != nil {
				t.Fatal(err)
			}
			var item *SubprojectSummary
			var req CreateSubprojectRequest
			switch {
			case v.Method == "POST":
				if err = json.Unmarshal(v.Body, &req); err != nil {
					t.Fatal(err)
				}
				req.IdempotencyKey = v.Headers["Idempotency-Key"]
				item, err = client.CreateSubproject(t.Context(), req)
			case name == "list":
				item, err = client.Subproject(t.Context(), "..")
			default:
				var d *SubprojectDetail
				d, err = client.GetSubproject(t.Context(), segments[5])
				if err == nil {
					item = &d.SubprojectSummary
					if len(d.Agents) != d.Total || len(d.Agents) == 0 || d.Agents[len(d.Agents)-1].Name != "reviewer" || name == "independent" && len(d.Agents) != 1 {
						t.Fatal(d)
					}
					for _, a := range d.Agents {
						if a.Error == nil || a.Error.Code != "agent_not_configured" || a.Error.ExternalProjectID != item.ExternalProjectID || a.Error.Retryable || a.BindingID != "" {
							t.Fatal(a)
						}
					}
				}
			}
			if v.HTTP >= 400 {
				var want struct{ Error SDKError }
				if json.Unmarshal(v.Response, &want) != nil {
					t.Fatal("invalid vector")
				}
				var problem *SDKError
				if !errors.As(err, &problem) || problem.Code != want.Error.Code {
					t.Fatal(err)
				}
				if v.HTTP == 400 {
					if calls != 0 {
						t.Fatal("invalid request sent")
					}
					return
				}
				api, ok := IsAPIError(err)
				if !ok || api.StatusCode != v.HTTP || problem.ExternalProjectID != req.ExternalProjectID || problem.Retryable != (v.HTTP == 429) || v.HTTP == 429 && problem.RetryAfter != 12 {
					t.Fatal(err)
				}
			} else {
				if err != nil || item.Status != "PENDING_CONFIGURATION" || item.ID == "" || item.Revision != 1 {
					t.Fatal(item, err)
				}
			}
			if calls != 1 {
				t.Fatal(calls)
			}
		})
	}
}

func TestSubprojectParentHandshake(t *testing.T) {
	v := subprojectCases(t)["parentHello"]
	opts := subprojectOptions("testing", func(r *http.Request) *http.Response {
		if r.URL.Path != v.Path {
			t.Fatal(r.URL)
		}
		return response(v.HTTP, string(v.Response))
	})
	plan, err := Plan(t.Context(), opts)
	if err != nil || !plan.Projects[0].Permissions.CreateSubproject || plan.Projects[0].ParentProjectID != nil {
		t.Fatal(plan, err)
	}
}

func TestSubprojectRetry(t *testing.T) {
	cases := subprojectCases(t)
	for _, key := range []string{"", "provided/key"} {
		synctest.Test(t, func(t *testing.T) {
			var bodies, keys []string
			opts := subprojectOptions("testing", func(r *http.Request) *http.Response {
				data, _ := io.ReadAll(r.Body)
				bodies = append(bodies, string(data))
				keys = append(keys, r.Header.Get("Idempotency-Key"))
				switch len(keys) {
				case 1:
					res := response(201, "")
					res.Body = io.NopCloser(io.MultiReader(strings.NewReader("{"), iotest.ErrReader(io.ErrUnexpectedEOF)))
					return res
				case 2:
					res := response(429, string(cases["rate_limited"].Response))
					res.Header.Set("Retry-After", "12")
					return res
				default:
					return response(200, string(cases["replay"].Response))
				}
			})
			opts.RetryPolicy = &RetryPolicy{MaxRetries: 2}
			client, err := NewSubprojectClient(t.Context(), opts)
			if err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			item, err := client.CreateSubproject(t.Context(), CreateSubprojectRequest{ExternalProjectID: "WS-001", Name: "結帳流程測試", IdempotencyKey: key})
			if err != nil || item.ID == "" || len(keys) != 3 || time.Since(start) < 12*time.Second {
				t.Fatal(item, err, len(keys))
			}
			for i, k := range keys {
				if k == "" || key != "" && key != k || k != keys[0] || bodies[i] != bodies[0] {
					t.Fatal("request changed during retry")
				}
			}
		})
	}
}

func TestSubprojectQuery(t *testing.T) {
	calls := 0
	opts := subprojectOptions("testing", func(r *http.Request) *http.Response {
		calls++
		if calls == 1 {
			if r.URL.RawQuery != "cursor=x%2By%26z&limit=100&status=PENDING_CONFIGURATION" {
				t.Fatal(r.URL)
			}
			return response(200, `{"subprojects":[],"nextCursor":"next"}`)
		}
		return response(200, `{"subprojects":[],"nextCursor":null}`)
	})
	c, err := NewSubprojectClient(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	page, err := c.ListSubprojects(t.Context(), ListSubprojectsQuery{Cursor: "x+y&z", Limit: 100, Status: "PENDING_CONFIGURATION"})
	if err != nil || page.NextCursor == nil || *page.NextCursor != "next" {
		t.Fatal(page, err)
	}
	var problem *SDKError
	if _, err = c.Subproject(t.Context(), "unknown"); !errors.As(err, &problem) || problem.Code != "project_inaccessible" {
		t.Fatal(err)
	}
	if _, err = c.GetSubproject(t.Context(), ".."); err == nil {
		t.Fatal("accepted external ID as child path")
	}
	if _, err = c.ListSubprojects(t.Context(), ListSubprojectsQuery{Limit: 101}); err == nil {
		t.Fatal("invalid limit")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = c.Subproject(ctx, "valid"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatal(calls)
	}
}

func TestSubprojectSharedConnection(t *testing.T) {
	cases := subprojectCases(t)
	synctest.Test(t, func(t *testing.T) {
		parent := "prj_019b4a2e-7c12-7000-8000-123456789ab0"
		opts := subprojectOptions("testing", func(r *http.Request) *http.Response {
			switch r.URL.RequestURI() {
			case "/v1/handshake":
				return response(200, string(cases["parentHello"].Response))
			case "/v1/projects/" + parent + "/subprojects?externalProjectId=..":
				return response(200, string(cases["list"].Response))
			default:
				t.Errorf("unexpected request %s", r.URL)
				return response(404, "")
			}
		})
		conn, err := Connect(t.Context(), opts)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		synctest.Wait()
		p := conn.Project("testing")
		result, err := p.Result()
		if err != nil || !result.Permissions.CreateSubproject {
			t.Fatal(result, err)
		}
		children := p.Subprojects()
		item, err := children.Subproject(t.Context(), "..")
		if err != nil || item.ParentProjectID != parent {
			t.Fatal(item, err)
		}
		conn.Close()
		if _, err = children.Subproject(t.Context(), ".."); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	})
}
