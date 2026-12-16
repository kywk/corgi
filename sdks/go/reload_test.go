//go:build go1.25

package corgi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

func reloadInput(rev int64) ManifestInput {
	return ManifestInput{Document: &ManifestDocument{ManifestVersion: "1.0", Project: "demo-a", Agents: []ManifestAgent{{Name: "x", BindingID: "bind_x", BindingRevision: rev}}}}
}

func TestReloadVersions(t *testing.T) {
	wire, _ := boundFixture(t)
	for _, mode := range []ReloadMode{"", Immediate} {
		synctest.Test(t, func(t *testing.T) {
			ctx := context.Background()
			var h PlanResult
			json.Unmarshal(wire["helloA"].Response, &h)
			p := &h.Projects[0]
			p.Permissions.Actions = append(p.Permissions.Actions, "resume")
			p.Agents = p.Agents[:1]
			v1 := p.Agents[0]
			one, two := reloadInput(1), reloadInput(2)
			first, _ := Validate(one)
			second, _ := Validate(two)
			hello := 0
			var messages []nativeMessage
			oldRequest := make(chan struct{})
			started := make(chan struct{})
			late := true
			o := registrationOptions(func(r *http.Request) *http.Response {
				switch r.URL.Path {
				case "/v1/handshake":
					hello++
					if hello > 1 {
						p.Agents[0] = AgentStatus{Name: "x", Registration: "pending_review", Reason: "pending_review", Online: "unknown", PendingApproval: true, DesiredRevision: 2}
					}
					b, _ := json.Marshal(h)
					return response(200, string(b))
				case "/v1/projects/" + p.ID + "/availability/query":
					var query struct {
						ManifestHash string
						Agents       []struct {
							BindingID       string
							BindingRevision int64
						}
					}
					json.NewDecoder(r.Body).Decode(&query)
					if len(query.Agents) != 1 || query.Agents[0].BindingID != "bind_x" {
						t.Error(query)
					}
					result := *p
					if query.ManifestHash == first.ManifestHash {
						result.Agents = []AgentStatus{v1}
						if late {
							late = false
							result.Revision = 99
							close(started)
							<-oldRequest
						}
					} else if query.ManifestHash != second.ManifestHash || query.Agents[0].BindingRevision != 2 {
						t.Error(query)
					}
					return snapshotResponse(result, "")
				case "/v1/projects/" + p.ID + "/messages:send":
					var m nativeMessage
					json.NewDecoder(r.Body).Decode(&m)
					messages = append(messages, m)
					if len(messages) == 1 {
						return response(200, `{"taskId":"T","contextId":"C","status":"input_required"}`)
					}
					if m.TaskID != "" {
						return response(200, `{"taskId":"T","contextId":"C","status":"completed"}`)
					}
					return response(200, `{"taskId":"other","contextId":"new","status":"completed"}`)
				default:
					t.Error(r.URL)
					return response(400, "")
				}
			})
			o.Manifest = &one
			o.Registration = "verify-only"
			c, err := Connect(ctx, o)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			synctest.Wait()
			a := c.Agent("x")
			if err := send(a, "first"); err != nil {
				t.Fatal(err)
			}
			if _, err := c.ReloadManifest(ctx, ManifestInput{}, mode); err == nil || hello != 1 || !a.IsReady() {
				t.Fatal(err, a.Status())
			}
			bad := reloadInput(2)
			bad.Document.AccessClient = "ac_other"
			if _, err := c.ReloadManifest(ctx, bad, mode); err == nil || hello != 1 || !a.IsReady() {
				t.Fatal(err, a.Status())
			}
			go func() { _ = c.Refresh(ctx) }()
			<-started
			diff, err := c.ReloadManifest(ctx, two, mode)
			if err != nil || diff.Before != first.ManifestHash || diff.After != second.ManifestHash || !slices.Equal(diff.Changed, []string{"x"}) {
				t.Fatal(diff, err)
			}
			close(oldRequest)
			synctest.Wait()
			st := a.Status()
			if st.DesiredRevision != 2 || !st.PendingApproval || st.Revision == 99 {
				t.Fatal(st)
			}
			err = send(a, "during")
			if mode == Immediate {
				if err == nil || a.IsAvailable() {
					t.Fatal("downgraded")
				}
			} else if err != nil || st.ActiveRevision != 1 || messages[1].ManifestHash != first.ManifestHash {
				t.Fatal(st, err)
			}
			p.Agents[0] = v1
			p.Agents[0].BindingRevision = 2
			if err = c.Refresh(ctx); err != nil || a.Status().BindingRevision != 2 {
				t.Fatal(err, a.Status())
			}
			if err = send(a, "after"); err != nil || messages[len(messages)-1].ManifestHash != second.ManifestHash {
				t.Fatal(err, messages)
			}
			if _, err = a.ResumeInput(ctx, "T", "C", map[string]any{"yes": true}); err != nil {
				t.Fatal(err)
			}
			last := messages[len(messages)-1]
			if last.BindingRevision != 1 || last.ManifestHash != first.ManifestHash {
				t.Fatal(last)
			}
		})
	}
}

