package main

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"
)

type check struct {
	Name string `json:"name"`
	OK   bool   `json:"ok"`
	Note string `json:"note,omitempty"`
}

type scenarioResult struct {
	Scenario           string         `json:"scenario"`
	Status             string         `json:"status"` // pass | fail | skipped
	Reason             string         `json:"reason,omitempty"`
	Lease              map[string]any `json:"lease,omitempty"`
	Transports         []string       `json:"transport_sequence,omitempty"`
	ReconnectSeconds   *float64       `json:"reconnect_seconds,omitempty"`
	FallbackSeconds    *float64       `json:"fallback_seconds,omitempty"`
	Disconnects        int            `json:"disconnects"`
	DuplicateExecution *bool          `json:"duplicate_execution,omitempty"`
	Checks             []check        `json:"checks"`
}

func (r *scenarioResult) add(name string, ok bool, note string) {
	r.Checks = append(r.Checks, check{name, ok, note})
}

func (r *scenarioResult) finalize() {
	if r.Status == "skipped" {
		return
	}
	r.Status = "pass"
	for _, c := range r.Checks {
		if !c.OK {
			r.Status = "fail"
		}
	}
}

// leaseHolder 保存節點目前持有的租約，供心跳回報並在場景結束時核對。
type leaseHolder struct {
	mu   sync.Mutex
	list []lease
	seen map[string]int64 // attempt_id -> 最後看到的 lease_version
	all  []string
}

func (h *leaseHolder) set(a assignment) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.list = []lease{{a.AttemptID, a.LeaseVersion}}
	if h.seen == nil {
		h.seen = map[string]int64{}
	}
	if _, ok := h.seen[a.AttemptID]; !ok {
		h.all = append(h.all, a.AttemptID)
	}
	h.seen[a.AttemptID] = a.LeaseVersion
}

func (h *leaseHolder) get() []lease {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]lease(nil), h.list...)
}

func (h *leaseHolder) attempts() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.all)
}

type faultEnv struct {
	f          *fixture
	newFaulter func() (faulter, error)
	gateways   []string
	restartCmd string
	quiet      func(string, ...any)
}

type scenarioRun struct {
	env     *faultEnv
	res     *scenarioResult
	px      faulter
	cl      *nodeClient
	rec     *recorder
	hold    *leaseHolder
	nodeID  string
	cancel  context.CancelFunc
	done    chan struct{}
	task    string
	claimed *assignment
}

// start 建立節點、proxy 與客戶端，並讓節點領走一件任務、持有租約。
func (e *faultEnv) start(ctx context.Context, name string, mut func(px faulter) error, cfg func(*clientConfig)) (*scenarioRun, error) {
	px, err := e.newFaulter()
	if err != nil {
		return nil, err
	}
	if mut != nil {
		if err := mut(px); err != nil {
			px.Close()
			return nil, err
		}
	}
	id := "os12-" + strings.ReplaceAll(name, "_", "-")
	token, err := e.f.issueNode(ctx, id)
	if err != nil {
		px.Close()
		return nil, err
	}
	rec, hold := &recorder{}, &leaseHolder{}
	cc := clientConfig{base: "http://" + px.Addr(), nodeID: id, token: token, rec: rec, leases: hold.get}
	if cfg != nil {
		cfg(&cc)
	}
	cl := newNodeClient(cc)
	rctx, cancel := context.WithCancel(ctx)
	s := &scenarioRun{env: e, res: &scenarioResult{Scenario: name}, px: px, cl: cl, rec: rec, hold: hold, nodeID: id, cancel: cancel, done: make(chan struct{})}
	started := make(chan error, 1)
	go func() {
		defer close(s.done)
		err := cl.run(rctx)
		select {
		case started <- err:
		default:
		}
	}()
	// 等第一個 state（或端點 404）
	deadline := time.After(60 * time.Second)
	for {
		select {
		case err := <-started:
			cancel()
			px.Close()
			if err != nil {
				return nil, err
			}
			return nil, fmt.Errorf("客戶端提前結束")
		case <-deadline:
			cancel()
			<-s.done
			px.Close()
			return nil, fmt.Errorf("60 秒內沒有收到第一則 state")
		case <-time.After(200 * time.Millisecond):
		}
		if rec.count("state") > 0 {
			break
		}
	}
	return s, nil
}

