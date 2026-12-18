//go:build go1.25

package corgi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

type exchange struct {
	Method, Path string
	Body         any
	HTTP         int
	Response     json.RawMessage
}
type transportFunc func(*http.Request) *http.Response

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r), nil }
func response(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{"Date": {time.Now().UTC().Format(http.TimeFormat)}}}
}

func fixture(t *testing.T) (map[string]exchange, map[string]string) {
	t.Helper()
	wire := map[string]exchange{}
	ids := map[string]string{}
	for i, name := range []string{"A", "B", "C", "D"} {
		id := fmt.Sprintf("prj_019b4a2e-7c12-7000-8000-123456789ab%d", i)
		ids[name] = id
		slug := "demo-" + strings.ToLower(name)
		ref := id
		if i == 0 {
			ref = slug
		}
		var request any
		if err := json.Unmarshal([]byte(`{"protocolVersion":"1.0","capabilities":{"required":["agent_bindings"],"optional":["incremental_sync"]},"projects":[{"ref":"`+ref+`","manifestVersion":"1.0","source":"discover"}]}`), &request); err != nil {
			t.Fatal(err)
		}
		result := `"projects": [],"errors":[{"index":0,"code":"project_inaccessible","message":"Project inaccessible","retryable":false,"actionRequired":"admin","traceId":"trace-demo"}]`
		if i < 2 {
			result = fmt.Sprintf(`"projects":[{"index":0,"accessClient":"ac_demo","id":"%s","slug": "%s","name":"%s","parentProjectId":null,
 "permissions":{"access":true,"createSubproject":false,"actions":["discover","invoke"]},
 "available":true,"revision":1,"agents": [],"missing":[]}],"errors":[]`, id, slug, name)
		}
		body := `{"workspace":{"id":"W","name":"Demo"},"apiKey":{"name":"K","expiresAt":"2027-12-31T23:59:59Z"},
 "protocolVersion":"1.0","supported":["agent_bindings","incremental_sync"],"negotiated":["agent_bindings","incremental_sync"],` + result + `}`
		wire["hello"+name] = exchange{http.MethodPost, "/v1/handshake", request, 200, json.RawMessage(body)}
	}
	return wire, ids
}
func connectTest(t *testing.T, refs []string, f transportFunc, tune ...func(*Options)) *Connection {
	opts := Options{Endpoint: "https://gateway.example", APIKey: "K", Projects: refs, HTTPClient: &http.Client{Transport: f}}
	for _, fn := range tune {
		fn(&opts)
	}
	c, err := Connect(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	return c
}
func send(a *AgentClient, id string) error {
	_, err := a.SendMessage(context.Background(), SendMessageRequest{Message: Message{MessageID: id, Parts: []Part{{Text: "demo"}}}})
	return err
}

// Add bound requirements at the synctest clock origin.
func boundFixture(t *testing.T) (map[string]exchange, map[string]string) {
	wire, ids := fixture(t)
	for _, key := range []string{"helloA", "helloB"} {
		w := wire[key]
		var h PlanResult
		if err := json.Unmarshal(w.Response, &h); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"x", "y", "g"} {
			h.Projects[0].Agents = append(h.Projects[0].Agents, AgentStatus{Name: name, BindingID: "bind_" + name, BindingRevision: 1, Enabled: true, Available: true, Ready: true, Online: "online", Registration: "enabled", ObservedAt: time.Unix(946684800, 0), OnlineValidUntil: time.Unix(946684830, 0), StatusValidUntil: time.Unix(946684890, 0)})
		}
		w.Response, _ = json.Marshal(h)
		wire[key] = w
	}
	return wire, ids
}
func TestConnectionParallelHandshake(t *testing.T) {
	wire, ids := fixture(t)
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		var calls atomic.Int32
		c := connectTest(t, []string{"demo-a", ids["B"], ids["C"], ids["D"]}, func(r *http.Request) *http.Response {
			calls.Add(1)
			var body any
			if r.Body != nil {
				json.NewDecoder(r.Body).Decode(&body)
			}
			for _, name := range []string{"helloA", "helloB", "helloC", "helloD"} {
				w := wire[name]
				if r.Method == w.Method && r.URL.RequestURI() == w.Path && reflect.DeepEqual(body, w.Body) && r.Header.Get("Authorization") == "Bearer K" {
					if name == "helloB" {
						<-release
					}
					return response(w.HTTP, string(w.Response))
				}
			}
			t.Errorf("unexpected %s %v", r.URL, body)
			return response(400, "")
		})
		defer c.Close()
		synctest.Wait()
		a, b := c.Project("demo-a"), c.Project(ids["B"])
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := b.WaitUntilReady(ctx); !errors.Is(err, context.DeadlineExceeded) || b.Status().State != "HANDSHAKING" {
			t.Fatal(err, b.Status())
		}
		for _, k := range []string{"C", "D"} {
			p := c.Project(ids[k])
			if p.Status().State != "UNAUTHORIZED" || send(p.Agent("x"), "denied") == nil {
				t.Fatal(p.Status())
			}
		}
		if !a.IsAvailable() || send(b.Agent("x"), "pending") == nil || calls.Load() != 4 {
			t.Fatal(a.Status(), calls.Load())
		}
		if err := send(a.Agent("x"), "fast"); err == nil {
			t.Fatal(err)
		}
		close(release)
		synctest.Wait()
		if denied := c.Project(ids["C"]); denied.Status().State != "UNAUTHORIZED" || send(denied.Agent("x"), "still-denied") == nil || calls.Load() != 4 {
			t.Fatal(denied.Status(), calls.Load())
		}
		if err := send(b.Agent("x"), "slow"); err == nil || calls.Load() != 4 {
			t.Fatal(err, calls.Load())
		}
	})
}