func TestHeartbeatDispatch(t *testing.T) {
	wire, _ := boundFixture(t)
	synctest.Test(t, func(t *testing.T) {
		var h PlanResult
		json.Unmarshal(wire["helloA"].Response, &h)
		p := &h.Projects[0]
		p.Agents[0].Online = "offline"
		p.Agents[0].Ready = false
		p.Agents[0].AllowQueue = true
		p.Agents[1].Online = "unknown"
		p.Agents[1].Ready = false
		p.Agents[1].AllowQueue = true
		p.Agents[1].Available = false
		p.Agents[1].Reason = "queue_full"
		p.Agents[2].Online = "offline"
		p.Agents[2].Ready = false
		b, _ := json.Marshal(h)
		for _, strict := range []bool{false, true} {
			sends := 0
			c := connectTest(t, []string{"demo-a"}, func(r *http.Request) *http.Response {
				if r.URL.Path == "/v1/handshake" {
					return response(200, string(b))
				}
				sends++
				return response(200, `{"taskId":"T","contextId":"C","status":"completed"}`)
			}, func(o *Options) { o.RequireOnline = strict })
			synctest.Wait()
			x := c.Agent("x")
			if x.IsOnline() || x.IsReady() || x.IsAvailable() == strict || (send(x, "queue") == nil) == strict {
				t.Fatal(x.Status())
			}
			if send(c.Agent("y"), "full") == nil {
				t.Fatal("queue full")
			}
			var e *SDKError
			if err := send(c.Agent("g"), "offline"); !errors.As(err, &e) || e.Category != "AgentOfflineError" {
				t.Fatal(err)
			}
			if strict && sends != 0 || !strict && sends != 1 {
				t.Fatal(sends)
			}
			c.Close()
		}
	})
}

func TestClockUsesServerDateAndRoundTrip(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		server := start.Add(30 * 24 * time.Hour)
		time.Sleep(2 * time.Second)
		clock := newTiming(start, http.Header{"Date": {server.UTC().Format(http.TimeFormat)}})
		if time.Until(clock.deadline(server.Add(12*time.Second))) != 10*time.Second {
			t.Fatal(clock)
		}
	})
}

func TestCloseCancelsBusinessRequest(t *testing.T) {
	wire, _ := boundFixture(t)
	synctest.Test(t, func(t *testing.T) {
		started := make(chan struct{})
		c := connectTest(t, []string{"demo-a"}, func(r *http.Request) *http.Response {
			if r.URL.Path == "/v1/handshake" {
				return response(200, string(wire["helloA"].Response))
			}
			close(started)
			<-r.Context().Done()
			return response(200, `{"taskId":"late","contextId":"C","status":"working"}`)
		})
		synctest.Wait()
		result := make(chan error, 1)
		go func() { result <- send(c.Agent("x"), "close") }()
		<-started
		c.Close()
		if err := <-result; err == nil || c.Agent("x").IsAvailable() {
			t.Fatal(err)
		}
	})
}

func TestOptionalAndTerminalWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hello := manifestHello(t, []ResourceIndex{})
		o := registrationOptions(func(r *http.Request) *http.Response { return response(200, hello) })
		optional := false
		o.Registration = "verify-only"
		o.Manifest.Document.Agents = []ManifestAgent{{Name: "writer", Required: &optional}}
		c, err := Connect(context.Background(), o)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		if err := c.WaitUntilReady(context.Background()); err != nil {
			t.Fatal(err)
		}
		var sdk *SDKError
		if err := c.Agent("writer").WaitUntilAvailable(context.Background()); !errors.As(err, &sdk) || sdk.Code != "rejected" || sdk.TraceID != "trace1" {
			t.Fatal(err)
		}
	})
}

func TestResourceOnlyRefreshNeverDiscoversOrRegisters(t *testing.T) {
	wire, _ := fixture(t)
	synctest.Test(t, func(t *testing.T) {
		var h PlanResult
		json.Unmarshal(wire["helloA"].Response, &h)
		h.Projects[0].Permissions.Actions = []string{"registerSkill"}
		body, _ := json.Marshal(h)
		calls := 0
		o := registrationOptions(func(r *http.Request) *http.Response {
			calls++
			if r.URL.Path != "/v1/handshake" {
				t.Error(r.URL)
			}
			if calls == 2 {
				return response(503, "")
			}
			return response(200, string(body))
		})
		o.Manifest.Document.Agents = nil
		c, err := Connect(context.Background(), o)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		synctest.Wait()
		if !c.IsReady() || c.Refresh(context.Background()) == nil || calls != 2 {
			t.Fatal(c.Status(), calls)
		}
	})
}
