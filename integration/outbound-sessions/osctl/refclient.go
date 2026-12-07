package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// refclient：以 cmd/node 作為參考客戶端驗證 SA5 與既有 /heartbeat 回歸。
// token 只經由子程序環境變數傳遞，不寫入設定檔、不輸出。

type nodeProc struct {
	cmd  *exec.Cmd
	log  string
	done chan struct{}
	code int
}

func startNodeProc(bin, dir, name, gateway, nodeID, token, project string, disableSession bool) (*nodeProc, error) {
	cfg := object{
		"gateway_url": gateway, "node_id": nodeID, "kind": "worker", "model_route": "gateway", "capacity": 1,
		"capabilities": []string{capability}, "disable_session": disableSession,
		"projects": object{project: object{"result_url": "http://127.0.0.1:9/result"}},
	}
	raw, _ := json.Marshal(cfg)
	cfgPath := filepath.Join(dir, name+".json")
	if err := os.WriteFile(cfgPath, raw, 0o600); err != nil {
		return nil, err
	}
	logPath := filepath.Join(dir, name+".log")
	lf, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(bin, "-config", cfgPath, "-kind", "worker")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "GATEWAY_NODE_TOKEN=" + token}
	cmd.Stdout, cmd.Stderr = lf, lf
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &nodeProc{cmd: cmd, log: logPath, done: make(chan struct{}), code: -1}
	go func() {
		_ = cmd.Wait()
		p.code = cmd.ProcessState.ExitCode()
		_ = lf.Close()
		close(p.done)
	}()
	return p, nil
}

func (p *nodeProc) running() bool {
	select {
	case <-p.done:
		return false
	default:
		return true
	}
}

func (p *nodeProc) stop() {
	if p.running() {
		_ = p.cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-p.done:
		case <-time.After(10 * time.Second):
			_ = p.cmd.Process.Kill()
			<-p.done
		}
	}
}

// lastLine 回傳記錄檔最後一行（客戶端不輸出 token；仍截斷長度）。
func (p *nodeProc) lastLine() string {
	raw, _ := os.ReadFile(p.log)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	s := lines[len(lines)-1]
	if len(s) > 160 {
		s = s[:160]
	}
	return s
}

type adminNode struct {
	ID              string  `json:"node_id"`
	Status          string  `json:"status"`
	ConnectionState string  `json:"connection_state"`
	Transport       *string `json:"transport"`
	SessionEpoch    *int64  `json:"session_epoch"`
	LastHeartbeatAt *string `json:"last_heartbeat_at"`
}

func (f *fixture) adminNode(ctx context.Context, id string) (adminNode, error) {
	status, body, err := f.admin.do(ctx, "GET", "/v1/admin/nodes", nil)
	if err != nil || status != 200 {
		return adminNode{}, fmt.Errorf("列出節點失敗：HTTP %d", status)
	}
	var out struct {
		Nodes []adminNode `json:"nodes"`
	}
	_ = json.Unmarshal(body, &out)
	for _, n := range out.Nodes {
		if n.ID == id {
			return n, nil
		}
	}
	return adminNode{}, fmt.Errorf("找不到節點 %s", id)
}

func (f *fixture) createNode(ctx context.Context, id string) (string, error) {
	status, body, err := f.admin.do(ctx, "POST", "/v1/admin/nodes", object{
		"id": id, "name": id, "kind": "worker", "mode": "managed", "model_route": "gateway", "capacity": 1,
		"pool_id": f.pool, "project_ids": []string{f.project},
	})
	if err != nil || status != 201 {
		return "", fmt.Errorf("核發節點失敗：HTTP %d %s", status, errCode(body))
	}
	var out struct{ Token string }
	_ = json.Unmarshal(body, &out)
	return out.Token, nil
}

func waitFor(timeout time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(200 * time.Millisecond)
	}
	return cond()
}

