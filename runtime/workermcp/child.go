package workermcp

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const attachEnv = "CORGI_WORKER_ATTACH"

// hostProcess is one host command and the process group it leads. The group is
// what the daemon can prove stopped, which a closed MCP connection cannot.
type hostProcess struct {
	cmd    *exec.Cmd
	pgid   int
	exited chan struct{}
	once   sync.Once
}

// childRecord survives a daemon restart so an orphaned group can be found.
type childRecord struct {
	PID       int    `json:"pid"`
	PGID      int    `json:"pgid"`
	AttemptID string `json:"attempt_id"`
}

func childEnv(environ []string, allow []string, socket string) []string {
	allowed := make(map[string]bool, len(allow))
	for _, name := range allow {
		allowed[name] = true
	}
	var env []string
	for _, entry := range environ {
		name, _, _ := strings.Cut(entry, "=")
		if allowed[name] && name != attachEnv {
			env = append(env, entry)
		}
	}
	return append(env, attachEnv+"="+socket)
}

// startHost launches the host command in a new process group. The command is
// an argv list; nothing from the task reaches it.
func startHost(host hostConfig, dir, socket string, environ []string) (*hostProcess, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	cmd := exec.Command(host.Command[0], host.Command[1:]...)
	cmd.Dir, cmd.Env = dir, childEnv(environ, host.EnvAllowlist, socket)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &hostProcess{cmd: cmd, pgid: cmd.Process.Pid, exited: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		close(p.exited)
	}()
	return p, nil
}

// groupAlive reports whether any process of the group is still running.
func groupAlive(pgid int) bool {
	err := syscall.Kill(-pgid, 0)
	return err == nil || err == syscall.EPERM
}

func (p *hostProcess) alive() bool {
	select {
	case <-p.exited:
	default:
		return true
	}
	return groupAlive(p.pgid)
}

// terminate asks the whole group to stop, then forces it. It returns true only
// when the group is confirmed gone.
func (p *hostProcess) terminate(ctx context.Context, grace time.Duration) bool {
	return stopGroup(ctx, p.pgid, grace, func() { <-p.exited })
}

func stopGroup(ctx context.Context, pgid int, grace time.Duration, reap func()) bool {
	if !groupAlive(pgid) {
		if reap != nil {
			reap()
		}
		return true
	}
	_ = syscall.Kill(-pgid, syscall.SIGTERM)
	if waitGroupGone(ctx, pgid, grace) {
		if reap != nil {
			reap()
		}
		return true
	}
	_ = syscall.Kill(-pgid, syscall.SIGKILL)
	gone := waitGroupGone(context.WithoutCancel(ctx), pgid, 5*time.Second)
	if gone && reap != nil {
		reap()
	}
	return gone
}

func waitGroupGone(ctx context.Context, pgid int, limit time.Duration) bool {
	deadline := time.NewTimer(limit)
	defer deadline.Stop()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		if !groupAlive(pgid) {
			return true
		}
		select {
		case <-ctx.Done():
			return !groupAlive(pgid)
		case <-deadline.C:
			return !groupAlive(pgid)
		case <-tick.C:
		}
	}
}

func recordPath(slotDir string) string { return filepath.Join(slotDir, "child.json") }

func writeChild(slotDir string, record childRecord) bool {
	body, err := json.Marshal(record)
	if err != nil {
		return false
	}
	file, err := os.CreateTemp(slotDir, ".child-*")
	if err != nil {
		return false
	}
	defer os.Remove(file.Name())
	_, err = file.Write(body)
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err != nil || closeErr != nil {
		return false
	}
	return os.Rename(file.Name(), recordPath(slotDir)) == nil
}

func readChild(slotDir string) (childRecord, bool) {
	var record childRecord
	body, err := os.ReadFile(recordPath(slotDir))
	if err != nil || json.Unmarshal(body, &record) != nil || record.PID <= 1 || record.PGID <= 1 {
		return childRecord{}, false
	}
	return record, true
}

// leaderMoved reports a recycled PID: the recorded leader exists but leads another group,
// so the recorded group is gone. A missing leader proves nothing either way, because
// orphaned members keep the group alive without it.
func leaderMoved(record childRecord) bool {
	out, err := exec.Command("ps", "-o", "pgid=", "-p", strconv.Itoa(record.PID)).Output()
	if err != nil {
		return false
	}
	pgid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	return err == nil && pgid != record.PGID
}

// reapOrphan stops a host group left behind by the previous daemon. It returns
// true when no such group remains, which allows the old lease to be closed.
func reapOrphan(ctx context.Context, slotDir string, grace time.Duration) bool {
	if _, err := os.Lstat(recordPath(slotDir)); os.IsNotExist(err) {
		return true
	}
	record, ok := readChild(slotDir)
	if !ok {
		return false // an unreadable record cannot prove that anything stopped
	}
	if !leaderMoved(record) && groupAlive(record.PGID) && !stopGroup(ctx, record.PGID, grace, nil) {
		return false
	}
	_ = os.Remove(recordPath(slotDir))
	return true
}