func TestConnectionOpen(t *testing.T) {
	wire, ids := boundFixture(t)
	synctest.Test(t, func(t *testing.T) {
		var n atomic.Int32
		c := connectTest(t, []string{"demo-a"}, func(r *http.Request) *http.Response {
			i := n.Add(1)
			if i > 2 {
				t.Error("extra call")
				return response(400, "")
			}
			return response(200, string(wire[[]string{"helloA", "helloB"}[i-1]].Response))
		})
		defer c.Close()
		a := c.Project("demo-a")
		x := a.Agent("x")
		synctest.Wait()
		if !x.IsAvailable() || c.Project(ids["A"]) != a || c.Project("") != a || c.Project("unknown") != nil || n.Load() != 1 {
			t.Fatal(x.Status())
		}
		b, err := c.Projects().Open(context.Background(), ids["B"])
		if err != nil {
			t.Fatal(err)
		}
		if c.Project("") != nil || send(b.Agent("x"), "pending") == nil {
			t.Fatal("implicit fallback")
		}
		synctest.Wait()
		if !b.IsAvailable() || n.Load() != 2 {
			t.Fatal(b.Status())
		}
	})
}

func TestConnectionExistingTasks(t *testing.T) {
	wire, ids := fixture(t)
	synctest.Test(t, func(t *testing.T) {
		var requests atomic.Int32
		c := connectTest(t, []string{"demo-a"}, func(r *http.Request) *http.Response {
			switch r.URL.Path {
			case "/v1/handshake":
				return response(200, string(wire["helloA"].Response))
			}
			n := requests.Add(1)
			want := "GET /v1/projects/" + ids["A"] + "/requirements/x/tasks/T"
			if n == 2 {
				want = "POST /v1/projects/" + ids["A"] + "/requirements/x/tasks/T:cancel"
				if b, err := io.ReadAll(r.Body); err != nil || string(b) != "{}" {
					t.Fatal("invalid cancellation body")
				}
			}
			if r.Method+" "+r.URL.Path != want || r.Header.Get("A2A-Version") != "" {
				t.Error(r.URL)
			}
			if n == 3 {
				return response(404, `{"error":{"code":"task_not_found","traceId":"trace"}}`)
			}
			return response(200, `{"taskId":"T","contextId":"C","status":"canceled"}`)
		})
		defer c.Close()
		x := c.Project("").Agent("x")
		synctest.Wait()
		ctx := context.Background()
		if send(x, "off") == nil {
			t.Fatal("new work allowed")
		}
		if _, err := x.GetTask(ctx, "T"); err != nil {
			t.Fatal(err)
		}
		if got, err := x.CancelTask(ctx, "T"); err != nil || got.ID != "T" || got.Status.State != "canceled" {
			t.Fatal(got, err)
		}
		var sdk *SDKError
		if _, err := x.GetTask(ctx, "T"); !errors.As(err, &sdk) || sdk.Code != "task_not_found" || sdk.TraceID != "trace" {
			t.Fatal(err)
		}
		if _, err := x.ResumeInput(ctx, "T", "context", nil); err == nil || requests.Load() != 3 {
			t.Fatal(err, requests.Load())
		}
	})
}

