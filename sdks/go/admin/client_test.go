package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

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

func TestAdminConsumers_Keys_AndKeyRequests(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)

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

		// Keys
		case r.Method == http.MethodGet && r.URL.Path == "/v1/admin/workspaces/ws-1/projects/pr-1/keys":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"keys": []Key{{ID: "key-1", WorkspaceID: "ws-1", ProjectID: "pr-1", Name: "dev", Status: "active", CreatedAt: now}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/admin/workspaces/ws-1/projects/pr-1/keys":
			var req CreateKeyRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Environment == "prod" {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":{"code":"approval_required","message":"prod keys require approval"}}`))
				return
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(IssuedKey{
				Key:   Key{ID: "key-1", WorkspaceID: "ws-1", ProjectID: "pr-1", Name: req.Name, Environment: req.Environment, Status: "active", CreatedAt: now},
				Token: "corgi_k_once",
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/v1/admin/workspaces/ws-1/projects/pr-1/keys/key-1":
			var req UpdateKeyRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			rps := 0
			if req.RateLimitRPS != nil {
				rps = *req.RateLimitRPS
			}
			_ = json.NewEncoder(w).Encode(Key{ID: "key-1", RateLimitRPS: rps, Status: "active", CreatedAt: now})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/admin/workspaces/ws-1/projects/pr-1/keys/key-1/rotate":
			w.WriteHeader(http.StatusCreated)
			prev := "key-1"
			_ = json.NewEncoder(w).Encode(IssuedKey{
				Key:   Key{ID: "key-2", LineageID: "key-1", SupersedesKeyID: &prev, Status: "active", CreatedAt: now},
				Token: "corgi_k_rotated",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/admin/workspaces/ws-1/projects/pr-1/keys/key-1/suspend":
			reason := "incident"
			_ = json.NewEncoder(w).Encode(Key{ID: "key-1", Status: "suspended", SuspendedReason: &reason, CreatedAt: now})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/admin/workspaces/ws-1/projects/pr-1/keys/key-1/resume":
			_ = json.NewEncoder(w).Encode(Key{ID: "key-1", Status: "active", CreatedAt: now})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/admin/workspaces/ws-1/projects/pr-1/keys/key-1/claim":
			_ = json.NewEncoder(w).Encode(Key{ID: "key-1", OwningTeam: "platform", HandoverState: "none", CreatedAt: now})
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/admin/workspaces/ws-1/projects/pr-1/keys/key-1":
			w.WriteHeader(http.StatusNoContent)

		// Key Requests
		case r.Method == http.MethodPost && r.URL.Path == "/v1/admin/workspaces/ws-1/projects/pr-1/key-requests":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(KeyRequest{ID: "req-1", WorkspaceID: "ws-1", ProjectID: "pr-1", Environment: "prod", Status: "pending"})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/admin/key-requests":
			if r.URL.Query().Get("workspace_id") != "ws-1" || r.URL.Query().Get("status") != "pending" {
				t.Errorf("unexpected ListKeyRequests query: %s", r.URL.RawQuery)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"requests": []KeyRequest{{ID: "req-1", WorkspaceID: "ws-1", ProjectID: "pr-1", Environment: "prod", Status: "pending"}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/admin/workspaces/ws-1/projects/pr-1/key-requests/req-1/approve":
			_ = json.NewEncoder(w).Encode(KeyRequest{ID: "req-1", Status: "approved"})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/admin/workspaces/ws-1/projects/pr-1/key-requests/req-1/reject":
			reason := "not needed"
			_ = json.NewEncoder(w).Encode(KeyRequest{ID: "req-1", Status: "rejected", Reason: &reason})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/admin/workspaces/ws-1/projects/pr-1/key-requests/req-1/issue":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(IssuedKey{
				Key:   Key{ID: "key-prod-1", Environment: "prod", Status: "active", CreatedAt: now},
				Token: "corgi_k_prod_once",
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

	// Keys
	keys, err := c.ListKeys(ctx, "ws-1", "pr-1")
	if err != nil || len(keys) != 1 {
		t.Fatalf("ListKeys: %+v err=%v", keys, err)
	}
	if _, err := c.CreateKey(ctx, "ws-1", "pr-1", CreateKeyRequest{Name: "p", Environment: "prod", OwnerActorID: "a", OwningTeam: "t"}); err == nil {
		t.Fatal("expected 403 approval_required for prod key direct creation")
	} else if apiErr, ok := corgi.IsAPIError(err); !ok || apiErr.Code != "approval_required" {
		t.Fatalf("expected approval_required APIError, got %v", err)
	}
	issued, err := c.CreateKey(ctx, "ws-1", "pr-1", CreateKeyRequest{Name: "dev", Environment: "non_prod", OwnerActorID: "a", OwningTeam: "t"})
	if err != nil || issued.Token != "corgi_k_once" {
		t.Fatalf("CreateKey: %+v err=%v", issued, err)
	}
	rps := 25
	updated, err := c.UpdateKey(ctx, "ws-1", "pr-1", "key-1", UpdateKeyRequest{RateLimitRPS: &rps})
	if err != nil || updated.RateLimitRPS != 25 {
		t.Fatalf("UpdateKey: %+v err=%v", updated, err)
	}
	overlap := 14
	rotated, err := c.RotateKey(ctx, "ws-1", "pr-1", "key-1", RotateKeyRequest{OverlapDays: &overlap})
	if err != nil || rotated.Token != "corgi_k_rotated" {
		t.Fatalf("RotateKey: %+v err=%v", rotated, err)
	}
	suspended, err := c.SuspendKey(ctx, "ws-1", "pr-1", "key-1", "incident")
	if err != nil || suspended.Status != "suspended" {
		t.Fatalf("SuspendKey: %+v err=%v", suspended, err)
	}
	resumed, err := c.ResumeKey(ctx, "ws-1", "pr-1", "key-1", "resolved")
	if err != nil || resumed.Status != "active" {
		t.Fatalf("ResumeKey: %+v err=%v", resumed, err)
	}
	claimed, err := c.ClaimKey(ctx, "ws-1", "pr-1", "key-1", ClaimKeyRequest{OwningTeam: "platform"})
	if err != nil || claimed.OwningTeam != "platform" {
		t.Fatalf("ClaimKey: %+v err=%v", claimed, err)
	}
	if err := c.DeleteKey(ctx, "ws-1", "pr-1", "key-1"); err != nil {
		t.Fatalf("DeleteKey: %v", err)
	}

	// Key Requests
	kr, err := c.CreateKeyRequest(ctx, "ws-1", "pr-1", CreateKeyRequestInput{
		Name: "prod-web", Environment: "prod", OwnerActorID: "alice", OwningTeam: "web",
	})
	if err != nil || kr.Status != "pending" {
		t.Fatalf("CreateKeyRequest: %+v err=%v", kr, err)
	}
	krs, err := c.ListKeyRequests(ctx, ListKeyRequestsQuery{WorkspaceID: "ws-1", Status: "pending"})
	if err != nil || len(krs) != 1 {
		t.Fatalf("ListKeyRequests: %+v err=%v", krs, err)
	}
	approved, err := c.ApproveKeyRequest(ctx, "ws-1", "pr-1", "req-1", "LGTM")
	if err != nil || approved.Status != "approved" {
		t.Fatalf("ApproveKeyRequest: %+v err=%v", approved, err)
	}
	rejected, err := c.RejectKeyRequest(ctx, "ws-1", "pr-1", "req-1", "not needed")
	if err != nil || rejected.Status != "rejected" {
		t.Fatalf("RejectKeyRequest: %+v err=%v", rejected, err)
	}
	prodIssued, err := c.IssueKeyRequest(ctx, "ws-1", "pr-1", "req-1")
	if err != nil || prodIssued.Token != "corgi_k_prod_once" {
		t.Fatalf("IssueKeyRequest: %+v err=%v", prodIssued, err)
	}
}
