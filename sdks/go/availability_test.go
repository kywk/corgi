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
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}

func fixture(t *testing.T) (map[string]exchange, map[string]string) {
	raw, err := os.ReadFile("../../integration/testdata/availability/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var data struct {
		Wire     map[string]exchange
		Projects map[string]struct{ ID string }
	}
	if err = json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for name, p := range data.Projects {
		ids[name] = p.ID
	}
	return data.Wire, ids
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
func TestAT31ParallelHandshake(t *testing.T) {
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
			for _, name := range []string{"helloA", "helloB", "helloC", "helloD", "A1", "B1", "fast", "slow"} {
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
		if !a.IsAvailable() || send(b.Agent("x"), "pending") == nil || calls.Load() != 5 {
			t.Fatal(a.Status(), calls.Load())
		}
		if err := send(a.Agent("x"), "fast"); err != nil {
			t.Fatal(err)
		}
		close(release)
		synctest.Wait()
		if denied := c.Project(ids["C"]); denied.Status().State != "UNAUTHORIZED" || send(denied.Agent("x"), "still-denied") == nil || calls.Load() != 7 {
			t.Fatal(denied.Status(), calls.Load())
		}
		if err := send(b.Agent("x"), "slow"); err != nil || calls.Load() != 8 {
			t.Fatal(err, calls.Load())
		}
	})
}