func TestConnectionRetryBound(t *testing.T) {
	wire, ids := boundFixture(t)
	synctest.Test(t, func(t *testing.T) {
		var attempts int
		c := connectTest(t, []string{"demo-a"}, func(r *http.Request) *http.Response {
			switch r.URL.Path {
			case "/v1/handshake":
				return response(200, string(wire["helloA"].Response))
			}
			attempts++
			var req nativeMessage
			json.NewDecoder(r.Body).Decode(&req)
			if r.URL.Path != "/v1/projects/"+ids["A"]+"/messages:send" || req.MessageID != "fast" {
				t.Error(r.URL, req.MessageID)
			}
			if attempts > 4 {
				return response(429, `{"error":{"code":"budget_exceeded"}}`)
			}
			return response(503, "")
		}, func(o *Options) { o.RetryPolicy = &RetryPolicy{MaxRetries: 10} })
		defer c.Close()
		x := c.Project("").Agent("x")
		synctest.Wait()
		start := time.Now()
		if send(x, "fast") == nil || attempts != 4 || time.Since(start) != 1400*time.Millisecond {
			t.Fatal(attempts, time.Since(start))
		}
		if send(x, "fast") == nil || attempts != 5 || !x.IsAvailable() {
			t.Fatal(attempts, x.Status())
		}
	})
}

func TestConnectionReopenAndSharedKey(t *testing.T) {
	wire, ids := boundFixture(t)
	synctest.Test(t, func(t *testing.T) {
		var aHellos atomic.Int32
		c := connectTest(t, []string{"demo-a", ids["B"]}, func(r *http.Request) *http.Response {
			switch r.URL.Path {
			case "/v1/handshake":
				var body struct{ Projects []struct{ Ref string } }
				json.NewDecoder(r.Body).Decode(&body)
				if body.Projects[0].Ref == ids["B"] {
					return response(200, string(wire["helloB"].Response))
				}
				if aHellos.Add(1) > 1 && body.Projects[0].Ref != ids["A"] {
					t.Error("rebound by slug")
				}
				return response(200, string(wire["helloA"].Response))
			case "/v1/projects/" + ids["A"] + "/messages:send":
				return response(404, `{"error":{"code":"project_inaccessible"}}`)
			case "/v1/projects/" + ids["B"] + "/messages:send":
				return response(401, `{"error":{"code":"key_invalid"}}`)
			}
			t.Error(r.URL)
			return response(400, "")
		})
		defer c.Close()
		a, b := c.Project("demo-a"), c.Project(ids["B"])
		synctest.Wait()
		if send(a.Agent("x"), "denied") == nil || a.Status().State != Unauthorized || !b.IsAvailable() {
			t.Fatal(a.Status(), b.Status())
		}
		time.Sleep(time.Second)
		if aHellos.Load() != 1 {
			t.Fatal("automatic reauthorization")
		}
		if _, err := c.Projects().Open(context.Background(), "demo-a"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if !a.IsAvailable() || send(b.Agent("x"), "invalid") == nil || a.Status().State != Unauthorized || b.Status().State != Unauthorized {
			t.Fatal(a.Status(), b.Status())
		}
		if _, err := c.Projects().Open(context.Background(), "demo-a"); err == nil {
			t.Fatal("invalid key reused")
		}
	})
}

func TestConnectionConcurrentBindings(t *testing.T) {
	wire, ids := boundFixture(t)
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		var polls atomic.Int32
		c := connectTest(t, []string{"demo-a", ids["A"]}, func(r *http.Request) *http.Response {
			if r.Method == "POST" {
				<-release
				return response(200, string(wire["helloA"].Response))
			}
			polls.Add(1)
			return response(503, "")
		})
		defer c.Close()
		a, b := c.Project("demo-a"), c.Project(ids["A"])
		for i := range 40 {
			go func() {
				p := []*Project{a, b}[i%2]
				agent := p.Agent("x")
				if err := agent.WaitUntilReady(context.Background()); err != nil {
					t.Error(err)
				}
				off := c.Subscribe(func(StatusEvent) { _ = p.Status() })
				defer off()
				if _, err := c.Projects().Open(context.Background(), "demo-a"); err != nil {
					t.Error(err)
				}
				if agent.HTTPBaseURL() != "https://gateway.example/v1/projects/"+ids["A"]+"/agents/x/http" {
					t.Error(agent.HTTPBaseURL())
				}
			}()
		}
		close(release)
		synctest.Wait()
		if polls.Load() != 0 || c.Project("") == nil || !a.IsAvailable() || !b.IsAvailable() {
			t.Fatal(a.Status(), b.Status(), polls.Load())
		}
	})
}

