package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	corgi "github.com/whippet/corgi/sdks/go"
)

const (
	projectID = "prj_019b4a2e-7c12-7000-8000-123456789abc"
	secret    = "fixture-credential"
	bodyText  = "fixture-source-body"
	pending   = `{"name":"invoice-reader","registration":"pending_review","reason":"pending_review"}`
)

type transport func(*http.Request) *http.Response

func (f transport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req), nil }
func response(status int, data string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(data)), Header: http.Header{"Content-Type": {"application/json"}}}
}
func hello(agents, missing, actions string) *http.Response {
	return response(200, fmt.Sprintf(`{"protocolVersion":"1.0","supported":["agent_bindings"],"negotiated":["agent_bindings"],"workspace":{"id":"demo","name":"Demo"},"apiKey":{"name":"fixture-credential"},"errors":[],"projects":[{"index":0,"id":"%s","slug":"accounting","name":"Accounting","accessClient":"ac_demo","available":true,"revision":1,"permissions":{"access":true,"actions":[%s]},"agents":[%s],"missing":[%s]}]}`, projectID, actions, agents, missing))
}
func setup(t *testing.T) {
	t.Setenv("CORGI_ENDPOINT", "https://gateway.example")
	t.Setenv("CORGI_API_KEY", secret)
}
func invoke(t *testing.T, ctx context.Context, f transport, args string, want int) report {
	t.Helper()
	var out, diag bytes.Buffer
	exit := run(ctx, strings.Fields(args+" --json"), &out, &diag, &http.Client{Transport: f})
	checkSafe(t, out.String()+diag.String())
	var r report
	if exit != want || bytes.Count(out.Bytes(), []byte("\n")) != 1 || json.Unmarshal(out.Bytes(), &r) != nil || r.OK != (want == 0) || r.Code == "" || r.Items == nil || !bytes.Contains(out.Bytes(), []byte(`"command":`)) || !bytes.Contains(out.Bytes(), []byte(`"ok":`)) {
		t.Fatalf("%s exit=%d out=%q diag=%q", args, exit, out.String(), diag.String())
	}
	return r
}
func checkSafe(t *testing.T, s string) {
	t.Helper()
	for _, marker := range []string{secret, bodyText, "private-file", "gateway.example", "/private/", "Bearer"} {
		if strings.Contains(s, marker) {
			t.Fatal("sensitive output")
		}
	}
}

func TestOfflineAndRedaction(t *testing.T) {
	t.Setenv("CORGI_ENDPOINT", "")
	t.Setenv("CORGI_API_KEY", "")
	r := invoke(t, t.Context(), nil, "manifest validate", 0)
	if len(r.Items) != 2 || r.Items[0].Status != "valid" {
		t.Fatal(r)
	}
	setup(t)
	for _, args := range []string{"manifest register --verify-only", "agent wait invoice-reader --timeout 0s", "agent status unknown", "manifest validate --api-key " + secret, "--api-key=" + secret + " manifest register", "manifest validate --file /private/private-file", "manifest validate --endpoint https://gateway.example", "agent status /private/private-file"} {
		invoke(t, t.Context(), nil, args, 2)
		var b bytes.Buffer
		if run(t.Context(), strings.Fields(args), &b, &b, nil) != 2 {
			t.Fatal(args)
		}
		checkSafe(t, b.String())
	}
	for _, tc := range []struct {
		http, exit int
		code       string
	}{{401, 3, "key_invalid"}, {403, 3, "permission_denied"}, {409, 5, "version_conflict"}, {429, 6, "rate_limited"}, {503, 6, "/private/private-file"}} {
		f := func(*http.Request) *http.Response {
			return response(tc.http, fmt.Sprintf(`{"error":{"code":%q,"traceId":"trace_fixture-credential","retryable":false,"retryAfter":7,"message":"Bearer fixture-credential /private/private-file","reasons":["fixture-source-body"]}}`, tc.code))
		}
		r := invoke(t, t.Context(), f, "manifest plan", tc.exit)
		if r.RetryAfter != 7 {
			t.Fatal(r)
		}
		var out, diag bytes.Buffer
		if run(t.Context(), []string{"manifest", "plan"}, &out, &diag, &http.Client{Transport: transport(f)}) != tc.exit || out.Len() != 0 {
			t.Fatal("diagnostics in stdout")
		}
		checkSafe(t, diag.String())
	}
}

