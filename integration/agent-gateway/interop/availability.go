// Package interop drives the PA41 SDK probes from Gateway integration tests.
package interop

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

type Config struct {
	Endpoint, APIKey, ProjectA, ProjectB, X, Y string
	// Stale requires the harness to withhold updated snapshots until the first 403.
	Stale bool
}

// Run builds one SDK probe and invokes setEnabled twice for A/X.
// The callback must commit each change before returning.
func Run(t testing.TB, lang string, c Config, setEnabled func(bool)) {
	t.Helper()
	u, err := url.Parse(c.Endpoint)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		t.Fatal("invalid PA41 endpoint")
	}
	local := u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback()
	if u.Scheme != "https" && !(u.Scheme == "http" && local) {
		t.Fatal("PA41 requires HTTPS outside loopback")
	}
	if c.APIKey == "" || c.ProjectA == "" || c.ProjectB == "" || c.ProjectA == c.ProjectB || c.X == "" || c.Y == "" || c.X == c.Y {
		t.Fatal("invalid PA41 configuration")
	}
	_, file, _, _ := runtime.Caller(0)
	dir := filepath.Join(filepath.Dir(file), "availability")
	tmp := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	build := exec.CommandContext(ctx, "bash", "build.sh", lang, tmp)
	build.Dir = dir
	build.Stderr = os.Stderr
	if err := build.Run(); err != nil {
		t.Fatalf("%s build: %v", lang, err)
	}
	cmd := exec.CommandContext(ctx, filepath.Join(tmp, "probe"))
	cmd.Dir = tmp
	cmd.Env = append(os.Environ(),
		"CORGI_ENDPOINT="+c.Endpoint, "CORGI_API_KEY="+c.APIKey,
		"PA41_A="+c.ProjectA, "PA41_B="+c.ProjectB, "PA41_X="+c.X, "PA41_Y="+c.Y,
	)
	cmd.Stderr = os.Stderr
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
	defer func() {
		if cmd.ProcessState == nil {
			cancel()
			cmd.Wait()
		}
	}()
	lines := bufio.NewScanner(out)
	expect := func(want string) {
		if !lines.Scan() || lines.Text() != want {
			t.Fatalf("%s missing signal %s", lang, want)
		}
		t.Log(lang, want)
	}
	expect("READY")
	setEnabled(false)
	signal := "DISABLED"
	if c.Stale {
		signal = "STALE"
	}
	if _, err := fmt.Fprintln(in, signal); err != nil {
		t.Fatal(err)
	}
	expect("BLOCKED")
	setEnabled(true)
	if _, err := fmt.Fprintln(in, "ENABLED"); err != nil {
		t.Fatal(err)
	}
	in.Close()
	expect("RESTORED")
	if lines.Scan() || lines.Err() != nil {
		t.Fatal("unexpected probe output")
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("%s exit: %v", lang, err)
	}
}
