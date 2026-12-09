package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

func TestRudySandboxTestSiteConfiguration(t *testing.T) {
	file, err := os.Open("../../examples/rudy-sandbox/test-site-admin-config.json")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var admin AdminConfig
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&admin); err != nil || len(admin.RudySandboxTestSites) != 1 {
		t.Fatalf("invalid site configuration example: %v", err)
	}
	entry := admin.RudySandboxTestSites[0]
	key := bytes.Repeat([]byte{7}, 32)
	setup := func(entry RudySandboxTestSite) map[sandboxTestSiteKey]sandboxTestSite {
		t.Helper()
		sites, err := configureSandboxTestSites([]RudySandboxTestSite{entry}, key)
		if err != nil {
			t.Fatal(err)
		}
		return sites
	}
	t.Setenv(entry.CredentialEnv, "")
	if _, err := configureSandboxTestSites(admin.RudySandboxTestSites, key); err == nil {
		t.Fatal("missing dedicated credential was accepted")
	}
	t.Setenv(entry.CredentialEnv, "synthetic-ticket-secret")
	g := &Gateway{sandboxTestSites: setup(entry)}
	site := g.sandboxTestSites[sandboxTestSiteKey{entry.Scope, entry.ID}]
	run := rudySandboxRun{Scope: entry.Scope, testSiteBinding: site.binding,
		rudySandboxDefinition: rudySandboxDefinition{TestSite: &site.sandboxTestSiteView}}
	entry.Name = "更新站點顯示名稱"
	g.sandboxTestSites = setup(entry)
	if _, err := g.sandboxRunTestSite(run); err != nil {
		t.Fatalf("a display name change invalidated the original site: %v", err)
	}
	t.Setenv(entry.CredentialEnv, "rotated-synthetic-secret")
	g.sandboxTestSites = setup(entry)
	if _, err := g.sandboxRunTestSite(run); err != errSandboxTestSite {
		t.Fatalf("changed credential reused the old site's authorization: %v", err)
	}
	for _, endpoint := range []string{"http://test.example.invalid/tickets", "https://user@test.example.invalid/tickets", "https://test.example.invalid/tickets?target=other"} {
		entry.Endpoint = endpoint
		if _, err := configureSandboxTestSites([]RudySandboxTestSite{entry}, key); err == nil {
			t.Errorf("invalid site endpoint accepted: %s", endpoint)
		}
	}
}

func TestRudySandboxTestSiteRedirectAndReceipt(t *testing.T) {
	var reached atomic.Bool
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tickets":
			if r.Method == http.MethodGet {
				json.NewEncoder(w).Encode(map[string]string{"work_id": "different-run/case-id", "ticket_id": "TEST-TICKET-42"})
				return
			}
			http.Redirect(w, r, "/unapproved", http.StatusTemporaryRedirect)
		default:
			reached.Store(true)
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer server.Close()
	t.Setenv("CORGI_SANDBOX_SITE_FIXTURE", "synthetic-ticket-secret")
	entry := RudySandboxTestSite{Scope: Scope{WorkspaceID: sandboxWorkspace, ProjectID: sandboxProject}, ID: "test", Name: "Test site",
		Endpoint: server.URL + "/tickets", CredentialEnv: "CORGI_SANDBOX_SITE_FIXTURE"}
	sites, err := configureSandboxTestSites([]RudySandboxTestSite{entry}, bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	client := newSandboxTicketClient()
	client.Transport = server.Client().Transport
	g := &Gateway{sandboxTicketHTTP: client}
	work := sandboxTicketWork{site: sites[sandboxTestSiteKey{entry.Scope, entry.ID}], title: "[Sandbox] synthetic",
		run:    rudySandboxRun{Deadline: time.Now().Add(time.Minute)},
		ticket: sandboxTicketRecord{sandboxTicketView: sandboxTicketView{WorkID: "original-run/case-id", TicketID: "TEST-TICKET-42"}}}
	if result := g.sandboxSiteRequest(context.Background(), work, http.MethodDelete); result.status != http.StatusTemporaryRedirect || reached.Load() {
		t.Fatalf("cleanup followed a redirect outside the configured path: %+v", result)
	}
	if result := g.sandboxSiteRequest(context.Background(), work, http.MethodGet); result.status != http.StatusOK || result.id != "" {
		t.Fatalf("lookup accepted a receipt for different work: %+v", result)
	}
}
