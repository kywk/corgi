package integration

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestSubprojectLiveSDK(t *testing.T) {
	if os.Getenv("CORGI_TEST_LIVE_SDK") != "1" {
		t.Skip("set CORGI_TEST_LIVE_SDK=1 to run the subproject examples")
	}
	t.Run("SP1", testSubprojectReplay)
	for _, lang := range []string{"go", "java", "node"} {
		t.Run("SP2/"+lang, func(t *testing.T) { testSubprojectExecution(t, lang) })
	}
}

func subprojectExample(ctx context.Context, lang, endpoint, token, external, live string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "bash", "examples/subproject/"+lang+"/run.sh")
	cmd.Dir = ".."
	// The SP3 controller adds its own credentials explicitly. Never inherit
	// another scenario or the operator's management access in an SDK process.
	env := slices.DeleteFunc(os.Environ(), func(s string) bool { return strings.HasPrefix(s, "CORGI_SP7_") })
	cmd.Env = append(env, "GATEWAY_TEST_DATABASE_URL=", "FLYWAY_PASSWORD=",
		"CORGI_ADMIN_ENDPOINT=", "CORGI_ADMIN_TOKEN=", "CORGI_WORKSPACE=",
		"CORGI_SP3_LIVE=", "CORGI_SP4_LIVE=", "CORGI_SP5_LIVE=",
		"CORGI_ENDPOINT="+endpoint, "CORGI_API_KEY="+token, "CORGI_PARENT=testing",
		"CORGI_EXTERNAL_ID="+external, "CORGI_SP2_LIVE="+live)
	return cmd
}

// Each language must find the child created by the first.
func testSubprojectReplay(t *testing.T) {
	cfg := governanceTestConfig(t)
	h := bootstrapHarness(t, cfg, workspace)
	defer h.stop()
	const slug = "testing"
	p := h.createProject(t, workspace, slug, "default", []string{modelID}, nil)
	key := h.admin.issueKey(t, "sdk-subproject", p)
	path := projectPath(workspace, p.id)
	login, closeDirectory := reviewDirectory(t, cfg, workspace)
	defer closeDirectory()
	login("reviewer").want(t, 200, "PATCH", path+"/subproject-policy", object{"revision": 1, "accessClient": key.Key.AccessClient, "createSubproject": true})
	caller := h.admin
	caller.token = key.Token
	var id string
	for _, lang := range []string{"go", "java", "node"} {
		t.Run(lang, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			cmd := subprojectExample(ctx, lang, caller.base, key.Token, "WS-001", "0")
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%v: %s", err, bytes.ReplaceAll(out, []byte(key.Token), []byte("[redacted]")))
			}
			if bytes.Contains(out, []byte(key.Token)) {
				t.Fatal("example printed the credential")
			}
			page := readJSON[struct {
				Subprojects []struct{ ID, ExternalProjectID, ParentProjectID, Status string }
			}](t, caller.want(t, 200, "GET", "/v1/projects/"+p.id+"/subprojects", nil))
			if len(page.Subprojects) != 1 {
				t.Fatalf("expected one child, got %d", len(page.Subprojects))
			}
			c := page.Subprojects[0]
			if id == "" {
				id = c.ID
			}
			if !strings.HasPrefix(id, "prj_") || c.ID != id || !bytes.Contains(out, []byte(id)) || c.ExternalProjectID != "WS-001" || c.ParentProjectID != p.id || c.Status != "PENDING_CONFIGURATION" {
				t.Fatalf("inconsistent example result: %+v", c)
			}
		})
	}
}

