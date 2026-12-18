//go:build at41

package integration

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const sdkWorker = "worker-review"
const sdkTarget = "reporting"

type sdkFixture struct {
	renewProvider            func()
	h                        harness
	p                        project
	reviewer, caller, worker api
	token                    string
}
type sdkPin struct {
	BindingID       string
	BindingRevision int64
}
type sdkReviewItem struct {
	ItemID, Name, Status string
	Revision             int64
	sdkPin
}

func newSDKFixture(t *testing.T, extraActions ...string) sdkFixture {
	t.Helper()
	cfg := governanceTestConfig(t)
	cfg.HeartbeatInterval, cfg.LeaseTTL = time.Minute, 3*time.Minute
	setup := bootstrapHarness(t, cfg, workspace)
	p := setup.createProject(t, workspace, "accounting", "default", []string{modelID}, nil)
	setup.stop()
	h := openHarness(t, cfg, "", fixtureResourceHost(p, sdkWorker, "gateway"))
	renewProvider := h.externalProvider(t, workspace, gatewayProviderID, modelID)
	h.createAgent(t, sdkTarget, "gateway", gatewayProviderID, modelID, nil, fixedPrice(priceMinor))
	h.assignAgent(t, p, sdkTarget)
	h.publish(t, p, sdkTarget)
	worker := registerGatewayFixtureNode(t, h, p, sdkWorker)
	body := h.admin.keyBody(t, "registration", p)
	body["grants"] = []object{{"projectId": p.id, "enabled": true, "actions": append([]string{"requestAgent", "invoke", "read"}, extraActions...), "targets": []string{sdkTarget}}}
	key := readJSON[consumerEventKey](t, h.admin.want(t, 201, "POST", workspaceKeys(workspace), body))
	return sdkFixture{renewProvider, h, p, reviewSession(t, cfg, workspace, fixtureResourceHost(p, sdkWorker, "gateway")), h.serviceKey(key.Token), worker, key.Token}
}

type sdkDeclaration struct {
	file, path, hash string
	hello            object
	requirements     map[string]string
}

func (f sdkFixture) register(t *testing.T, required bool, names ...string) sdkDeclaration {
	t.Helper()
	// The names are in canonical order. Changing required creates a new
	// requirement revision even when the published implementation is unchanged.
	agents := []object{}
	for _, name := range names {
		agents = append(agents, object{"name": name, "required": required})
	}
	encode := func(v any) []byte {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	digest := func(v any) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(encode(v))) }
	doc := object{"project": "accounting", "manifestVersion": "1.0", "agents": agents}
	file := t.TempDir() + "/manifest.json"
	if err := os.WriteFile(file, encode(doc), 0600); err != nil {
		t.Fatal(err)
	}
	doc["resources"] = []object{}
	hash := digest(doc)
	doc["manifestHash"] = hash
	requirements := map[string]string{}
	for i, a := range agents {
		requirements[names[i]] = digest(a)
		a["requirementHash"] = requirements[names[i]]
	}
	hello := object{
		"protocolVersion": "1.0",
		"capabilities":    object{"required": []string{"agent_bindings"}, "optional": []string{"incremental_sync"}},
		"projects": []object{{"ref": "accounting", "source": "manifest", "manifestVersion": "1.0",
			"manifestHash": hash, "agents": agents, "resources": []object{}}},
	}
	f.caller.want(t, 200, "POST", "/v1/handshake", hello)
	receipt := readJSON[struct {
		RegistrationID string
		Items          []sdkReviewItem
	}](t, f.caller.want(t, 201, "POST", "/v1/projects/"+f.p.id+"/registrations", doc))
	expect(t, "submitted requirements", len(receipt.Items), len(names))
	return sdkDeclaration{file, projectPath(workspace, f.p.id) + "/registrations/" + receipt.RegistrationID, hash, hello, requirements}
}