func cmdRefClient(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("refclient", flag.ExitOnError)
	gw := fs.String("gateway", "", "Gateway URL")
	bin := fs.String("node-bin", "", "cmd/node 執行檔路徑")
	dir := fs.String("dir", "", "暫存目錄（設定與記錄）")
	_ = fs.Parse(args)
	admin, err := adminAPI(*gw)
	if err != nil || *bin == "" || *dir == "" {
		fmt.Fprintln(os.Stderr, "需要 -gateway、-node-bin、-dir", err)
		return 2
	}
	f, err := newFixture(ctx, admin, runID(), 8)
	if err != nil {
		emit(object{"scenario": "setup", "status": "fail", "reason": err.Error()})
		return 1
	}
	var results []string
	report := func(name string, ok bool, detail object) {
		st := "pass"
		if !ok {
			st = "fail"
		}
		detail["scenario"], detail["status"] = name, st
		emit(detail)
		results = append(results, st)
	}
	var procs []*nodeProc
	defer func() {
		for _, p := range procs {
			p.stop()
		}
	}()
	start := func(name, id, token string, legacy bool) *nodeProc {
		p, err := startNodeProc(*bin, *dir, name, trimURL(*gw), id, token, f.project, legacy)
		if err != nil {
			emit(object{"scenario": name, "status": "fail", "reason": err.Error()})
			return nil
		}
		procs = append(procs, p)
		return p
	}

	// SA5-a：同一身分兩個程序，舊者收到 session_superseded 並停止。
	id := "os12-ref-" + runID()
	token, err := f.createNode(ctx, id)
	if err != nil {
		emit(object{"scenario": "sa5_superseded", "status": "fail", "reason": err.Error()})
		return 1
	}
	a := start("old", id, token, false)
	if a == nil {
		return 1
	}
	var epochA int64
	okA := waitFor(30*time.Second, func() bool {
		n, err := f.adminNode(ctx, id)
		if err == nil && n.ConnectionState == "connected" && n.SessionEpoch != nil {
			epochA = *n.SessionEpoch
			return true
		}
		return false
	})
	b := start("new", id, token, false)
	if b == nil {
		return 1
	}
	t0 := time.Now()
	stopped := waitFor(60*time.Second, func() bool { return !a.running() })
	stopAfter := time.Since(t0).Seconds()
	var epochB int64
	okB := waitFor(15*time.Second, func() bool {
		n, err := f.adminNode(ctx, id)
		if err == nil && n.ConnectionState == "connected" && n.SessionEpoch != nil && *n.SessionEpoch > epochA {
			epochB = *n.SessionEpoch
			return true
		}
		return false
	})
	report("sa5_superseded", okA && stopped && okB && b.running(), object{
		"old_connected": okA, "old_epoch": epochA, "old_stopped": stopped, "old_exit_code": a.code,
		"old_stop_seconds_after_new_start": stopAfter, "old_last_log": a.lastLine(),
		"new_epoch": epochB, "new_still_running": b.running(),
	})
	b.stop()

	// SA5-b：他人的有效 token 開 session 回 404。
	otherID := "os12-other-" + runID()
	otherToken, err := f.createNode(ctx, otherID)
	if err != nil {
		emit(object{"scenario": "sa5_foreign_token", "status": "fail", "reason": err.Error()})
		return 1
	}
	foreign := api{base: trimURL(*gw), token: otherToken, hc: admin.hc}
	status, body, err := foreign.do(ctx, "POST", "/v1/nodes/"+id+"/sessions", object{"protocol_version": 1, "client_name": "os12-sa5", "client_version": "0"})
	report("sa5_foreign_token", err == nil && status == 404 && errCode(body) == "not_found", object{"http_status": status, "error_code": errCode(body)})

	// 既有 /heartbeat 回歸：舊協定的 cmd/node（disable_session）與直接 /heartbeat。
	legacyID := "os12-legacy-" + runID()
	legacyToken, err := f.createNode(ctx, legacyID)
	if err != nil {
		emit(object{"scenario": "heartbeat_regression", "status": "fail", "reason": err.Error()})
		return 1
	}
	l := start("legacy", legacyID, legacyToken, true)
	if l == nil {
		return 1
	}
	var ln adminNode
	online := waitFor(30*time.Second, func() bool {
		n, err := f.adminNode(ctx, legacyID)
		ln = n
		return err == nil && n.LastHeartbeatAt != nil && n.Status != "offline"
	})
	direct := api{base: trimURL(*gw), token: otherToken, hc: admin.hc}
	if rs, rb, rerr := direct.do(ctx, "POST", "/v1/nodes/"+otherID+"/register", object{"kind": "worker", "model_route": "gateway", "capabilities": []string{capability}}); rerr != nil || rs != 200 {
		emit(object{"scenario": "heartbeat_regression", "status": "fail", "reason": fmt.Sprintf("register HTTP %d %s", rs, errCode(rb))})
		return 1
	}
	hs, hb, herr := direct.do(ctx, "POST", "/v1/nodes/"+otherID+"/heartbeat", object{"leases": []lease{}})
	var hbOut struct {
		Agent struct {
			Status string `json:"status"`
		} `json:"agent"`
		Assignments []assignment `json:"assignments"`
	}
	_ = json.Unmarshal(hb, &hbOut)
	report("heartbeat_regression", online && l.running() && ln.ConnectionState == "disconnected" && herr == nil && hs == 200, object{
		"legacy_node_status": ln.Status, "legacy_connection_state": ln.ConnectionState, "legacy_process_running": l.running(),
		"direct_heartbeat_http": hs, "direct_heartbeat_status": hbOut.Agent.Status, "direct_heartbeat_assignments": len(hbOut.Assignments),
	})
	return exitFor(results...)
}