// Keep the example alive between checkpoints so process exit cannot mask
// a leaked subscription. Drain both streams and check for credential leaks.
func startSPExample(t *testing.T, lang, endpoint, token, external, phase string) (send func(string), next func(string, int) []string, exited <-chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	t.Cleanup(cancel)
	cmd := subprojectExample(ctx, lang, endpoint, token, external, "0")
	cmd.Env = append(cmd.Env, "CORGI_"+phase+"_LIVE=1")
	cmd.WaitDelay = 2 * time.Second
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, writer := io.Pipe()
	var diagnostics bytes.Buffer
	cmd.Stdout, cmd.Stderr = writer, &diagnostics
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	var exitErr error
	go func() {
		exitErr = cmd.Wait()
		writer.Close()
		close(done)
	}()
	t.Cleanup(func() {
		in.Close()
		out.Close()
		cancel()
		<-done
		if bytes.Contains(diagnostics.Bytes(), []byte(token)) {
			t.Error("example printed the credential on stderr")
		} else if exitErr != nil {
			t.Errorf("example exit %v: %s", exitErr, diagnostics.String())
		}
	})
	send = func(line string) {
		t.Helper()
		if _, err := fmt.Fprintln(in, line); err != nil {
			t.Fatalf("sending %s: %v", line, err)
		}
	}
	scan := bufio.NewScanner(out)
	next = func(event string, n int) []string {
		t.Helper()
		for scan.Scan() {
			if bytes.Contains(scan.Bytes(), []byte(token)) {
				t.Fatal("example printed the credential on stdout")
			}
			fields := strings.Fields(scan.Text())
			if len(fields) == 0 || !strings.HasPrefix(fields[0], phase+"_") {
				continue
			}
			if fields[0] != event || len(fields) != n+1 {
				t.Fatalf("invalid example output, expected %s with %d IDs", event, n)
			}
			return fields[1:]
		}
		if err := scan.Err(); err != nil {
			t.Fatal(err)
		}
		if event != "" {
			t.Fatalf("example stopped before %s", event)
		}
		return nil
	}

	return send, next, done
}

func testSubprojectExecution(t *testing.T, lang string) {
	f := newSPExecutionFixture(t)
	proxy := f.h.proxy
	external := "WS-" + lang
	send, next, done := startSPExample(t, lang, proxy.base, f.token, external, "SP2")
	ids := next("SP2_CREATED", 2)
	children := [2]project{f.child(ids[0]), f.child(ids[1])}
	wantExternal := [2]string{external, external + "-B"}
	f.renew(t)
	var pins [2]availabilityAgent
	for i, p := range children {
		if !strings.HasPrefix(p.id, "prj_") {
			t.Fatal("invalid child ID")
		}
		detail := readJSON[object](t, f.caller.want(t, 200, "GET", spDetail(p), nil))
		spCheckFields(t, detail, object{
			"id": p.id, "parentProjectId": f.parent.id, "externalProjectId": wantExternal[i],
			"status": "PENDING_CONFIGURATION", "total": float64(2), "configured": float64(0), "available": float64(0),
		})
		f.checkCounts(t, p, spExecutionCounts{})
		f.enable(t, p, "writer")
		agents := f.state(t, p, "PARTIALLY_AVAILABLE", 1, 1, "writer", "reviewer")
		pins[i] = agents["writer"]
		if !pins[i].Available || pins[i].BindingID == "" || agents["reviewer"].Available || agents["reviewer"].Reason != "agent_not_configured" {
			t.Fatalf("unexpected child availability: %+v", agents)
		}
	}
	if pins[0].BindingID == pins[1].BindingID {
		t.Fatal("children share a binding")
	}
	for _, p := range children {
		expect(t, "heartbeats before open", proxy.count(spRoot(p)+"/availability", 0), 0)
	}
	send("ENABLED")
	tasks := next("SP2_SENT", 2)
	for i, p := range children {
		f.checkCounts(t, p, spExecutionCounts{Tasks: 1, Dispatches: 1})
		f.verifyTask(t, p, pins[i], tasks[i], gatewayProviderID)
		f.finish(t, p, tasks[i])
		assertTaskCharge(t, f.h.admin, tasks[i], 1, priceMinor, priceCurrency)
	}

	// Ignore any refresh triggered by opening or invoking. Require a fresh
	// successful background exchange for each child while stdin is idle.
	beats := func(p project) int {
		path := spRoot(p) + "/availability"
		return proxy.count(path, 200) + proxy.count(path, 304)
	}
	before := [2]int{beats(children[0]), beats(children[1])}
	eventually(t, "both SDK child heartbeats", func() bool {
		return beats(children[0]) > before[0] && beats(children[1]) > before[1]
	})
	send("CLOSE")
	next("SP2_CLOSED", 0)
	requests := func(p project) int { return proxy.count(spRoot(p)+"/availability", 0) }
	closed := [2]int{requests(children[0]), requests(children[1])}
	select {
	case <-done:
		t.Fatal("example exited before EXIT")
	case <-time.After(12 * time.Second): // standard 10s interval plus 10% jitter and scheduling margin
	}
	send("EXIT")
	next("", 0)
	<-done
	for i, p := range children {
		expect(t, "requests after close", requests(p), closed[i])
		expect(t, "send attempts", proxy.count(spRoot(p)+"/messages:send", 0), 1)
		f.checkCounts(t, p, spExecutionCounts{Tasks: 1, Dispatches: 1, Receipts: 1})
		t.Logf("%s successful heartbeats since send=%d, after close=0", p.id, beats(p)-before[i])
	}
}