func (f sdkFixture) enable(t *testing.T, d sdkDeclaration, names ...string) map[string]sdkPin {
	t.Helper()
	items := func() []sdkReviewItem {
		return readJSON[struct{ Items []sdkReviewItem }](t, f.reviewer.want(t, 200, "GET", d.path, nil)).Items
	}
	batch := func(op string, selections []object) {
		f.reviewer.want(t, 200, "POST", d.path+"/decisions", object{"operationId": op + "-" + names[0], "items": selections})
	}
	ids := map[string]string{}
	var begin, preview []object
	for _, item := range items() {
		if !slices.Contains(names, item.Name) {
			continue
		}
		expect(t, item.Name, item.Status, "pending_review")
		ids[item.ItemID] = item.Name
		begin = append(begin, object{"itemId": item.ItemID, "expectedRevision": item.Revision, "action": "review", "reason": "review declared agent"})
		preview = append(preview, object{"itemId": item.ItemID, "expectedRevision": item.Revision + 1})
	}
	expect(t, "pending items", len(begin), len(names))
	batch("review", begin)
	plans := readJSON[struct {
		PolicyRevision int64
		Candidates     []struct {
			ItemID, CandidateID                 string
			ExpectedRevision, CandidateRevision int64
			Missing                             []string
		}
	}](t, f.reviewer.want(t, 200, "POST", d.path+"/preview", object{"items": preview}))
	var selected []object
	for _, c := range plans.Candidates {
		if len(c.Missing) == 0 {
			selected = append(selected, object{"itemId": c.ItemID, "expectedRevision": c.ExpectedRevision, "candidateId": c.CandidateID, "candidateRevision": c.CandidateRevision})
		}
	}
	expect(t, "eligible candidates", len(selected), len(names))
	trial := readJSON[struct{ TrialID string }](t, f.reviewer.want(t, 202, "POST", d.path+"/test", object{"operationId": "trial-" + names[0], "items": selected, "policyRevision": plans.PolicyRevision}))
	proof := readJSON[struct{ Status, EvidenceID string }](t, f.reviewer.want(t, 200, "GET", d.path+"/trials/"+trial.TrialID, nil))
	if proof.Status != "passed" || proof.EvidenceID == "" {
		t.Fatal("missing passed trial evidence")
	}
	for _, s := range selected {
		s["expectedRevision"] = s["expectedRevision"].(int64) + 1
		s["action"] = "approve_and_enable"
		s["reason"] = "verified composition"
		s["evidenceId"] = proof.EvidenceID
		if ids[s["itemId"].(string)] == "check" {
			s["dispatchPolicy"] = "allow-queue"
		}
	}
	batch("enable", selected)
	pins := map[string]sdkPin{}
	for _, item := range items() {
		if _, ok := ids[item.ItemID]; ok {
			expect(t, item.Name, item.Status, "enabled")
			if item.BindingID == "" || item.BindingRevision < 1 {
				t.Fatal("missing approved pin")
			}
			pins[item.Name] = item.sdkPin
		}
	}
	expect(t, "enabled items", len(pins), len(names))
	return pins
}

func TestSDKAvailabilityReview(t *testing.T) {
	f := newSDKFixture(t)
	v1 := f.register(t, true, "audit", "check", "read", "write")
	pins := f.enable(t, v1, "audit", "check", "read")
	verify := func(d sdkDeclaration, expected map[string]sdkPin) {
		t.Helper()
		result := readJSON[struct {
			Projects []struct {
				Agents []struct {
					Name, Registration string
					sdkPin
				}
			}
		}](t, f.caller.want(t, 200, "POST", "/v1/handshake", d.hello))
		expect(t, "projects", len(result.Projects), 1)
		expect(t, "agents", len(result.Projects[0].Agents), len(d.requirements))
		seen := map[string]bool{}
		for _, a := range result.Projects[0].Agents {
			if d.requirements[a.Name] == "" || seen[a.Name] {
				t.Fatal("unknown or duplicate requirement")
			}
			seen[a.Name] = true
			expect(t, a.Name, a.sdkPin, expected[a.Name])
			if a.BindingID == "" {
				expect(t, a.Name, a.Registration, "pending_review")
			}
		}
	}
	verify(v1, pins)
	pins["write"] = f.enable(t, v1, "write")["write"]
	v2 := f.register(t, false, "read")
	verify(v2, nil)
	verify(v1, pins)
	// A caller cannot carry v1 approval over to the pending requirement.
	send := func(d sdkDeclaration, pin sdkPin, message string, status int) {
		t.Helper()
		body := object{"name": "read", "manifestHash": d.hash, "bindingId": pin.BindingID,
			"bindingRevision": pin.BindingRevision, "messageId": message, "input": object{"note_id": "welcome"}}
		result := f.caller.want(t, status, "POST", "/v1/projects/"+f.p.id+"/messages:send", body)
		if status == 200 {
			task := readJSON[struct{ TaskID string }](t, result)
			work := claimFixtureTask(t, f.worker, sdkWorker, task.TaskID)
			expect(t, "assigned agent", work.AgentID, sdkTarget)
			finishFixtureTask(t, f.worker, sdkWorker, work, "succeeded")
		}
	}
	send(v2, pins["read"], "pending", 409)
	newer := f.enable(t, v2, "read")
	if newer["read"] == pins["read"] {
		t.Fatal("requirement change reused old binding version")
	}
	verify(v1, pins)
	verify(v2, newer)
	send(v1, newer["read"], "mismatch", 409)
	send(v1, pins["read"], "first", 200)
	send(v2, newer["read"], "second", 200)
}

