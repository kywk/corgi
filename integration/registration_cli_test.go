package integration

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"
)

// AC17 runs the built CLI so process exit codes and both output streams
// are checked against the real Gateway, including the SDK's TLS validation.
func TestRegistrationCLI(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "corgi")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", bin, "../cmd/corgi")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v: %s", err, out)
	}

	cfg := governanceTestConfig(t)
	h := openHarness(t, cfg, "")
	const ws, client = "cli-registration", "ac_accounting"
	h.createWorkspace(t, ws)
	p := h.createProject(t, ws, "accounting", "pool", []string{"model"}, nil)
	grant := func(actions, targets []string) []object {
		return []object{{"projectId": p.id, "enabled": true, "actions": actions, "targets": targets, "createSubproject": false}}
	}
	targets := []string{"invoice-reader", "invoice-writer"}
	h.admin.want(t, 200, "PUT", "/v1/admin/workspaces/"+ws+"/access-clients/"+client, object{
		"name": "Accounting", "enabled": true, "revision": h.admin.revision(t, ws),
		"grants": grant([]string{"requestAgent", "registerSkill", "invoke", "read"}, targets),
	})
	issue := func(name, owner string, grants []object) string {
		t.Helper()
		body := h.admin.keyBody(t, name, p)
		body["grants"] = grants
		if owner != "" {
			body["accessClient"] = owner
		}
		key := readJSON[consumerEventKey](t, h.admin.want(t, 201, "POST", workspaceKeys(ws), body))
		if key.Token == "" {
			t.Fatal("missing fixture credential")
		}
		return key.Token
	}
	submit := grant([]string{"requestAgent", "registerSkill"}, []string{})
	ci := issue("ci", client, submit)
	service := issue("service", client, grant([]string{"invoke", "read"}, targets))
	other := issue("other", "", submit)

	// Counting POSTs also catches denied or deduplicated writes invisible in row counts.
	var posts atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/registrations") {
			posts.Add(1)
		}
		h.public.Config.Handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	cert := filepath.Join(dir, "gateway.pem")
	if err := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("postgres", cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	checkWrites := func(wantPosts int32, id string) {
		t.Helper()
		var total, owned, items int
		err := db.QueryRow(`SELECT count(*), count(*) FILTER (WHERE project_id=$2 AND access_client_id=$3 AND id=$4),
			(SELECT count(*) FROM gateway_registration_items WHERE workspace_id=$1)
			FROM gateway_registrations WHERE workspace_id=$1`, ws, p.id, client, id).Scan(&total, &owned, &items)
		want := 0
		if id != "" {
			want = 1
		}
		if err != nil || posts.Load() != wantPosts || total != want || owned != want || items != 9*want {
			t.Fatalf("registration POSTs=%d total=%d owned=%d items=%d query error=%v", posts.Load(), total, owned, items, err != nil)
		}
	}

	const first = "testdata/consumer-registration/first.yaml"
	const agents = "../cmd/corgi/corgi.yaml"
	data, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	pinned := filepath.Join(dir, "pinned.yaml")
	if err := os.WriteFile(pinned, append(data, []byte("\naccessClient: "+client+"\n")...), 0600); err != nil {
		t.Fatal(err)
	}
	sensitive := []string{ci, service, other, dir, server.URL}
	_, fixture := registrationFixture(t)
	for _, raw := range fixture["resources"].([]any) {
		sensitive = append(sensitive, raw.(object)["content"].(string))
	}
	type report struct {
		Command, Code, RegistrationID string
		OK                            *bool
		Items                         []struct{ Name, Kind, Status string }
	}
	run := func(key, file, action string, exit int, code string, flags ...string) report {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), bin, append([]string{"manifest", action, "--file", file, "--json"}, flags...)...)
		cmd.Env = []string{
			// Honor SSL_CERT_FILE on macOS even with the module's Go 1.26 defaults.
			"GODEBUG=x509sslcertoverrideplatform=1", "SSL_CERT_FILE=" + cert,
			"CORGI_ENDPOINT=" + server.URL, "CORGI_API_KEY=" + key,
		}
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		for _, secret := range append(sensitive, file) {
			if strings.Contains(stdout.String(), secret) || strings.Contains(stderr.String(), secret) {
				t.Fatalf("%s leaked sensitive output", action)
			}
		}
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != exit {
			t.Fatalf("%s: %v, want exit %d", action, err, exit)
		}
		var r report
		if !utf8.Valid(stdout.Bytes()) || bytes.Count(stdout.Bytes(), []byte("\n")) != 1 || !bytes.HasSuffix(stdout.Bytes(), []byte("\n")) ||
			json.Unmarshal(stdout.Bytes(), &r) != nil || r.Command != "manifest "+action || r.OK == nil || *r.OK != (exit == 0) || r.Code != code || r.Items == nil {
			t.Fatalf("%s: invalid JSON report, expected %s", action, code)
		}
		if (r.RegistrationID != "") != (code == "submitted") || (exit == 0) != (stderr.Len() == 0) {
			t.Fatalf("%s: unexpected receipt or diagnostics", action)
		}
		return r
	}
	checkItems := func(r report, skill, agent string) {
		t.Helper()
		names := []string{"erp.read", "erp.check", "erp.total", "erp.tax", "erp.explain", "invoice-reader", "invoice-reviewer", "invoice-writer"}
		if r.RegistrationID != "" {
			names = append([]string{"erp"}, names...)
		}
		if len(r.Items) != len(names) {
			t.Fatalf("%s: got %d items, want %d", r.Command, len(r.Items), len(names))
		}
		for i, name := range names {
			kind, status := "skill", skill
			if name == "erp" {
				kind = "namespace"
			} else if strings.HasPrefix(name, "invoice-") {
				kind, status = "agent", agent
			}
			if x := r.Items[i]; x.Name != name || x.Kind != kind || x.Status != status {
				t.Fatalf("%s: expected %s %s %s at index %d", r.Command, kind, name, status, i)
			}
		}
	}

	checkItems(run(ci, first, "validate", 0, "valid"), "valid", "valid")
	checkItems(run(ci, first, "plan", 0, "planned"), "missing", "missing")
	checkItems(run(ci, first, "status", 4, "missing", "--verify-only"), "missing", "missing")
	checkWrites(0, "")
	receipt := run(ci, first, "register", 0, "submitted")
	checkItems(receipt, "pending_review", "pending_review")
	checkWrites(1, receipt.RegistrationID)
	if run(ci, first, "register", 0, "submitted").RegistrationID != receipt.RegistrationID {
		t.Fatal("repeat submission changed receipt")
	}
	checkItems(run(ci, first, "status", 4, "pending_review"), "present", "pending_review")
	checkWrites(2, receipt.RegistrationID)
	sensitive = append(sensitive, receipt.RegistrationID)

	checkItems(run(service, pinned, "status", 3, "permission_denied", "--verify-only"), "permission_denied", "missing")
	run(service, agents, "status", 4, "missing", "--verify-only")
	run(service, agents, "register", 2, "usage", "--verify-only")
	run(service, agents, "register", 3, "permission_denied")
	checkWrites(2, receipt.RegistrationID)

	checkItems(run(other, first, "plan", 0, "planned"), "missing", "missing")
	if len(run(other, pinned, "register", 3, "access_client_mismatch").Items) != 0 {
		t.Fatal("client mismatch disclosed items")
	}
	checkWrites(2, receipt.RegistrationID)
}