func (s *scenarioRun) takeTask(ctx context.Context) error {
	task, err := s.env.f.submit(ctx, s.env.f.consumer)
	if err != nil {
		return err
	}
	s.task = task
	// 直接以非代理連線領件，避免故障 proxy 影響前置作業。
	direct := newNodeClient(clientConfig{base: s.env.gateways[0], nodeID: s.nodeID, token: s.cl.token})
	for i := 0; i < 20; i++ {
		a, status, code, err := direct.claim(ctx, fmt.Sprintf("claim-%s-%d", s.nodeID, i))
		if err != nil {
			return err
		}
		if a != nil {
			if err := direct.loadResources(ctx, *a); err != nil {
				return err
			}
			s.claimed = a
			s.hold.set(*a)
			return nil
		}
		if status != 204 {
			return fmt.Errorf("領件失敗：HTTP %d %s", status, code)
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("領不到任務")
}

func (s *scenarioRun) stop() {
	s.cancel()
	select {
	case <-s.done:
	case <-time.After(10 * time.Second):
	}
	s.px.Close()
}

func secs(d time.Duration) *float64 { v := d.Seconds(); return &v }

// leaseOutcome 以直連 Gateway 對帳：嘗試提交，回傳 HTTP 狀態與錯誤碼。
func (s *scenarioRun) leaseOutcome(ctx context.Context) (int, string) {
	direct := newNodeClient(clientConfig{base: s.env.gateways[0], nodeID: s.nodeID, token: s.cl.token})
	status, code, _ := direct.finish(ctx, *s.claimed)
	return status, code
}

func (s *scenarioRun) fillLease(r *scenarioResult, status int, code string) {
	r.Lease = map[string]any{
		"attempt_id": s.claimed.AttemptID, "lease_version_before": s.claimed.LeaseVersion,
		"finish_http_status": status, "finish_error_code": code, "attempts_claimed": s.hold.attempts(),
	}
	r.Transports = s.rec.transports()
	r.Disconnects = s.rec.count("ws_down") + s.rec.count("poll_down")
}

func outage(ctx context.Context, e *faultEnv, name string, down time.Duration, expectKept bool) scenarioResult {
	s, err := e.start(ctx, name, nil, nil)
	if err != nil {
		return failOrSkip(name, err)
	}
	defer s.stop()
	if err := s.takeTask(ctx); err != nil {
		return failOrSkip(name, err)
	}
	e.quiet("  %s：中斷 %s", name, down)
	_ = s.px.Down()
	time.Sleep(down)
	_ = s.px.Up()
	up := time.Now()
	var recoveredAt time.Time
	for time.Since(up) < 120*time.Second {
		if t, ok := s.rec.since(up, "state"); ok {
			recoveredAt = t
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	res := s.res
	if recoveredAt.IsZero() {
		res.add("恢復後 120 秒內收到 state", false, "")
	} else {
		res.ReconnectSeconds = secs(recoveredAt.Sub(up))
		res.add("恢復後收到 state", true, "")
	}
	status, code := s.leaseOutcome(ctx)
	s.fillLease(res, status, code)
	dup := false
	if expectKept {
		res.add("原 attempt 成功提交（租約版本不變）", status == 200, fmt.Sprintf("HTTP %d %s", status, code))
	} else {
		res.add("租約被回收：提交回 409 stale_lease", status == 409 && code == "stale_lease", fmt.Sprintf("HTTP %d %s", status, code))
		dup = status == 200
		res.add("舊工作沒有提交成功", !dup, "")
	}
	res.DuplicateExecution = &dup
	res.finalize()
	return *res
}

func failOrSkip(name string, err error) scenarioResult {
	if se, ok := err.(skipError); ok {
		return scenarioResult{Scenario: name, Status: "skipped", Reason: se.reason, Checks: []check{}}
	}
	return scenarioResult{Scenario: name, Status: "fail", Reason: err.Error(), Checks: []check{{"執行", false, err.Error()}}}
}

func rejectUpgrade(ctx context.Context, e *faultEnv) scenarioResult {
	name := "reject_upgrade"
	s, err := e.start(ctx, name, func(px faulter) error { return px.RejectUpgrade(400) }, func(c *clientConfig) { c.wsRetry = 25 * time.Second })
	if err != nil {
		return failOrSkip(name, err)
	}
	defer s.stop()
	res := s.res
	rejected, rejectedOK := s.rec.since(time.Time{}, "ws_down")
	poll, pollOK := s.rec.since(rejected, "poll_up")
	res.add("改用長輪詢", rejectedOK && pollOK, "")
	if rejectedOK && pollOK {
		res.FallbackSeconds = secs(poll.Sub(rejected))
	}
	if err := s.takeTask(ctx); err != nil {
		return failOrSkip(name, err)
	}
	_ = s.px.RejectUpgrade(0)
	e.quiet("  %s：解除阻擋，等待回到 WebSocket", name)
	back := false
	for i := 0; i < 150 && !back; i++ {
		time.Sleep(time.Second)
		back = s.rec.count("ws_up") > 0
	}
	res.add("阻擋解除後回到 WebSocket", back, "")
	if s.claimed != nil {
		status, code := s.leaseOutcome(ctx)
		s.fillLease(res, status, code)
		res.add("切換期間租約版本不變、可正常提交", status == 200, fmt.Sprintf("HTTP %d %s", status, code))
		dup := s.hold.attempts() != 1
		res.DuplicateExecution = &dup
		res.add("沒有重複領件", !dup, "")
	} else {
		res.Transports = s.rec.transports()
	}
	res.finalize()
	return *res
}

func readTimeout(ctx context.Context, e *faultEnv, to, window time.Duration, expectClean bool) scenarioResult {
	name := fmt.Sprintf("proxy_read_timeout_%ds", int(to.Seconds()))
	s, err := e.start(ctx, name, func(px faulter) error { return px.ReadTimeout(to) }, nil)
	if err != nil {
		return failOrSkip(name, err)
	}
	defer s.stop()
	res := s.res
	_ = s.takeTask(ctx)
	e.quiet("  %s：觀察 %s", name, window)
	time.Sleep(window)
	res.Disconnects = s.rec.count("ws_down") + s.rec.count("poll_down")
	res.Transports = s.rec.transports()
	if expectClean {
		res.add("Proxy 讀取逾時下沒有非預期斷線", res.Disconnects == 0, fmt.Sprintf("斷線 %d 次", res.Disconnects))
	} else {
		res.add("逾時小於 ping 間隔時客戶端能偵測並重連", s.rec.count("state") > 0, fmt.Sprintf("斷線 %d 次", res.Disconnects))
	}
	if s.claimed != nil {
		status, code := s.leaseOutcome(ctx)
		s.fillLease(res, status, code)
		res.add("租約保持有效", status == 200, fmt.Sprintf("HTTP %d %s", status, code))
		dup := s.hold.attempts() != 1
		res.DuplicateExecution = &dup
	}
	res.finalize()
	return *res
}

func rollingRestart(ctx context.Context, e *faultEnv) scenarioResult {
	name := "gateway_rolling_restart"
	if len(e.gateways) < 2 || e.restartCmd == "" {
		return scenarioResult{Scenario: name, Status: "skipped", Reason: "需要至少兩個 Gateway 與 -restart-cmd", Checks: []check{}}
	}
	s, err := e.start(ctx, name, nil, nil)
	if err != nil {
		return failOrSkip(name, err)
	}
	defer s.stop()
	res := s.res
	if err := s.takeTask(ctx); err != nil {
		return failOrSkip(name, err)
	}
	var worst time.Duration
	for i := range e.gateways {
		e.quiet("  %s：重啟實例 %d", name, i+1)
		t0 := time.Now()
		out, err := exec.CommandContext(ctx, e.restartCmd, "restart", fmt.Sprint(i+1)).CombinedOutput()
		if err != nil {
			res.add(fmt.Sprintf("重啟實例 %d", i+1), false, string(out))
			break
		}
		var at time.Time
		for time.Since(t0) < 90*time.Second {
			if t, ok := s.rec.since(t0.Add(time.Second), "state"); ok {
				at = t
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
		if at.IsZero() {
			res.add(fmt.Sprintf("實例 %d 重啟後 90 秒內收到 state", i+1), false, "")
			continue
		}
		d := at.Sub(t0)
		if d > worst {
			worst = d
		}
		res.add(fmt.Sprintf("實例 %d 重啟後客戶端恢復", i+1), true, fmt.Sprintf("%.1f 秒", d.Seconds()))
	}
	res.ReconnectSeconds = secs(worst)
	status, code := s.leaseOutcome(ctx)
	s.fillLease(res, status, code)
	res.add("租約保留、原 attempt 成功提交", status == 200, fmt.Sprintf("HTTP %d %s", status, code))
	dup := s.hold.attempts() != 1
	res.DuplicateExecution = &dup
	res.add("沒有重複領件", !dup, "")
	res.finalize()
	return *res
}