// Each process gets its own TLS listener. Only heartbeat transport can
// fail here. All business requests go through the unmodified Gateway.
type sdkProbe struct {
	command                             func(string, string) string
	down                                atomic.Bool
	hello, snapshots, sends, unexpected atomic.Int32
	manifest                            string
}

func (f sdkFixture) start(t *testing.T, lang string, d sdkDeclaration) *sdkProbe {
	t.Helper()
	dir := os.Getenv("AT41_BUILD")
	if dir == "" {
		t.Fatal("run integration/sdk_availability/run.sh")
	}
	p := &sdkProbe{manifest: d.hash}
	root := "/v1/projects/" + f.p.id
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/handshake":
			p.hello.Add(1)
			if d.hello == nil { // Consumer export
				body, err := io.ReadAll(r.Body)
				r.Body = io.NopCloser(bytes.NewReader(body))
				var hello struct {
					Projects []struct {
						ManifestHash string
						Resources    []json.RawMessage
					}
				}
				if err != nil || json.Unmarshal(body, &hello) != nil || len(hello.Projects) != 1 ||
					hello.Projects[0].ManifestHash != d.hash || len(hello.Projects[0].Resources) != 0 ||
					bytes.Contains(body, []byte(`"content"`)) {
					t.Error("expected exported manifest index without resource bodies")
				}
			}
		case "POST " + root + "/availability/query":
			body, err := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(body))
			var query struct {
				ManifestHash      string
				IncludeDiscovered bool
				Agents            []struct{ Name, RequirementHash string }
			}
			if err != nil || json.Unmarshal(body, &query) != nil {
				t.Error("invalid snapshot request")
			}
			got := map[string]string{}
			for _, a := range query.Agents {
				got[a.Name] = a.RequirementHash
			}
			if query.ManifestHash != d.hash || query.IncludeDiscovered || len(query.Agents) != len(got) || !maps.Equal(got, d.requirements) {
				t.Error("heartbeat must query the complete declared set without discovery")
			}
			p.snapshots.Add(1)
			if p.down.Load() {
				panic(http.ErrAbortHandler)
			}
		case "POST " + root + "/messages:send":
			p.sends.Add(1)
		default:
			p.unexpected.Add(1)
		}
		f.h.public.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	tmp := t.TempDir()
	cert := tmp + "/gateway.pem"
	if err := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{dir + "/probe"}
	switch lang {
	case "java":
		cp, err := os.ReadFile(dir + "/cp")
		if err != nil {
			t.Fatal(err)
		}
		store := tmp + "/truststore"
		if err := exec.CommandContext(t.Context(), "keytool", "-importcert", "-noprompt", "-file", cert, "-keystore", store, "-storepass", "changeit").Run(); err != nil {
			t.Fatal("import fixture CA:", err)
		}
		args = []string{"java", "-Djavax.net.ssl.trustStore=" + store, "-Djavax.net.ssl.trustStorePassword=changeit", "-cp", dir + "/sdks/java/target/classes:" + strings.TrimSpace(string(cp)), "Probe"}
	case "node":
		args = []string{"node", dir + "/sdks/node/probe.mjs"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, args[0], append(args[1:], server.URL, d.file)...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "SSL_CERT_FILE=" + cert, "NODE_EXTRA_CA_CERTS=" + cert}
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		in.Close()
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	})
	fmt.Fprintln(in, f.token)
	scan := bufio.NewScanner(out)
	n := 0
	p.command = func(op, name string) string {
		t.Helper()
		n++
		fmt.Fprintf(in, "%s %s msg-%s-%d\n", op, name, d.hash[7:15], n)
		if !scan.Scan() {
			t.Fatalf("SDK stopped during %s %s", op, name)
		}
		return scan.Text()
	}
	return p
}

