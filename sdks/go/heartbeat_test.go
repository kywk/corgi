//go:build go1.25

package corgi

import (
	"context"
	"encoding/json"
	"net/http"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func snapshotResponse(p ProjectResult, tag string) *http.Response {
	b, _ := json.Marshal(p)
	r := response(200, string(b))
	r.Header.Set("ETag", tag)
	return r
}

func TestHeartbeatTrace(t *testing.T) {
	wire, _ := boundFixture(t)
	synctest.Test(t, func(t *testing.T) {
		var h PlanResult
		json.Unmarshal(wire["helloA"].Response, &h)
		p := h.Projects[0]
		p.Agents[1].AllowQueue = true
		p.Agents[2].OnlineValidUntil = time.Now().Add(12 * time.Second)
		hello, _ := json.Marshal(h)
		recoverNow := false
		c := connectTest(t, []string{"demo-a"}, func(r *http.Request) *http.Response {
			if r.URL.Path == "/v1/handshake" {
				return response(200, string(hello))
			}
			if !recoverNow {
				return response(503, "")
			}
			for i := range p.Agents {
				a := &p.Agents[i]
				a.ObservedAt = time.Now()
				a.OnlineValidUntil = time.Now().Add(30 * time.Second)
				a.StatusValidUntil = time.Now().Add(90 * time.Second)
			}
			return snapshotResponse(p, "v2")
		})
		defer c.Close()
		synctest.Wait()
		x, y, g := c.Agent("x"), c.Agent("y"), c.Agent("g")
		time.Sleep(11 * time.Second)
		if c.Status().State != Degraded || !x.IsReady() {
			t.Fatal(c.Status(), x.Status())
		}
		time.Sleep(time.Second)
		if g.IsOnline() || g.IsAvailable() {
			t.Fatal(g.Status())
		}
		time.Sleep(17999 * time.Millisecond)
		if !x.IsReady() {
			t.Fatal(x.Status())
		}
		time.Sleep(time.Millisecond)
		if c.Status().State != Disconnected || x.IsAvailable() || y.IsReady() || !y.IsAvailable() || y.Status().Online != "unknown" {
			t.Fatal(c.Status(), x.Status(), y.Status())
		}
		time.Sleep(60 * time.Second)
		if y.IsAvailable() {
			t.Fatal(y.Status())
		}
		synctest.Wait()
		recoverNow = true
		if err := c.Refresh(context.Background()); err != nil || !x.IsReady() {
			t.Fatal(err, x.Status())
		}
	})
}

func TestHeartbeatConditional(t *testing.T) {
	wire, _ := boundFixture(t)
	synctest.Test(t, func(t *testing.T) {
		var h PlanResult
		json.Unmarshal(wire["helloA"].Response, &h)
		p := h.Projects[0]
		var calls int
		c := connectTest(t, []string{"demo-a"}, func(r *http.Request) *http.Response {
			if r.URL.Path == "/v1/handshake" {
				return response(200, string(wire["helloA"].Response))
			}
			calls++
			if r.Method != "GET" || r.URL.Path != "/v1/projects/"+p.ID+"/availability" {
				t.Error(r.URL)
			}
			tag := r.Header.Get("If-None-Match")
			switch calls {
			case 1:
				if tag != "" {
					t.Error(tag)
				}
				return snapshotResponse(p, "v1")
			case 2:
				if tag != "v1" {
					t.Error(tag)
				}
				res := response(304, "")
				res.Header.Set("ETag", "v1")
				return res
			case 3:
				if tag != "" {
					t.Error("expired validation")
				}
				p.Agents[0].ObservedAt = time.Now().Add(-time.Minute)
				return snapshotResponse(p, "old")
			default:
				return response(401, "")
			}
		}, func(o *Options) { o.HeartbeatProfile = "background" })
		defer c.Close()
		synctest.Wait()
		ctx := context.Background()
		if err := c.Refresh(ctx); err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Second)
		if err := c.Refresh(ctx); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Second)
		if c.Agent("x").IsOnline() || c.Status().State != Connected {
			t.Fatal(c.Status())
		}
		if c.Refresh(ctx) == nil || c.Agent("x").IsOnline() {
			t.Fatal("accepted older observation")
		}
		if c.Refresh(ctx) == nil || c.Status().State != Unauthorized {
			t.Fatal(c.Status())
		}
	})
}

