package admin

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	corgi "github.com/whippet/corgi/sdks/go"
)

func TestAdminSessionCookie_LoginLDAPAndTokenAndOriginAndLogout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Origin"); got != "https://admin.example.com" {
			t.Errorf("Origin = %q, want https://admin.example.com", got)
		}
		w.Header().Set("Content-Type", corgi.MediaTypeJSON)

		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/admin/session":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["admin_token"] != "boot-123" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":{"code":"unauthenticated","message":"bad token"}}`))
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "gateway_admin_session", Value: "sess-boot", Path: "/v1/admin"})
			_ = json.NewEncoder(w).Encode(Session{
				Actor: Actor{Kind: "bootstrap", ID: "bootstrap", Role: "superadmin"},
			})

		case r.Method == http.MethodPost && r.URL.Path == "/v1/admin/session/ldap":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["username"] != "alice" || body["password"] != "s3cr3t" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "gateway_admin_session", Value: "sess-ldap-alice", Path: "/v1/admin"})
			_ = json.NewEncoder(w).Encode(Session{
				Actor: Actor{Kind: "human", ID: "actor-alice", Role: "workspace admin"},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/v1/admin/session":
			cookie, err := r.Cookie("gateway_admin_session")
			if err != nil || cookie.Value != "sess-ldap-alice" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":{"code":"unauthenticated","message":"missing session cookie"}}`))
				return
			}
			_ = json.NewEncoder(w).Encode(Session{
				Actor:      Actor{Kind: "human", ID: "actor-alice", Role: "workspace admin"},
				Workspaces: []SessionWorkspace{{ID: "ws-1", ProjectIDs: []string{"pr-1"}}},
			})

		case r.Method == http.MethodDelete && r.URL.Path == "/v1/admin/session":
			http.SetCookie(w, &http.Cookie{Name: "gateway_admin_session", Value: "", MaxAge: -1, Path: "/v1/admin"})
			w.WriteHeader(http.StatusNoContent)

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// Reject http:// by default
	if _, err := NewClient(Config{BaseURL: "http://admin.example.com"}); err == nil {
		t.Fatal("expected error for http:// BaseURL when AllowInsecureHTTP is false")
	}

	c, err := NewClient(Config{
		BaseURL:           srv.URL,
		Origin:            "https://admin.example.com",
		AllowInsecureHTTP: true,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	// Token login
	sess, err := c.LoginWithToken(context.Background(), "boot-123")
	if err != nil || sess.Actor.ID != "bootstrap" {
		t.Fatalf("LoginWithToken: sess=%+v err=%v", sess, err)
	}
	if c.SessionCookie() != "sess-boot" {
		t.Fatalf("SessionCookie = %q, want sess-boot", c.SessionCookie())
	}

	// LDAP login replaces cookie
	sess, err = c.LoginWithLDAP(context.Background(), "alice", "s3cr3t")
	if err != nil || sess.Actor.ID != "actor-alice" {
		t.Fatalf("LoginWithLDAP: sess=%+v err=%v", sess, err)
	}
	if c.SessionCookie() != "sess-ldap-alice" {
		t.Fatalf("SessionCookie = %q, want sess-ldap-alice", c.SessionCookie())
	}

	// GetSession uses stored cookie automatically
	gotSess, err := c.GetSession(context.Background())
	if err != nil || len(gotSess.Workspaces) != 1 || gotSess.Workspaces[0].ID != "ws-1" {
		t.Fatalf("GetSession: %+v err=%v", gotSess, err)
	}

	// Logout clears cookie
	if err := c.Logout(context.Background()); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	if c.SessionCookie() != "" {
		t.Fatalf("expected empty cookie after Logout, got %q", c.SessionCookie())
	}
}

func TestAdminOAuthConsumers(t *testing.T) {

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer admin-bearer" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":"unauthenticated","message":"missing bearer"}}`))
			return
		}
		w.Header().Set("Content-Type", corgi.MediaTypeJSON)

		switch {
		// Consumers
		case r.Method == http.MethodGet && r.URL.Path == "/v1/admin/workspaces/ws-1/projects/pr-1/consumers":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"consumers": []Consumer{{ConsumerID: "web-1", Enabled: true, Actions: []string{"invoke"}, Targets: []string{"summary"}}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/admin/workspaces/ws-1/projects/pr-1/consumers/web-1":
			_ = json.NewEncoder(w).Encode(Consumer{ConsumerID: "web-1", Issuer: "https://idp.example", ClientID: "web-1", Enabled: true, Actions: []string{"discover", "invoke"}, Targets: []string{"summary"}})
		case r.Method == http.MethodPut && r.URL.Path == "/v1/admin/workspaces/ws-1/projects/pr-1/consumers/web-1":
			var req PutConsumerRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			_ = json.NewEncoder(w).Encode(Consumer{
				ConsumerID: "web-1",
				Issuer:     req.Issuer,
				ClientID:   req.ClientID,
				Enabled:    req.Enabled,
				Actions:    req.Actions,
				Targets:    req.Targets,
			})

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c, err := NewClient(Config{
		BaseURL:           srv.URL,
		TokenProvider:     corgi.StaticTokenProvider("admin-bearer"),
		AllowInsecureHTTP: true,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	ctx := context.Background()

	// Consumers
	consumers, err := c.ListConsumers(ctx, "ws-1", "pr-1")
	if err != nil || len(consumers) != 1 {
		t.Fatalf("ListConsumers: %+v err=%v", consumers, err)
	}
	gotConsumer, err := c.GetConsumer(ctx, "ws-1", "pr-1", "web-1")
	if err != nil || gotConsumer.ClientID != "web-1" {
		t.Fatalf("GetConsumer: %+v err=%v", gotConsumer, err)
	}
	putConsumer, err := c.PutConsumer(ctx, "ws-1", "pr-1", "web-1", PutConsumerRequest{
		Issuer:   "https://idp.example",
		ClientID: "web-1",
		Enabled:  true,
		Actions:  []string{"discover", "invoke", "read"},
		Targets:  []string{"summary"},
	})
	if err != nil || len(putConsumer.Actions) != 3 {
		t.Fatalf("PutConsumer: %+v err=%v", putConsumer, err)
	}

}
func TestWorkspaceKeyLifecycle(t *testing.T) {
	const root = "/v1/admin/workspaces/W/"
	ctx := context.Background()
	expected := []string{
		"GET api-keys",
		"POST api-keys",
		"GET api-keys/L",
		"PATCH api-keys/L",
		"PATCH api-keys/L",
		"POST api-keys/L/rotate",
		"POST api-keys/L/suspend",
		"POST api-keys/L/resume",
		"POST api-keys/L/revoke",
		"POST key-requests",
		"GET key-requests?status=approved",
		"POST key-requests/R/approve",
		"POST key-requests/R/reject",
		"POST key-requests/S/issue",
		"POST key-requests/S/issue",
		"GET projects/P/availability",
		"PUT projects/P/availability",
		"GET projects/P/publications/x/availability",
		"PUT projects/P/publications/x/availability",
		"PATCH api-keys/L",
		"POST api-keys/L/claim",
		"POST api-keys/M/claim",
	}
	i := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if i >= len(expected) || r.Method+" "+strings.TrimPrefix(r.URL.RequestURI(), root) != expected[i] || !strings.HasPrefix(r.URL.Path, root) {
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			w.WriteHeader(400)
			return
		}
		i++
		var data map[string]any
		if r.Method != "GET" {
			json.NewDecoder(r.Body).Decode(&data)
			if data["revision"] != float64(4) {
				t.Error(data)
			}
		}
		switch i {
		case 11:
			io.WriteString(w, `{"items":[{"id":"S","status":"approved","keyId":null}],"revision":4}`)
			return
		case 1:
			io.WriteString(w, `{"items":[{"id":"row-1","grants":[{"projectId":"A","enabled":true,"actions":[],"targets":[]}]}],"revision":4}`)
			return
		case 2, 10:
			var grants any
			json.Unmarshal([]byte(`[{"projectId":"P","enabled":true,"actions":["invoke"],"targets":["x"],"createSubproject":false}]`), &grants)
			if !reflect.DeepEqual(data["grants"], grants) || data["owner"] != "user" || data["owningTeam"] != "team" {
				t.Error(data)
			}
		case 4:
			if _, ok := data["grants"]; ok {
				t.Error("omitted grants replaced")
			}
		case 5:
			if !reflect.DeepEqual(data["grants"], []any{}) {
				t.Error(data)
			}
		case 12:
			w.WriteHeader(403)
			io.WriteString(w, `{"error":{"code":"second_reviewer_required"}}`)
			return
		case 21, 22:
			if i == 21 && (len(data) != 2 || data["owningTeam"] != "ops") || i == 22 && len(data) != 1 {
				t.Error(data)
			}
			io.WriteString(w, `{"owner":"next","handoverState":"none"}`)
			return
		case 14:
			if len(data) != 1 {
				t.Error(data)
			}
			w.WriteHeader(201)
			io.WriteString(w, `{"key":{"lineageId":"L"},"token":"once"}`)
			return
		case 15, 19:
			w.WriteHeader(409)
			return
		case 17:
			if data["enabled"] != false {
				t.Error(data)
			}
		case 20:
			w.WriteHeader(404)
			return
		}
		io.WriteString(w, `{"revision":5,"lineageId":"L"}`)
	}))
	defer srv.Close()
	c, err := NewClient(Config{BaseURL: srv.URL, AllowInsecureHTTP: true, TokenProvider: corgi.StaticTokenProvider("operator")})
	if err != nil {
		t.Fatal(err)
	}
	check := func(_ any, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	denied := func(status int, err error) {
		t.Helper()
		if e, ok := corgi.IsAPIError(err); !ok || e.StatusCode != status {
			t.Fatal(err)
		}
	}
	page, err := c.ListKeys(ctx, "W", "")
	if err != nil || page.Revision != 4 || len(page.Items) != 1 || page.Items[0].LineageID != "" || len(page.Items[0].Grants) != 1 || page.Items[0].Grants[0].ProjectID != "A" {
		t.Fatal(page, err)
	}
	req := CreateKeyRequest{Name: "example", Owner: "user", OwningTeam: "team", Revision: 4, Grants: []Grant{{ProjectID: "P", Enabled: true, Actions: []string{"invoke"}, Targets: []string{"x"}}}}
	check(c.CreateKey(ctx, "W", req))
	check(c.GetKey(ctx, "W", "L"))
	check(c.UpdateKey(ctx, "W", "L", UpdateKeyRequest{Revision: 4}))
	check(c.UpdateKey(ctx, "W", "L", UpdateKeyRequest{Revision: 4, Grants: &[]Grant{}}))
	check(c.RotateKey(ctx, "W", "L", RotateKeyRequest{Revision: 4}))
	action := ActionRequest{Revision: 4, Reason: "review"}
	check(c.SuspendKey(ctx, "W", "L", action))
	check(c.ResumeKey(ctx, "W", "L", action))
	check(c.RevokeKey(ctx, "W", "L", action))
	req.Environment = "prod"
	check(c.CreateKeyRequest(ctx, "W", req))
	requests, err := c.ListKeyRequests(ctx, "W", ListKeyRequestsQuery{Status: "approved"})
	if err != nil || len(requests.Items) != 1 || requests.Items[0].ID != "S" || requests.Items[0].KeyID != nil {
		t.Fatal("approved request", err)
	}
	_, err = c.ApproveKeyRequest(ctx, "W", "R", action)
	denied(403, err)
	check(c.RejectKeyRequest(ctx, "W", "R", action))
	key, err := c.IssueKeyRequest(ctx, "W", requests.Items[0].ID, requests.Revision)
	if err != nil || key.Token != "once" || key.Key.LineageID != "L" {
		t.Fatal("issue", err)
	}
	_, err = c.IssueKeyRequest(ctx, "W", requests.Items[0].ID, requests.Revision)
	denied(409, err)
	check(c.GetProjectAvailability(ctx, "W", "P"))
	check(c.SetProjectAvailability(ctx, "W", "P", false, 4))
	check(c.GetPublicationAvailability(ctx, "W", "P", "x"))
	_, err = c.SetPublicationAvailability(ctx, "W", "P", "x", true, 4)
	denied(409, err)
	_, err = c.UpdateKey(ctx, "W", "L", UpdateKeyRequest{Revision: 4, Grants: &[]Grant{{ProjectID: "foreign"}}})
	denied(404, err)
	claimed, err := c.ClaimKey(ctx, "W", "L", ClaimKeyRequest{Revision: 4, OwningTeam: "ops"})
	if err != nil || claimed.Owner != "next" || claimed.HandoverState != "none" {
		t.Fatal("claim", err)
	}
	check(c.ClaimKey(ctx, "W", "M", ClaimKeyRequest{Revision: 4}))
}