func (p *sdkProbe) wait(t *testing.T, op, name, want string) {
	t.Helper()
	for end := time.Now().Add(18 * time.Second); ; {
		var got string
		if op == "bound" {
			// Runtime keys do not see registration state. Compare the other fields.
			got = p.command("status", name)
			if i := strings.LastIndexByte(got, ' '); i >= 0 {
				got = got[:i]
			}
		} else {
			got = p.command(op, name)
		}
		if got == want {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("%s %s = %q, want %q (handshakes=%d snapshots=%d)", op, name, got, want, p.hello.Load(), p.snapshots.Load())
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (p *sdkProbe) online(t *testing.T, name string, pin sdkPin, ready bool) {
	t.Helper()
	p.wait(t, "status", name, fmt.Sprintf("CONNECTED true online true %t %s@%d enabled", ready, pin.BindingID, pin.BindingRevision))
}

func (p *sdkProbe) pending(t *testing.T, name string) {
	t.Helper()
	p.wait(t, "status", name, "CONNECTED false unknown false false @0 pending_review")
	before := p.sends.Load()
	expect(t, "pending SDK rejection", p.command("send", name), "blocked")
	expect(t, "pending HTTP calls", p.sends.Load()-before, 0)
}

func TestSDKAvailability(t *testing.T) {
	for _, lang := range []string{"go", "java", "node"} {
		t.Run(lang, func(t *testing.T) { runSDKAvailability(t, lang) })
	}
}

func runSDKAvailability(t *testing.T, lang string) {
	f := newSDKFixture(t)
	db, err := sql.Open("postgres", f.h.cfg.DatabaseURL)
	if err != nil {
		t.Fatal("open fixture database")
	}
	defer db.Close()
	renew := func() {
		t.Helper()
		f.renewProvider()
		f.worker.want(t, 200, "POST", "/v1/nodes/"+sdkWorker+"/register", gatewayFixtureRegistration())
	}
	send := func(p *sdkProbe, name string, pin sdkPin) string {
		t.Helper()
		return f.sendPinned(t, db, p, name, pin)
	}
	finish := func(id string) { t.Helper(); f.finish(t, id) }

	// AC03: no refresh command or restart between review and activation.
	v1 := f.register(t, true, "audit", "check", "read", "write")
	pins := f.enable(t, v1, "audit", "check", "read")
	renew()
	one := f.start(t, lang, v1)
	for _, name := range []string{"audit", "check", "read"} {
		one.online(t, name, pins[name], true)
	}
	one.pending(t, "write")
	pins["write"] = f.enable(t, v1, "write")["write"]
	one.online(t, "write", pins["write"], true)
	finish(send(one, "write", pins["write"]))

	// AC08: keep the only slot occupied across a heartbeat. Both reviewed
	// policies permit queueing while the worker is online.
	renew()
	busy := claimFixtureTask(t, f.worker, sdkWorker, send(one, "audit", pins["audit"]))
	one.online(t, "audit", pins["audit"], false)
	one.online(t, "check", pins["check"], false)
	queued := send(one, "check", pins["check"])
	finishFixtureTask(t, f.worker, sdkWorker, busy, "succeeded")
	finish(queued)
	renew()
	one.online(t, "audit", pins["audit"], true)
	one.online(t, "check", pins["check"], true)

	// AC06: the two processes share a credential but not their Manifest.
	v2 := f.register(t, false, "read")
	renew()
	two := f.start(t, lang, v2)
	two.pending(t, "read")
	finish(send(one, "read", pins["read"]))
	next := f.enable(t, v2, "read")["read"]
	if next == pins["read"] {
		t.Fatal("expected a new binding version")
	}
	two.online(t, "read", next, true)
	one.online(t, "read", pins["read"], true)

	// AC09: break only the next heartbeat window and let the scheduler recover.
	renew()
	one.down.Store(true)
	one.wait(t, "status", "read", fmt.Sprintf("DEGRADED true online true true %s@%d enabled", pins["read"].BindingID, pins["read"].BindingRevision))
	one.down.Store(false)
	one.online(t, "read", pins["read"], true)
	one.wait(t, "recovered", "read", "true")
	expect(t, "no replay after reconnect", one.sends.Load(), 4)

	two.online(t, "read", next, true)
	finish(send(two, "read", next))
	finish(send(one, "read", pins["read"]))
	for _, p := range []*sdkProbe{one, two} {
		expect(t, "one handshake per instance", p.hello.Load(), 1)
		expect(t, "no registration or other calls", p.unexpected.Load(), 0)
		if p.snapshots.Load() == 0 {
			t.Fatal("no heartbeat")
		}
	}
	expect(t, "v1 sends", one.sends.Load(), 5)
	expect(t, "v2 sends", two.sends.Load(), 1)
}

func (f sdkFixture) sendPinned(t *testing.T, db *sql.DB, p *sdkProbe, name string, pin sdkPin) string {
	t.Helper()
	before := p.sends.Load()
	result := p.command("send", name)
	expect(t, "native send count", p.sends.Load()-before, 1)
	id, ok := strings.CutPrefix(result, "task ")
	if !ok || id == "" {
		t.Fatalf("%s send = %q", name, result)
	}
	var got sdkPin
	var hash string
	if err := db.QueryRow("SELECT binding_id,binding_revision,manifest_hash FROM gateway_task_binding_pins WHERE project_id=$1 AND task_id=$2", f.p.id, id).Scan(&got.BindingID, &got.BindingRevision, &hash); err != nil {
		t.Fatal("missing task pin", err)
	}
	expect(t, "executed binding", got, pin)
	expect(t, "executed manifest", hash, p.manifest)
	return id
}

func (f sdkFixture) finish(t *testing.T, id string) {
	t.Helper()
	work := claimFixtureTask(t, f.worker, sdkWorker, id)
	expect(t, "assigned agent", work.AgentID, sdkTarget)
	finishFixtureTask(t, f.worker, sdkWorker, work, "succeeded")
}

func (f sdkFixture) export(t *testing.T, client string, pins map[string]sdkPin) sdkDeclaration {
	t.Helper()
	var bindings []object
	for _, name := range slices.Sorted(maps.Keys(pins)) {
		pin := pins[name]
		bindings = append(bindings, object{"bindingId": pin.BindingID, "bindingRevision": pin.BindingRevision})
	}
	path := projectPath(workspace, f.p.id) + "/access-clients/" + client + "/export"
	data := f.reviewer.want(t, 200, "POST", path, object{"operationId": "export", "bindings": bindings})
	doc := readJSON[object](t, data)
	expect(t, "export client", doc["accessClient"], any(client))
	if bytes.Contains(data.body, []byte(`"content"`)) || bytes.Contains(data.body, []byte(f.token)) {
		t.Fatal("unexpected body or credential in consumer export")
	}
	file := t.TempDir() + "/consumer.json"
	if err := os.WriteFile(file, data.body, 0600); err != nil {
		t.Fatal(err)
	}
	// The fixture contains only sorted, resource-free declarations. Compute the
	// normalized index independently without changing the file read by the SDK.
	digest := func(v any) string {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("sha256:%x", sha256.Sum256(b))
	}
	delete(doc, "accessClient")
	doc["resources"] = []object{}
	requirements := map[string]string{}
	agents := doc["agents"].([]any)
	expect(t, "exported agents", len(agents), len(pins))
	for _, raw := range agents {
		a := raw.(object)
		name := a["name"].(string)
		expect(t, "exported binding", a["bindingId"], any(pins[name].BindingID))
		expect(t, "exported revision", a["bindingRevision"], any(float64(pins[name].BindingRevision)))
		a["required"] = true
		requirements[name] = digest(a)
	}
	// cr-json-1 sorts the encoded objects, whose first key here is bindingId.
	slices.SortFunc(agents, func(a, b any) int {
		return strings.Compare(a.(object)["bindingId"].(string), b.(object)["bindingId"].(string))
	})
	return sdkDeclaration{file: file, hash: digest(doc), requirements: requirements}
}

func TestSDKAvailabilityExport(t *testing.T) {
	for _, lang := range []string{"go", "java", "node"} {
		t.Run(lang, func(t *testing.T) {
			f := newSDKFixture(t)
			d := f.register(t, true, "audit", "read")
			pins := f.enable(t, d, "audit", "read")
			if pins["audit"].BindingID == pins["read"].BindingID {
				t.Fatal("expected distinct bindings")
			}
			client := readJSON[struct{ AccessClient string }](t, f.reviewer.want(t, 200, "GET", d.path, nil)).AccessClient
			exported := f.export(t, client, pins)
			runtime := func(name, accessClient string) sdkFixture {
				t.Helper()
				body := f.h.admin.keyBody(t, name, f.p)
				if accessClient != "" {
					body["accessClient"] = accessClient
				}
				body["grants"] = []object{{"projectId": f.p.id, "enabled": true, "actions": []string{"invoke", "read"}, "targets": []string{sdkTarget}}}
				key := readJSON[consumerEventKey](t, f.h.admin.want(t, 201, "POST", workspaceKeys(workspace), body))
				instance := f
				instance.token = key.Token
				instance.caller = f.h.serviceKey(key.Token)
				return instance
			}
			db, err := sql.Open("postgres", f.h.cfg.DatabaseURL)
			if err != nil {
				t.Fatal("open fixture database")
			}
			defer db.Close()
			tasks := func() int {
				t.Helper()
				var n int
				if err := db.QueryRow("SELECT count(*) FROM gateway_tasks WHERE project_id=$1", f.p.id).Scan(&n); err != nil {
					t.Fatal(err)
				}
				return n
			}
			t.Run("verify-only", func(t *testing.T) {
				owner := runtime("runtime", client)
				p := owner.start(t, lang, exported)
				// A key without requestAgent is not entitled to registration state.
				for _, name := range []string{"read", "audit"} {
					pin := pins[name]
					p.wait(t, "bound", name, fmt.Sprintf("CONNECTED true online true true %s@%d", pin.BindingID, pin.BindingRevision))
				}
				expect(t, "owner handshake", p.hello.Load(), 1)
				expect(t, "owner registration or other calls", p.unexpected.Load(), 0)
				f.finish(t, f.sendPinned(t, db, p, "read", pins["read"]))
				f.finish(t, f.sendPinned(t, db, p, "audit", pins["audit"]))
				expect(t, "native requests", p.sends.Load(), 2)
			})
			t.Run("cross-client", func(t *testing.T) {
				before := tasks()
				peer := runtime("peer", "")
				other := peer.start(t, lang, exported)
				other.wait(t, "reason", "read", "access_client_mismatch")
				expect(t, "foreign SDK send", other.command("send", "read"), "blocked")
				expect(t, "foreign handshake", other.hello.Load(), 1)
				expect(t, "foreign sends", other.sends.Load(), 0)
				expect(t, "foreign registration or other calls", other.unexpected.Load(), 0)
				// Bypass the SDK guard to verify independent Gateway enforcement.
				pin := pins["read"]
				peer.caller.want(t, 404, "POST", "/v1/projects/"+f.p.id+"/messages:send", object{
					"name": "read", "bindingId": pin.BindingID, "bindingRevision": pin.BindingRevision,
					"manifestHash": exported.hash, "messageId": "foreign", "input": object{"note_id": "welcome"}})
				expect(t, "foreign tasks", tasks()-before, 0)
			})
			// AC18 uses the registered declaration so export failures cannot mask it.
			t.Run("context", func(t *testing.T) {
				p := f.start(t, lang, d)
				p.online(t, "read", pins["read"], true)
				p.online(t, "audit", pins["audit"], true)
				f.finish(t, f.sendPinned(t, db, p, "audit", pins["audit"]))
				id := f.sendPinned(t, db, p, "read", pins["read"])
				f.finish(t, id)
				var contextID string
				if err := db.QueryRow("SELECT a2a_context_id FROM gateway_tasks WHERE project_id=$1 AND id=$2", f.p.id, id).Scan(&contextID); err != nil || contextID == "" {
					t.Fatal("missing read task context")
				}
				before := tasks()
				result := p.command("follow", "audit")
				if lang == "node" {
					// Node remembers the original pin and rejects before transport.
					expect(t, "incompatible context", result, "local version_mismatch")
					expect(t, "native requests", p.sends.Load(), 2)
					pin := pins["audit"]
					f.caller.want(t, 409, "POST", "/v1/projects/"+f.p.id+"/messages:send", object{
						"name": "audit", "bindingId": pin.BindingID, "bindingRevision": pin.BindingRevision,
						"manifestHash": d.hash, "messageId": "new-audit", "contextId": contextID, "input": object{"note_id": "welcome"}})
				} else {
					expect(t, "incompatible context", result, "HTTP 409 revision_conflict")
					expect(t, "native requests", p.sends.Load(), 3)
				}
				expect(t, "rejected context tasks", tasks()-before, 0)
				expect(t, "registration or other calls", p.unexpected.Load(), 0)
			})
		})
	}
}

// The requirement and its publication deliberately have different names.
func TestSDKRequirementTask(t *testing.T) {
	f := newSDKFixture(t, "cancel")
	d := f.register(t, true, "writer")
	pin := f.enable(t, d, "writer")["writer"]
	root := spRoot(f.p)
	msg := object{"name": "writer", "manifestHash": d.hash, "bindingId": pin.BindingID, "bindingRevision": pin.BindingRevision, "messageId": "stream", "input": object{"note_id": "welcome"}}
	req := sp4HistoryRequest(t, f.caller, root+"/messages:stream", msg)
	resp, err := f.caller.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	expect(t, "stream", resp.StatusCode, 200)
	type snapshot struct {
		TaskID, Status string
		Output         struct{ Summary string }
	}
	scanner := bufio.NewScanner(resp.Body)
	next := func() snapshot {
		t.Helper()
		for scanner.Scan() {
			if data, ok := bytes.CutPrefix(scanner.Bytes(), []byte("data: ")); ok {
				var event snapshot
				if err := json.Unmarshal(data, &event); err != nil {
					t.Fatal(err)
				}
				return event
			}
		}
		t.Fatalf("missing stream event: %v", scanner.Err())
		return snapshot{}
	}
	id := next().TaskID
	work := claimFixtureTask(t, f.worker, sdkWorker, id)
	check := func(id, method, status string) snapshot {
		t.Helper()
		path := root + "/requirements/writer/tasks/" + id
		var body any
		if method == "POST" {
			path += ":cancel"
			body = object{}
		}
		got := readJSON[snapshot](t, f.caller.want(t, 200, method, path, body))
		expect(t, "same task", got.TaskID, id)
		expect(t, "task status", got.Status, status)
		return got
	}
	check(id, "GET", "working")
	check(id, "POST", "cancelling")
	check(id, "POST", "cancelling")
	finishFixtureTask(t, f.worker, sdkWorker, work, "cancelled")
	for {
		event := next()
		expect(t, "stream task", event.TaskID, id)
		if event.Status == "canceled" {
			break
		}
	}
	check(id, "GET", "canceled")
	check(id, "POST", "canceled")
	check(id, "GET", "canceled")
	db, err := sql.Open("postgres", f.h.cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	counts := func() spExecutionCounts { return executionCounts(t, db, f.p) }
	expect(t, "cancelled execution", counts(), spExecutionCounts{Tasks: 1, Dispatches: 1})
	msg["messageId"] = "completed"
	done := readJSON[snapshot](t, f.caller.want(t, 200, "POST", root+"/messages:send", msg)).TaskID
	f.finish(t, done)
	before := counts()
	expect(t, "charged once", before.Receipts, 1)
	expect(t, "authorized output", check(done, "GET", "completed").Output.Summary, "fixture result")
	check(done, "POST", "completed")
	expect(t, "unchanged accounting", counts(), before)
}