func TestConnectionCredentialExpiry(t *testing.T) {
	wire, _ := boundFixture(t)
	synctest.Test(t, func(t *testing.T) {
		expires := time.Now().Add(time.Second).Format(time.RFC3339)
		var n atomic.Int32
		c := connectTest(t, []string{"demo-a"}, func(r *http.Request) *http.Response {
			n.Add(1)
			if r.Method == "POST" {
				return response(200, strings.Replace(string(wire["helloA"].Response), "2027-12-31T23:59:59Z", expires, 1))
			}
			return response(503, "")
		})
		defer c.Close()
		synctest.Wait()
		a := c.Project("")
		x := a.Agent("x")
		if !x.IsAvailable() {
			t.Fatal(x.Status())
		}
		if _, err := x.SendMessage(context.Background(), SendMessageRequest{}, WithToken("other")); err == nil {
			t.Fatal("credential override allowed")
		}
		time.Sleep(time.Second)
		if send(x, "expired") == nil || a.Status().State != Unauthorized || n.Load() != 1 {
			t.Fatal(a.Status(), n.Load())
		}
	})
}

func TestConnectionRevisionAndScope(t *testing.T) {
	wire, ids := boundFixture(t)
	synctest.Test(t, func(t *testing.T) {

		var paths []string
		c := connectTest(t, []string{"demo-a"}, func(r *http.Request) *http.Response {
			switch r.URL.Path {
			case "/v1/handshake":
				return response(200, string(wire["helloA"].Response))
			}
			paths = append(paths, r.URL.RequestURI())
			if strings.HasSuffix(r.URL.Path, "agent-card.json") {
				return response(200, `{"supportedInterfaces":[{"protocolVersion":"1.0","protocolBinding":"HTTP+JSON","url":"https://gateway.example/v1/projects/`+ids["B"]+`/agents/x/http"}]}`)
			}
			if strings.HasSuffix(r.URL.Path, "messages:stream") {
				return response(403, `{"error":{"code":"project_suspended"}}`)
			}
			return response(200, "ok")
		})
		defer c.Close()
		x := c.Project("").Agent("x")
		synctest.Wait()
		if !x.IsAvailable() {
			t.Fatal(x.Status())
		}
		ctx := context.Background()
		if _, err := x.DiscoverCard(ctx); err == nil {
			t.Fatal("accepted cross-project card")
		}
		path := "/v1/projects/" + ids["A"] + "/agents/x"
		if _, err := x.DownloadArtifact(ctx, "https://gateway.example/artifacts/download?project="+ids["B"]); err == nil {
			t.Fatal("accepted cross-project artifact")
		}
		if _, err := x.DownloadArtifact(ctx, "https://gateway.example/artifacts/download?project="+ids["A"]+"&sig=demo"); err != nil {
			t.Fatal(err)
		}
		_, err := x.StreamMessage(ctx, SendMessageRequest{Message: Message{Parts: []Part{NewTextPart("hello")}}})
		var pe *ProjectUnavailableError
		if !errors.As(err, &pe) || pe.Status.State != Suspended {
			t.Fatal(err)
		}
		if !slices.Equal(paths, []string{path + "/.well-known/agent-card.json", "/artifacts/download?project=" + ids["A"] + "&sig=demo", "/v1/projects/" + ids["A"] + "/messages:stream"}) {
			t.Fatal(paths)
		}
	})
}

func TestDiscoverRequiresPermission(t *testing.T) {
	wire, _ := fixture(t)
	synctest.Test(t, func(t *testing.T) {
		c := connectTest(t, []string{"demo-a"}, func(r *http.Request) *http.Response {
			if r.URL.Path != "/v1/handshake" {
				t.Error(r.URL)
			}
			return response(200, strings.Replace(string(wire["helloA"].Response), `"discover"`, `"requestAgent"`, 1))
		})
		defer c.Close()
		synctest.Wait()
		if p := c.Project(""); p.Status().State != Unauthorized || p.Status().Reason != "permission_denied" || send(p.Agent("x"), "blocked") == nil {
			t.Fatal(p.Status())
		}
	})
}