func TestAC17(t *testing.T) {
	setup(t)
	t.Chdir(t.TempDir())
	const file = "private-file.yaml"
	if err := os.WriteFile(file, []byte(`manifestVersion: "1.0"
project: accounting
namespace: erp
skills:
  - name: read
    content: fixture-source-body
agents:
  - name: invoice-reader
    requiredSkills: [erp.read]
`), 0600); err != nil {
		t.Fatal(err)
	}
	m, err := corgi.Validate(corgi.ManifestInput{Path: file})
	if err != nil {
		t.Fatal(err)
	}
	index, _ := json.Marshal(m.Resources[0])
	var comparisons, posts int
	f := func(req *http.Request) *http.Response {
		data, _ := io.ReadAll(req.Body)
		if req.Header.Get("Authorization") != "Bearer "+secret || req.Method != "POST" {
			t.Error("wrong credential or method")
		}
		switch req.URL.Path {
		case "/v1/handshake":
			comparisons++
			if bytes.Contains(data, []byte(bodyText)) {
				t.Error("body sent in plan")
			}
			return hello("", string(index), `"requestAgent","registerSkill"`)
		case "/v1/projects/" + projectID + "/registrations":
			posts++
			if !bytes.Contains(data, []byte(bodyText)) || comparisons != posts+1 {
				t.Error("missing comparison or supplement")
			}
			return response(202-posts, `{"registrationId":"reg_demo","items":[{"kind":"agent","name":"invoice-reader","status":"pending_review"},{"kind":"skill","name":"erp.read","status":"pending_review","suggestion":"fixture-source-body"},{"kind":"namespace","name":"erp","status":"pending_review"}]}`)
		}
		t.Error("unexpected request")
		return response(400, "")
	}
	invoke(t, t.Context(), f, "manifest validate --file "+file, 0)
	plan := invoke(t, t.Context(), f, "--file="+file+" manifest plan", 0)
	if len(plan.Items) != 2 || plan.Items[0].Status != "missing" || plan.Items[1].Status != "missing" {
		t.Fatal(plan)
	}
	for range 2 {
		r := invoke(t, t.Context(), f, "manifest register --file "+file, 0)
		if r.Code != "submitted" || r.RegistrationID != "reg_demo" || len(r.Items) != 3 || r.Items[0].Name != "erp" || r.Items[2].Status != "pending_review" {
			t.Fatal(r)
		}
	}
	if posts != 2 || comparisons != 3 {
		t.Fatal(posts, comparisons)
	}
}

func TestVerifyOnlyAndWait(t *testing.T) {
	setup(t)
	synctest.Test(t, func(t *testing.T) {
		agents := pending + `,{"name":"invoice-writer","reason":"permission_denied"}`
		f := func(req *http.Request) *http.Response {
			if req.URL.Path != "/v1/handshake" {
				t.Error("unexpected write or heartbeat")
				return response(403, "")
			}
			return hello(agents, "", `"invoke"`)
		}
		r := invoke(t, t.Context(), f, "manifest status --verify-only", 4)
		if len(r.Items) != 2 || r.Items[0].Status != "pending_review" {
			t.Fatal(r)
		}
		r = invoke(t, t.Context(), f, "agent status invoice-reader", 4)
		if r.Items[0].Dimensions == nil || r.Items[0].Available || r.Items[0].Online != "unknown" {
			t.Fatal(r)
		}
		r = invoke(t, t.Context(), f, "agent wait invoice-reader --timeout 2s", 4)
		if r.Code != "timeout" || r.Items[0].Status != "pending_review" {
			t.Fatal(r)
		}
		agents = fmt.Sprintf(`{"name":"invoice-reader","registration":"enabled","bindingId":"bind_demo","bindingRevision":1,"enabled":true,"online":"online","available":true,"ready":false,"reason":"capacity_busy","observedAt":%q,"onlineValidUntil":%q,"statusValidUntil":%q}`, time.Now().Format(time.RFC3339), time.Now().Add(30*time.Second).Format(time.RFC3339), time.Now().Add(90*time.Second).Format(time.RFC3339))
		invoke(t, t.Context(), f, "manifest status", 0)
		invoke(t, t.Context(), f, "agent wait invoice-reader", 0)
		invoke(t, t.Context(), f, "agent wait invoice-reader --ready --timeout=1s", 4)
		var out bytes.Buffer
		if run(t.Context(), []string{"agent", "status", "invoice-reader"}, &out, io.Discard, &http.Client{Transport: transport(f)}) != 0 || out.String() != "invoice-reader enabled enabled=true online=online available=true ready=false capacity_busy\n" {
			t.Fatal(out.String())
		}
		agents = strings.Replace(agents, `"ready":false`, `"ready":true`, 1)
		invoke(t, t.Context(), f, "agent wait invoice-reader --ready", 0)
		agents = `{"name":"invoice-reader","reason":"resource_revoked"}`
		invoke(t, t.Context(), f, "agent wait invoice-reader", 5)
	})
}
func TestInterrupt(t *testing.T) {
	setup(t)
	for _, args := range []string{"manifest register", "agent wait invoice-reader"} {
		ctx, cancel := context.WithCancel(t.Context())
		stopped := make(chan struct{})
		f := func(req *http.Request) *http.Response {
			cancel()
			<-req.Context().Done()
			close(stopped)
			return response(503, "")
		}
		r := invoke(t, ctx, f, args, 130)
		if r.Code != "interrupted" {
			t.Fatal(r)
		}
		select {
		case <-stopped:
		case <-time.After(time.Second):
			t.Fatal("request not canceled")
		}
	}
}