func TestAT35Open(t *testing.T) {
	wire, ids := fixture(t)
	synctest.Test(t, func(t *testing.T) {
		var n atomic.Int32
		c := connectTest(t, []string{"demo-a"}, func(r *http.Request) *http.Response {
			i := n.Add(1)
			if i > 4 {
				t.Error("extra call")
				return response(400, "")
			}
			return response(200, string(wire[[]string{"helloA", "A1", "helloB", "B1"}[i-1]].Response))
		})
		defer c.Close()
		a := c.Project("demo-a")
		x := a.Agent("x")
		synctest.Wait()
		if !x.IsAvailable() || c.Project(ids["A"]) != a || c.Project("") != a || c.Project("unknown") != nil || n.Load() != 2 {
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
		if !b.IsAvailable() || n.Load() != 4 {
			t.Fatal(b.Status())
		}
	})
}

func TestAT32Snapshots(t *testing.T) {
	wire, _ := fixture(t)
	synctest.Test(t, func(t *testing.T) {
		var events []string
		var calls atomic.Int32
		var next atomic.Value
		next.Store("A1")
		c := connectTest(t, []string{"demo-a"}, func(r *http.Request) *http.Response {
			calls.Add(1)
			name := next.Load().(string)
			if r.Method == "POST" {
				name = "helloA"
				if strings.HasSuffix(r.URL.Path, "message:send") {
					var req SendMessageRequest
					json.NewDecoder(r.Body).Decode(&req)
					name = req.Message.MessageID
				}
			}
			w := wire[name]
			if w.Path != r.URL.Path {
				t.Errorf("unexpected %s %s", name, r.URL)
				return response(400, "")
			}
			return response(w.HTTP, string(w.Response))
		})
		defer c.Close()
		synctest.Wait()
		a := c.Project("demo-a")
		x, y, g := a.Agent("x"), a.Agent("y"), a.Agent("g")
		c.Subscribe(func(StatusEvent) { panic("listener") })
		off := c.Subscribe(func(e StatusEvent) {
			name := e.Alias
			if name == "" {
				name = "project"
			}
			events = append(events, name)
		})
		check := func(want ...string) {
			t.Helper()
			synctest.Wait()
			if !slices.Equal(events, want) {
				t.Fatalf("events %v want %v", events, want)
			}
			events = nil
		}
		blocked := func(agent *AgentClient, project bool) {
			t.Helper()
			before := calls.Load()
			err := send(agent, "blocked")
			var pe *ProjectUnavailableError
			var ae *AgentUnavailableError
			if project && !errors.As(err, &pe) || !project && !errors.As(err, &ae) || before != calls.Load() {
				t.Fatal(err, agent.Status())
			}
		}
		poll := func(name string) { next.Store(name); time.Sleep(30 * time.Second); synctest.Wait() }
		next.Store("A2")
		if err := send(x, "stale"); err == nil {
			t.Fatal("expected denial")
		}
		check("x")
		blocked(x, false)
		if !y.IsAvailable() || !g.IsAvailable() {
			t.Fatal("siblings")
		}
		poll("A3")
		check("project", "g", "x", "y")
		blocked(y, true)
		poll("A4")
		check("project", "g", "x", "y")
		blocked(x, false)
		poll("A5")
		check("x")
		poll("A6")
		check("g")
		blocked(g, false)
		poll("A7")
		check("g")
		off()
		poll("A7")
		check()
		if err := send(g, "group-on"); err != nil {
			t.Fatal(err)
		}
		c.Close()
		before := calls.Load()
		time.Sleep(time.Hour)
		synctest.Wait()
		if x.Status().State != "CLOSED" || calls.Load() != before {
			t.Fatal(x.Status())
		}
	})
}
func TestAT33Timing(t *testing.T) {
	wire, _ := fixture(t)
	synctest.Test(t, func(t *testing.T) {
		var at []int
		start := time.Now()
		c := connectTest(t, []string{"demo-a"}, func(r *http.Request) *http.Response {
			if r.Method == "POST" {
				return response(200, string(wire["helloA"].Response))
			}
			at = append(at, int(time.Since(start).Seconds()))
			switch len(at) {
			case 1, 8, 9:
				return response(200, string(wire["A1"].Response))
			case 2:
				<-r.Context().Done()
			case 7:
				res := response(429, "")
				res.Header.Set("Retry-After", "80")
				return res
			}
			return response(503, "")
		})
		defer c.Close()
		x := c.Project("demo-a").Agent("x")
		time.Sleep(89 * time.Second)
		if !x.IsAvailable() {
			t.Fatal(x.Status())
		}
		time.Sleep(time.Second)
		if x.IsAvailable() || send(x, "expired") == nil {
			t.Fatal(x.Status())
		}
		time.Sleep(190 * time.Second)
		synctest.Wait()
		if !x.IsAvailable() || !slices.Equal(at, []int{0, 30, 40, 50, 70, 110, 170, 250, 280}) {
			t.Fatal(at, x.Status())
		}
	})
}

func TestAT32LateResponseAndCancel(t *testing.T) {
	wire, _ := fixture(t)
	synctest.Test(t, func(t *testing.T) {
		old := make(chan struct{})
		canceled := make(chan struct{})
		var polls atomic.Int32
		c := connectTest(t, []string{"demo-a"}, func(r *http.Request) *http.Response {
			if r.Method == "POST" {
				if r.URL.Path == "/v1/handshake" {
					return response(200, string(wire["helloA"].Response))
				}
				return response(403, string(wire["stale"].Response))
			}
			switch polls.Add(1) {
			case 2:
				<-old
			case 3:
				<-r.Context().Done()
				close(canceled)
			}
			return response(200, string(wire["A1"].Response))
		})
		defer c.Close()
		x := c.Project("").Agent("x")
		time.Sleep(30 * time.Second)
		synctest.Wait()
		if polls.Load() != 2 {
			t.Fatal("poll missing")
		}
		err := send(x, "stale")
		if api, ok := IsAPIError(err); !ok || api.Code != "target_disabled" {
			t.Fatal(err)
		}
		close(old)
		synctest.Wait()
		if polls.Load() != 3 || x.IsAvailable() {
			t.Fatal(polls.Load(), x.Status())
		}
		done := make(chan error)
		go func() { done <- x.WaitUntilReady(context.Background()) }()
		synctest.Wait()
		c.Close()
		c.Close()
		<-canceled
		if <-done == nil {
			t.Fatal("waiter not released")
		}
		synctest.Wait()
		if x.Status().State != Closed {
			t.Fatal(x.Status())
		}
	})
}

func TestAT32ExistingTasks(t *testing.T) {
	wire, ids := fixture(t)
	synctest.Test(t, func(t *testing.T) {
		var requests atomic.Int32
		c := connectTest(t, []string{"demo-a"}, func(r *http.Request) *http.Response {
			switch r.URL.Path {
			case "/v1/handshake":
				return response(200, string(wire["helloA"].Response))
			case wire["A3"].Path:
				return response(200, string(wire["A3"].Response))
			}
			requests.Add(1)
			if !strings.HasPrefix(r.URL.Path, "/v1/projects/"+ids["A"]+"/agents/x/http/tasks/T") {
				t.Error(r.URL)
			}
			return response(200, `{"id":"T"}`)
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
		if _, err := x.CancelTask(ctx, "T"); err != nil {
			t.Fatal(err)
		}
		if _, err := x.ResumeInput(ctx, "T", "context", nil); err == nil || requests.Load() != 2 {
			t.Fatal(err, requests.Load())
		}
	})
}

func TestAT33RetryBound(t *testing.T) {
	wire, _ := fixture(t)
	synctest.Test(t, func(t *testing.T) {
		var attempts int
		c := connectTest(t, []string{"demo-a"}, func(r *http.Request) *http.Response {
			switch r.URL.Path {
			case "/v1/handshake":
				return response(200, string(wire["helloA"].Response))
			case wire["A1"].Path:
				return response(200, string(wire["A1"].Response))
			}
			attempts++
			var req SendMessageRequest
			json.NewDecoder(r.Body).Decode(&req)
			if r.URL.Path != wire["fast"].Path || req.Message.MessageID != "fast" {
				t.Error(r.URL, req.Message.MessageID)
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

func TestAT32PreciseTTL(t *testing.T) {
	wire, ids := fixture(t)
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		c := connectTest(t, []string{"demo-a"}, func(r *http.Request) *http.Response {
			if r.Method == "POST" {
				return response(200, strings.Replace(string(wire["helloA"].Response), `"discover",`, "", 1))
			}
			alias := r.URL.Query().Get("alias")
			targets := "[]"
			if alias != "" {
				if alias == "x" && time.Since(start) >= time.Second {
					return response(503, "")
				}
				targets = `[{"alias":"` + alias + `","enabled":true,"available":true,"kind":"agent"}]`
			}
			return response(200, `{"projectId":"`+ids["A"]+`","revision":1,"project":{"enabled":true,"available":true},"targets":`+targets+`}`)
		}, func(o *Options) {
			o.SnapshotTTL = 3 * time.Second
			o.RefreshInterval = time.Second
			o.InitialBackoff = time.Second
			o.MaxBackoff = time.Second
		})
		defer c.Close()
		p := c.Project("")
		x, y := p.Agent("x"), p.Agent("y")
		synctest.Wait()
		if !x.IsAvailable() || !y.IsAvailable() {
			t.Fatal(x.Status(), y.Status())
		}
		time.Sleep(3 * time.Second)
		synctest.Wait()
		if x.IsAvailable() || !y.IsAvailable() || !p.IsAvailable() {
			t.Fatal(x.Status(), y.Status())
		}
	})
}

func TestAT31ReopenAndSharedKey(t *testing.T) {
	wire, ids := fixture(t)
	synctest.Test(t, func(t *testing.T) {
		var aHellos atomic.Int32
		c := connectTest(t, []string{"demo-a", ids["B"]}, func(r *http.Request) *http.Response {
			switch r.URL.Path {
			case "/v1/handshake":
				var body struct{ Projects []string }
				json.NewDecoder(r.Body).Decode(&body)
				if body.Projects[0] == ids["B"] {
					return response(200, string(wire["helloB"].Response))
				}
				if aHellos.Add(1) > 1 && body.Projects[0] != ids["A"] {
					t.Error("rebound by slug")
				}
				return response(200, string(wire["helloA"].Response))
			case wire["A1"].Path:
				return response(200, string(wire["A1"].Response))
			case wire["B1"].Path:
				return response(200, string(wire["B1"].Response))
			case wire["fast"].Path:
				return response(404, `{"error":{"code":"project_inaccessible"}}`)
			case wire["slow"].Path:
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
		time.Sleep(time.Minute)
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

func TestAT35ConcurrentBindings(t *testing.T) {
	wire, ids := fixture(t)
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		var polls atomic.Int32
		c := connectTest(t, []string{"demo-a", ids["A"]}, func(r *http.Request) *http.Response {
			if r.Method == "POST" {
				<-release
				return response(200, string(wire["helloA"].Response))
			}
			polls.Add(1)
			return response(200, string(wire["A1"].Response))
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
		if polls.Load() != 1 || c.Project("") == nil || !a.IsAvailable() || !b.IsAvailable() {
			t.Fatal(a.Status(), b.Status(), polls.Load())
		}
	})
}

func TestAT32CredentialExpiry(t *testing.T) {
	wire, _ := fixture(t)
	synctest.Test(t, func(t *testing.T) {
		expires := time.Now().Add(time.Second).Format(time.RFC3339)
		var n atomic.Int32
		c := connectTest(t, []string{"demo-a"}, func(r *http.Request) *http.Response {
			n.Add(1)
			if r.Method == "POST" {
				return response(200, strings.Replace(string(wire["helloA"].Response), "2027-12-31T23:59:59Z", expires, 1))
			}
			return response(200, string(wire["A1"].Response))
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
		if send(x, "expired") == nil || a.Status().State != Unauthorized || n.Load() != 2 {
			t.Fatal(a.Status(), n.Load())
		}
	})
}

func TestAT32RevisionAndScope(t *testing.T) {
	wire, ids := fixture(t)
	synctest.Test(t, func(t *testing.T) {
		var polls atomic.Int32
		var paths []string
		c := connectTest(t, []string{"demo-a"}, func(r *http.Request) *http.Response {
			switch r.URL.Path {
			case "/v1/handshake":
				return response(200, string(wire["helloA"].Response))
			case wire["A1"].Path:
				switch polls.Add(1) {
				case 1:
					return response(200, string(wire["A2"].Response))
				case 2:
					return response(200, string(wire["A1"].Response))
				default:
					return response(200, string(wire["A5"].Response))
				}
			}
			paths = append(paths, r.URL.RequestURI())
			if strings.HasSuffix(r.URL.Path, "agent-card.json") {
				return response(200, `{"supportedInterfaces":[{"protocolVersion":"1.0","protocolBinding":"HTTP+JSON","url":"https://gateway.example/v1/projects/`+ids["B"]+`/agents/x/http"}]}`)
			}
			if strings.HasSuffix(r.URL.Path, "message:stream") {
				return response(403, `{"error":{"code":"project_suspended"}}`)
			}
			return response(200, "ok")
		})
		defer c.Close()
		x := c.Project("").Agent("x")
		time.Sleep(30 * time.Second)
		synctest.Wait()
		if x.IsAvailable() || x.Status().Revision != 2 {
			t.Fatal(x.Status())
		}
		time.Sleep(5 * time.Second)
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
		_, err := x.StreamMessage(ctx, SendMessageRequest{})
		var pe *ProjectUnavailableError
		if !errors.As(err, &pe) || pe.Status.State != Suspended {
			t.Fatal(err)
		}
		if !slices.Equal(paths, []string{path + "/.well-known/agent-card.json", "/artifacts/download?project=" + ids["A"] + "&sig=demo", path + "/http/message:stream"}) {
			t.Fatal(paths)
		}
	})
}

func TestCR11HandshakeActions(t *testing.T) {
	wire, _ := fixture(t)
	const body = `{"workspace":{"id":"W"},"projects":[{
        "index":0,"id":"prj_019b4a2e-7c12-7000-8000-123456789ab0","slug":"demo-a",
        "accessClient":"ac_demo",
        "permissions":{"access":true,"actions":["requestAgent","registerSkill","registerHarness"]}
    }]}`
	var h handshake
	if err := json.Unmarshal([]byte(body), &h); err != nil || len(h.Projects) != 1 {
		t.Fatal("handshake", err)
	}
	item := h.Projects[0]
	if item.AccessClient != "ac_demo" || !slices.Equal(item.Permissions.Actions, []string{"requestAgent", "registerSkill", "registerHarness"}) {
		t.Fatal("handshake fields", item)
	}
	synctest.Test(t, func(t *testing.T) {
		c := connectTest(t, []string{"demo-a"}, func(r *http.Request) *http.Response {
			switch r.URL.Path {
			case wire["helloA"].Path:
				return response(200, body)
			case wire["A1"].Path:
				return response(200, string(wire["A1"].Response))
			default:
				t.Errorf("unexpected %s", r.URL.Path)
				return response(400, "")
			}
		})
		defer c.Close()
		synctest.Wait()
		p := c.Project("demo-a")
		if !p.IsAvailable() || p.discover || len(p.targets) != 0 {
			t.Fatal("registration actions must not grant discovery", p.Status())
		}
	})
}