func TestWaitAndApproval(t *testing.T) {
	wire, _ := boundFixture(t)
	synctest.Test(t, func(t *testing.T) {
		var h PlanResult
		json.Unmarshal(wire["helloA"].Response, &h)
		p := &h.Projects[0]
		p.Permissions.Actions = []string{"invoke"}
		p.Agents = append(p.Agents, AgentStatus{Name: "last", Online: "unknown", Registration: "pending_review", Reason: "pending_review"})
		hello, _ := json.Marshal(h)
		release := make(chan struct{})
		calls := 0
		o := registrationOptions(func(r *http.Request) *http.Response {
			if r.URL.Path == "/v1/handshake" {
				return response(200, string(hello))
			}
			calls++
			var q struct {
				Agents            []struct{ Name, RequirementHash string }
				ManifestHash      string
				IncludeDiscovered bool
			}
			if r.Method != "POST" || r.URL.Path != "/v1/projects/"+p.ID+"/availability/query" || json.NewDecoder(r.Body).Decode(&q) != nil || len(q.Agents) != 4 || q.Agents[3].Name != "last" || q.Agents[0].RequirementHash == "" || q.IncludeDiscovered || r.Header.Get("Corgi-Manifest-Hash") != q.ManifestHash || r.Header.Get("Corgi-Instance-Id") == "" {
				t.Error(r.URL, q)
			}
			<-release
			return snapshotResponse(*p, "")
		})
		o.ReportInstance = true
		o.AppName = "demo"
		o.Manifest.Document.Agents = []ManifestAgent{{Name: "x"}, {Name: "y"}, {Name: "g"}, {Name: "last"}}
		ctx := context.Background()
		c, err := Connect(ctx, o)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		synctest.Wait()
		last := c.Agent("last")
		short, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		if c.WaitUntilAvailable(short) != context.DeadlineExceeded || len(c.Status().UnavailableAgents) != 1 || !c.Agent("x").IsReady() {
			t.Fatal(c.Status())
		}
		canceled, stop := context.WithCancel(ctx)
		stop()
		if last.WaitUntilReady(canceled) != context.Canceled {
			t.Fatal("cancel")
		}
		events := make(chan string, 10)
		off := last.Subscribe(func(e StatusEvent) { events <- e.Type })
		defer off()
		p.Agents[3] = p.Agents[0]
		p.Agents[3].Name = "last"
		p.Agents[3].Ready = false
		p.Agents[3].Capabilities = []string{"read"}
		for range 8 {
			go func() {
				if err := last.Refresh(ctx); err != nil {
					t.Error(err)
				}
			}()
		}
		synctest.Wait()
		close(release)
		synctest.Wait()
		if calls != 1 || !c.IsAvailable() || c.IsReady() || len(events) != 3 {
			t.Fatal(calls, c.Status(), len(events))
		}
		if err := c.Project("").WaitUntilAvailable(ctx); err != nil {
			t.Fatal(err)
		}
		last.Capabilities()[0] = "write"
		if last.Info().Capabilities[0] != "read" {
			t.Fatal("mutable capabilities")
		}
		if err := c.Refresh(ctx); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if len(events) != 3 {
			t.Fatal("duplicate events")
		}
		p.Agents[3].Ready = true
		if err := c.Refresh(ctx); err != nil || c.WaitUntilReady(ctx) != nil {
			t.Fatal(err)
		}
	})
}

func TestHeartbeatLimits(t *testing.T) {
	for _, tc := range []struct {
		name        string
		floor, want time.Duration
	}{{"realtime", 0, 30}, {"standard", 0, 30}, {"background", 0, 39}, {"", 45, 51}} {
		if connectionTTL(profile(tc.name), tc.floor*time.Second) != tc.want*time.Second {
			t.Fatal(tc)
		}
	}
	wire, _ := boundFixture(t)
	synctest.Test(t, func(t *testing.T) {
		var h PlanResult
		json.Unmarshal(wire["helloA"].Response, &h)
		h.Projects[0].ServerMinInterval = 45
		body, _ := json.Marshal(h)
		start := time.Now()
		var calls atomic.Int32
		c := connectTest(t, []string{"demo-a"}, func(r *http.Request) *http.Response {
			if r.URL.Path == "/v1/handshake" {
				return response(200, string(body))
			}
			calls.Add(1)
			if calls.Load() == 1 {
				if time.Since(start) != 45*time.Second {
					t.Error(time.Since(start))
				}
				res := response(429, "")
				res.Header.Set("Retry-After", "75")
				return res
			}
			<-r.Context().Done()
			return response(503, "")
		})
		synctest.Wait()
		time.Sleep(51 * time.Second)
		if c.Status().State != Disconnected || calls.Load() != 1 {
			t.Fatal(c.Status(), calls.Load())
		}
		time.Sleep(68 * time.Second)
		if calls.Load() != 1 {
			t.Fatal("retry floor")
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if calls.Load() != 2 {
			t.Fatal(calls.Load())
		}
		go func() {
			if c.Agent("x").WaitUntilReady(context.Background()) == nil {
				t.Error("closed wait")
			}
		}()
		synctest.Wait()
		c.Close()
		synctest.Wait()
		if c.Status().State != Closed {
			t.Fatal(c.Status())
		}
	})
}