func TestDiscover(t *testing.T) {
	setup(t)
	actions := `"discover"`
	agents := ""
	f := func(req *http.Request) *http.Response {
		b, _ := io.ReadAll(req.Body)
		if !bytes.Contains(b, []byte(`"source":"discover"`)) || bytes.Contains(b, []byte("invoice-reader")) {
			t.Error("wrong scope")
		}
		return hello(agents, "", actions)
	}
	if r := invoke(t, t.Context(), f, "agent list", 0); len(r.Items) != 0 {
		t.Fatal(r)
	}
	agents = `{"name":"fixture-credential","reason":"fixture-source-body","error":{"code":"/private/private-file"}}`
	invoke(t, t.Context(), f, "agent list", 0)
	actions = `"invoke"`
	invoke(t, t.Context(), f, "agent list", 3)
}

func TestPartialPriority(t *testing.T) {
	for _, tc := range []struct {
		first, second string
		exit          int
	}{{"rejected", "permission_denied", 3}, {"rate_limited", "revoked", 5}, {"pending_review", "rate_limited", 6}, {"pending_review", "missing", 4}} {
		r := report{Command: "manifest status"}
		m := corgi.Manifest{Agents: []corgi.RequirementIndex{{Name: "a", Required: true}, {Name: "b", Required: true}, {Name: "c"}}}
		p := corgi.ProjectResult{Agents: []corgi.AgentStatus{{Name: "a", Reason: tc.first}, {Name: "b", Reason: tc.second}, {Name: "c", Reason: "permission_denied"}}}
		r.manifest(m, p)
		if r.exit != tc.exit || len(r.Items) != 3 {
			t.Fatal(r)
		}
	}
}

func TestAccessClientAndScope(t *testing.T) {
	setup(t)
	t.Chdir(t.TempDir())
	if err := os.WriteFile("corgi.yaml", []byte(`manifestVersion: "1.0"
project:
  id: `+projectID+`
  slug: accounting
accessClient: ac_other
agents:
  - name: invoice-reader
`), 0600); err != nil {
		t.Fatal(err)
	}
	f := func(req *http.Request) *http.Response {
		if req.URL.Path != "/v1/handshake" {
			t.Error("unexpected request")
		}
		return hello(pending, "", `"discover","invoke","requestAgent"`)
	}
	for _, cmd := range []string{"agent list", "manifest register", "manifest plan", "agent status invoice-reader", "agent wait invoice-reader"} {
		r := invoke(t, t.Context(), f, cmd, 3)
		if r.Code != "access_client_mismatch" || cmd == "agent list" && len(r.Items) > 0 {
			t.Fatal(r)
		}
	}
}

func TestWaitDefaultDeadlineAndHeartbeat(t *testing.T) {
	setup(t)
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		queries := 0
		f := func(req *http.Request) *http.Response {
			if req.URL.Path == "/v1/handshake" {
				return hello(pending, "", `"invoke"`)
			}
			if req.Method != "POST" || req.URL.Path != "/v1/projects/"+projectID+"/availability/query" {
				t.Error("unexpected request")
			}
			queries++
			res := response(200, `{"id":"`+projectID+`","accessClient":"ac_demo","revision":2,"available":true,"agents":[`+pending+`]}`)
			res.Header.Set("Date", time.Now().UTC().Format(http.TimeFormat))
			return res
		}
		r := invoke(t, t.Context(), f, "agent wait invoice-reader", 4)
		synctest.Wait()
		if time.Since(start) != time.Minute || r.Code != "timeout" || queries == 0 || r.Items[0].Status != "pending_review" {
			t.Fatal(r, queries)
		}
		count := queries
		time.Sleep(time.Minute)
		if count != queries {
			t.Fatal("heartbeat after timeout")
		}
	})
}
