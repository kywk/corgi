package a2a

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/protocol"
)

type recoveryRepo struct {
	fixture
	members    []TargetMember
	revoked    bool
	pinned     bool
	gone       bool // the alias no longer resolves for new work
	remoteTask string
}

func (f *recoveryRepo) Lookup(_ context.Context, q protocol.Target) (Route, error) {
	if q.Alias != "notes" || (q.Action != "discover" && q.Action != "read") || (q.TaskID != "" && f.revoked) || (q.TaskID == "" && f.gone) {
		return Route{}, protocol.ErrDenied
	}
	return Route{Publication: protocol.Publication{Alias: "notes", Version: "1", Capability: "notes", Streaming: true}, Members: f.members, PinnedOutbound: f.pinned, RemoteTask: f.remoteTask}, nil
}
func (f *recoveryRepo) LookupInitial(_ context.Context, alias, id string) (protocol.Task, bool, error) {
	return protocol.Task{Alias: alias, ID: "job", ContextID: "chat", Status: "running"}, id == "原訊息🚀", nil
}

func recoveryHTTP(t *testing.T, s Session) http.Handler {
	_, key, _ := ed25519.GenerateKey(nil)
	h, err := Handler(func(*http.Request, string) (Session, error) { return s, nil }, "https://example.invalid", "key", key)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

const recoveryPath = "/v1/projects/p/agents/notes/"

func (f *recoveryRepo) handler(t *testing.T) http.Handler {
	return f.handlerFor(t, identity.APIKey{})
}

func (f *recoveryRepo) handlerFor(t *testing.T, key identity.APIKey) http.Handler {
	d := Dispatcher{Catalog: f, Open: func(context.Context, Caller) (Repository, error) { return f, nil }}
	s, err := d.Session(t.Context(), Caller{ProjectGrant: identity.ProjectGrant{WorkspaceID: "w", ProjectID: "p", ClientID: "client"}, Key: key})
	if err != nil {
		t.Fatal(err)
	}
	return recoveryHTTP(t, s)
}

func recoveryGET(h http.Handler, id, ext string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", recoveryPath+"http/v1/tasks?pageSize=1", nil)
	if id != "" {
		r.Header.Set("Corgi-Message-Id", id)
	}
	if ext != "" {
		r.Header.Set("A2A-Extensions", ext)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestRecoveryLookup(t *testing.T) {
	f := &recoveryRepo{members: []TargetMember{{ConnectionMode: "outbound"}}}
	h := f.handler(t)
	for id, n := range map[string]int{"原訊息🚀": 1, "deleted": 0} {
		w := recoveryGET(h, base64.RawURLEncoding.EncodeToString([]byte(id)), RecoveryURI)
		var out a2a.ListTasksResponse
		if w.Code != 200 || w.Header().Get("A2A-Extensions") != RecoveryURI || w.Header().Get("Corgi-Lookup") != []string{"unknown", "found"}[n] || json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Tasks == nil || len(out.Tasks) != n || out.TotalSize != n || out.PageSize != 1 || n == 1 && out.Tasks[0].ID != "job" {
			t.Fatal(w)
		}
	}
	f.revoked = true
	for _, pair := range [][2]string{{"", RecoveryURI}, {"YQ", ""}, {"YQ==", RecoveryURI}, {"_w", RecoveryURI}, {"YQ", RecoveryURI + "," + RecoveryURI}, {base64.RawURLEncoding.EncodeToString([]byte("原訊息🚀")), RecoveryURI}} {
		w := recoveryGET(h, pair[0], pair[1])
		if w.Code < 400 || w.Header().Get("Corgi-Lookup") != "" || strings.Contains(w.Body.String(), "job") {
			t.Fatal(w)
		}
	}
}

func TestRecoveryWithoutActiveMembers(t *testing.T) {
	outbound, direct := []TargetMember{{ConnectionMode: "outbound"}}, []TargetMember{{ConnectionMode: "direct"}}
	noRead := identity.APIKey{Policies: []*identity.AdminGrant{{Enabled: true, Actions: []string{"invoke"}}}}
	for name, tc := range map[string]struct {
		repo           *recoveryRepo
		key            identity.APIKey
		found, unknown bool
	}{
		"members disabled":      {&recoveryRepo{pinned: true}, identity.APIKey{}, true, true},
		"alias gone":            {&recoveryRepo{pinned: true, gone: true}, identity.APIKey{}, true, false},
		"active outbound":       {&recoveryRepo{members: outbound}, identity.APIKey{}, true, true},
		"direct disabled":       {&recoveryRepo{}, identity.APIKey{}, false, false},
		"direct":                {&recoveryRepo{members: direct}, identity.APIKey{}, false, false},
		"task ran on direct":    {&recoveryRepo{members: outbound, remoteTask: "up"}, identity.APIKey{}, false, false},
		"key without read":      {&recoveryRepo{members: outbound, pinned: true}, noRead, false, false},
		"task access withdrawn": {&recoveryRepo{members: outbound, pinned: true, revoked: true}, identity.APIKey{}, false, true},
	} {
		h := tc.repo.handlerFor(t, tc.key)
		for id, want := range map[string]bool{"原訊息🚀": tc.found, "never sent": tc.unknown} {
			w := recoveryGET(h, base64.RawURLEncoding.EncodeToString([]byte(id)), RecoveryURI)
			if ok := w.Code == 200 && w.Header().Get("Corgi-Lookup") != ""; ok != want || !want && (w.Code < 400 || strings.Contains(w.Body.String(), "job")) {
				t.Errorf("%s: %s = %d %v %s", name, id, w.Code, w.Header(), w.Body)
			}
		}
	}
}

func TestRecoveryCard(t *testing.T) {
	f := &recoveryRepo{}
	h := f.handler(t)
	for _, modes := range [][]string{{"outbound"}, {"direct"}, {"outbound", "direct"}, nil} {
		f.members = nil
		for _, mode := range modes {
			f.members = append(f.members, TargetMember{ConnectionMode: mode})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", recoveryPath+".well-known/agent-card.json", nil))
		var c a2a.AgentCard
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &c) != nil {
			t.Fatal(w)
		}
		found := false
		for _, ext := range c.Capabilities.Extensions {
			if ext.URI == RecoveryURI {
				found = ext.Params["lookupByMessageId"] == true && ext.Params["retention"] == "taskLifetime"
			}
		}
		if found != (len(modes) == 1 && modes[0] == "outbound") {
			t.Fatal(modes, w)
		}
	}
}

func TestRecoverySubscribe(t *testing.T) {
	for _, revoke := range []bool{false, true} {
		checks := 0
		h := recoveryHTTP(t, Session{ProjectID: "p", Service: &service{}, checkRead: func(context.Context, string) error {
			checks++
			if revoke && checks > 1 {
				return protocol.ErrDenied
			}
			return nil
		}})
		r := httptest.NewRequest("POST", recoveryPath+"http/v1/tasks/job:subscribe", strings.NewReader("{}"))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "text/event-stream")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/event-stream") || !strings.Contains(w.Body.String(), "job") || strings.Contains(w.Body.String(), "answer") == revoke || checks < 2 {
			t.Fatal(w)
		}
	}
}

func TestRecoveryRejectScopeAndFilters(t *testing.T) {
	f := &recoveryRepo{members: []TargetMember{{ConnectionMode: "outbound"}}}
	h := f.handler(t)
	for _, path := range []string{"other/http/v1/tasks?pageSize=1", "notes/http/v1/tasks?pageSize=2", "notes/http/v1/tasks?pageSize=1&contextId=chat", "notes/http/v1/tasks"} {
		r := httptest.NewRequest("GET", "/v1/projects/p/agents/"+path, nil)
		r.Header.Set("A2A-Extensions", RecoveryURI)
		r.Header.Set("Corgi-Message-Id", base64.RawURLEncoding.EncodeToString([]byte("原訊息🚀")))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code < 400 || w.Header().Get("Corgi-Lookup") != "" || strings.Contains(w.Body.String(), "job") {
			t.Fatal(path, w)
		}
	}
}
