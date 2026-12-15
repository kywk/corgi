package availability

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"testing"
)

type project struct {
	ID, Workspace, Slug string
	Aliases             []string
}
type result struct {
	Status                 string
	Visible, Ready, Events []string
	Error                  *string
	Counts                 map[string]int
}
type step struct {
	ID, Op, Project, Alias, Wire string
	Seconds                      int
	Expect                       result
}
type exchange struct {
	Method, Path string
	HTTP         int
	Body         struct {
		Projects []struct{ Ref string }
		Enabled  *bool
		Revision int
		Message  struct{ MessageID string }
	}
	Response json.RawMessage
}
type snapshot struct {
	ProjectID string
	Revision  int
	Project   struct {
		Enabled, Available bool
		Reason             *string
	}
	Targets []struct {
		Alias, Kind        string
		Enabled, Available bool
		Reason             *string
	}
}
type state struct {
	pending        string
	authorized     bool
	status         string
	visible, ready []string
	reasons        map[string]string
	confirmed      int
}

// Synthetic transport only. Keep the committed switches separate from client observations.
func TestAT02(t *testing.T) {
	data, err := os.ReadFile("cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Projects map[string]project
		Keys     map[string]struct {
			Workspace string
			Grants    []string
		}
		Group struct {
			Project, Alias string
			Members        []string
		}
		Wire  map[string]exchange
		Steps []step
	}
	if err = json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	k := f.Keys["K"]
	if k.Workspace != "W" || !slices.Equal(k.Grants, []string{"A", "B"}) ||
		f.Projects["D"].Workspace != "W2" || f.Projects["D"].Slug != f.Projects["A"].Slug ||
		f.Projects["A"].ID == f.Projects["B"].ID || !slices.Equal(f.Group.Members, []string{"x", "y"}) {
		t.Fatal("invalid scope controls")
	}
	clients := map[string]*state{}
	disabled := map[string]bool{}
	for n := range f.Projects {
		clients[n] = &state{status: "INITIALIZING", visible: []string{}, ready: []string{}, reasons: map[string]string{}}
	}
	revision, now := 1, 0
	seen := map[string]bool{}
	total := map[string]int{}
	for _, s := range f.Steps {
		ok := t.Run(s.ID, func(t *testing.T) {
			n := s.Project
			c, p := clients[n], f.Projects[n]
			if c == nil || seen[s.ID] {
				t.Fatal("unknown project or duplicate step")
			}
			seen[s.ID] = true
			w := f.Wire[s.Wire]
			path := "/v1/projects/" + p.ID
			check := func(condition bool) {
				t.Helper()
				if !condition {
					t.Fatalf("invalid %s exchange %s", s.Op, s.Wire)
				}
			}
			decode := func(v any) {
				t.Helper()
				if err := json.Unmarshal(w.Response, v); err != nil {
					t.Fatal(err)
				}
			}
			counts := map[string]int{"handshake": 0, "status": 0, "business": 0, "execution": 0, "admin": 0}
			events := []string{}
			reason := ""
			observe := func(status string, ready []string, reasons map[string]string) {
				if c.status != status {
					events = append(events, "project")
				}
				for _, a := range c.visible {
					if slices.Contains(c.ready, a) != slices.Contains(ready, a) || c.reasons[a] != reasons[a] {
						events = append(events, a)
					}
				}
				c.status, c.ready, c.reasons = status, ready, reasons
			}
			switch s.Op {
			case "start":
				check(c.status == "INITIALIZING" && w.Method == "POST" && w.Path == "/v1/handshake" && len(w.Body.Projects) == 1)
				ref := w.Body.Projects[0].Ref
				check(ref == p.ID || ref == p.Slug && k.Workspace == p.Workspace)
				counts["handshake"]++
				c.pending, c.status = s.Wire, "HANDSHAKING"
			case "release":
				check(c.pending != "" && c.pending == s.Wire && w.HTTP == 200)
				c.pending = ""
				var reply struct {
					Workspace struct{ ID string }
					Projects  []struct {
						Index       int
						ID, Slug    string
						Permissions struct {
							Access  bool
							Actions []string
						}
					}
					Errors []map[string]any
				}
				decode(&reply)
				check(reply.Workspace.ID == k.Workspace)
				c.authorized = k.Workspace == p.Workspace && slices.Contains(k.Grants, n)
				if c.authorized {
					check(len(reply.Projects) == 1 && len(reply.Errors) == 0)
					item := reply.Projects[0]
					check(item.Index == 0 && item.ID == p.ID && item.Slug == p.Slug && item.Permissions.Access && slices.Equal(item.Permissions.Actions, []string{"discover", "invoke"}))
				} else {
					reason = "project_inaccessible"
					check(len(reply.Projects) == 0 && len(reply.Errors) == 1 && reply.Errors[0]["index"] == float64(0) && reply.Errors[0]["code"] == reason && reply.Errors[0]["traceId"] != nil && reply.Errors[0]["retryable"] == false && reply.Errors[0]["accessClient"] == nil)
					c.status = "UNAUTHORIZED"
				}
			case "timeout":
				check(c.pending != "" && s.Wire == "")
				reason = "wait_timeout"
			case "edit":
				route := "/v1/admin/workspaces/" + k.Workspace + "/projects/" + p.ID
				if s.Alias != "" {
					check(slices.Contains(p.Aliases, s.Alias))
					route += "/publications/" + s.Alias
				}
				check(w.Method == "PUT" && w.Path == route+"/availability" && w.Body.Revision == revision && w.Body.Enabled != nil && w.HTTP == 200)
				counts["admin"]++
				disabled[p.ID+"/"+s.Alias] = !*w.Body.Enabled
				revision++
				var ack struct{ Revision int }
				decode(&ack)
				check(ack.Revision == revision)
			case "poll":
				check(c.authorized && w.Method == "GET" && w.Path == path+"/availability" && w.HTTP == 200)
				counts["status"]++
				var snap snapshot
				decode(&snap)
				up := !disabled[p.ID+"/"]
				check(snap.Revision == revision && snap.ProjectID == p.ID && snap.Project.Enabled == up && snap.Project.Available == up)
				status := "AVAILABLE"
				if !up {
					status = "SUSPENDED"
				}
				check(up && snap.Project.Reason == nil || !up && snap.Project.Reason != nil && *snap.Project.Reason == "project_suspended")
				visible, ready := []string{}, []string{}
				reasons := map[string]string{}
				for _, target := range snap.Targets {
					a := target.Alias
					visible = append(visible, a)
					enabled := !disabled[p.ID+"/"+a]
					want := ""
					if !up {
						want = "project_suspended"
					} else if !enabled {
						want = "target_disabled"
					}
					kind := "agent"
					if n == f.Group.Project && a == f.Group.Alias {
						kind = "group"
						if want == "" && !slices.ContainsFunc(f.Group.Members, func(m string) bool { return !disabled[p.ID+"/"+m] }) {
							want = "no_eligible_member"
						}
					}
					check(target.Kind == kind && target.Enabled == enabled && target.Available == (want == ""))
					if want == "" {
						check(target.Reason == nil)
						ready = append(ready, a)
					} else {
						check(target.Reason != nil && *target.Reason == want)
						reasons[a] = want
					}
				}
				check(slices.Equal(visible, p.Aliases))
				c.visible, c.confirmed = visible, now
				observe(status, ready, reasons)
			case "advance":
				check(s.Wire == "" && s.Seconds == 90)
				now += s.Seconds
				check(now-c.confirmed >= 90)
				reasons := map[string]string{}
				for _, a := range c.visible {
					reasons[a] = "snapshot_expired"
				}
				observe("UNAVAILABLE", []string{}, reasons)
			case "send":
				if s.ID == "fast" {
					check(clients["B"].pending != "")
				}
				switch c.status {
				case "HANDSHAKING":
					reason = "not_ready"
				case "UNAUTHORIZED":
					reason = "project_inaccessible"
				case "SUSPENDED":
					reason = "project_suspended"
				case "UNAVAILABLE":
					reason = "snapshot_expired"
				case "AVAILABLE":
					if !slices.Contains(c.ready, s.Alias) {
						reason = c.reasons[s.Alias]
						check(reason != "")
					}
				default:
					t.Fatal(c.status)
				}
				if reason != "" {
					check(s.Wire == "")
					break
				}
				counts["business"]++
				check(w.Method == "POST" && w.Path == path+"/agents/"+s.Alias+"/http/message:send" && w.Body.Message.MessageID == s.ID)
				check(k.Workspace == p.Workspace && slices.Contains(k.Grants, n) && slices.Contains(p.Aliases, s.Alias) && !disabled[p.ID+"/"])
				if disabled[p.ID+"/"+s.Alias] {
					reason = "target_disabled"
					var denied struct{ Error struct{ Code string } }
					decode(&denied)
					check(w.HTTP == 403 && denied.Error.Code == reason)
					c.ready = slices.DeleteFunc(c.ready, func(a string) bool { return a == s.Alias })
					c.reasons[s.Alias] = reason
					events = append(events, s.Alias)
				} else {
					var accepted struct{ Task struct{ ID string } }
					decode(&accepted)
					check(w.HTTP == 200 && accepted.Task.ID != "")
					counts["execution"]++
				}
			default:
				t.Fatal(s.Op)
			}
			got := result{c.status, c.visible, c.ready, events, nil, counts}
			if reason != "" {
				got.Error = &reason
			}
			if !reflect.DeepEqual(got, s.Expect) {
				b, _ := json.Marshal(got)
				t.Fatalf("unexpected observation %s", b)
			}
			for key, v := range counts {
				total[key] += v
			}
		})
		if !ok {
			t.FailNow()
		}
	}
	for _, id := range []string{"fast", "pending", "denied", "release-D", "slow", "stale", "blocked", "peer", "sibling", "paused", "peer-paused", "still-off", "resumed", "restored", "group-off", "group-on", "expired", "fresh-send"} {
		if !seen[id] {
			t.Error("missing", id)
		}
	}
	if !reflect.DeepEqual(total, map[string]int{"handshake": 4, "status": 9, "admin": 6, "business": 10, "execution": 9}) {
		t.Errorf("unexpected request totals %v", total)
	}
	t.Logf("%d steps %v", len(seen), total)
}
