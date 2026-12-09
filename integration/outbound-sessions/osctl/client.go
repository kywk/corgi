package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"sync"
	"time"

	"github.com/whippet/corgi/internal/agentresources"

	"github.com/coder/websocket"
)

type sessionInfo struct {
	SessionID  string `json:"session_id"`
	Epoch      int64  `json:"epoch"`
	Transports struct {
		WebSocket string `json:"websocket"`
		LongPoll  string `json:"long_poll"`
	} `json:"transports"`
	HeartbeatInterval int `json:"heartbeat_interval_seconds"`
	LeaseTTL          int `json:"lease_ttl_seconds"`
	PollWaitMax       int `json:"poll_wait_max_seconds"`
}

type lease struct {
	AttemptID    string `json:"attempt_id"`
	LeaseVersion int64  `json:"lease_version"`
}

type assignment struct {
	Resources       *agentresources.PolicyManifest `json:"agent_resources"`
	TaskID          string                         `json:"task_id"`
	AttemptID       string                         `json:"attempt_id"`
	LeaseVersion    int64                          `json:"lease_version"`
	CancelRequested bool                           `json:"cancel_requested"`
}

type stateMsg struct {
	Assignments   []assignment `json:"assignments"`
	WorkAvailable bool         `json:"work_available"`
	Session       struct {
		SessionID  string `json:"session_id"`
		Transport  string `json:"transport"`
		WakeReason string `json:"wake_reason"`
	} `json:"session"`
}

type event struct {
	At     time.Time `json:"at"`
	Kind   string    `json:"kind"`
	Detail string    `json:"detail,omitempty"`
}

// recorder 記錄客戶端事件，供場景計算重連時間與傳輸切換。
type recorder struct {
	mu     sync.Mutex
	events []event
}

func (r *recorder) add(kind, detail string) {
	r.mu.Lock()
	r.events = append(r.events, event{time.Now(), kind, detail})
	r.mu.Unlock()
}

func (r *recorder) since(t time.Time, kind string) (time.Time, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range r.events {
		if e.Kind == kind && !e.At.Before(t) {
			return e.At, true
		}
	}
	return time.Time{}, false
}

func (r *recorder) count(kind string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, e := range r.events {
		if e.Kind == kind {
			n++
		}
	}
	return n
}

// transports 依時間順序列出傳輸切換（ws_up／poll_up）。
func (r *recorder) transports() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, e := range r.events {
		if e.Kind == "ws_up" || e.Kind == "poll_up" {
			if len(out) == 0 || out[len(out)-1] != e.Kind {
				out = append(out, e.Kind)
			}
		}
	}
	return out
}

type clientConfig struct {
	base, prefix, nodeID, token string
	rec                         *recorder
	onState                     func(transport string, s stateMsg)
	leases                      func() []lease
	wsRetry                     time.Duration // 長輪詢期間重試 WebSocket 的間隔（契約預設 30 分鐘）
	forcePoll                   bool
	forceWS                     bool
	pollWait                    int
}

// nodeClient 是依契約實作的最小參考客戶端：先 WebSocket、失敗改長輪詢、指數退避。
type nodeClient struct {
	clientConfig
	api      api
	hc       *http.Client
	mu       sync.Mutex
	session  sessionInfo
	opened   bool
	fallback int
}

func newNodeClient(c clientConfig) *nodeClient {
	if c.rec == nil {
		c.rec = &recorder{}
	}
	if c.leases == nil {
		c.leases = func() []lease { return nil }
	}
	if c.wsRetry == 0 {
		c.wsRetry = 30 * time.Minute
	}
	if c.pollWait == 0 {
		c.pollWait = 25
	}
	hc := newHTTPClient(90*time.Second, false)
	return &nodeClient{clientConfig: c, hc: hc, api: api{base: c.base, token: c.token, hc: hc}}
}

func (c *nodeClient) path(suffix string) string { return "/v1/nodes/" + c.nodeID + suffix }

func (c *nodeClient) currentSession() sessionInfo {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.session
}

func (c *nodeClient) open(ctx context.Context) (sessionInfo, int, error) {
	status, body, err := c.api.do(ctx, "POST", c.path("/sessions"), object{
		"protocol_version": 1, "client_name": "os12-osctl", "client_version": "0", "transport_fallbacks": c.fallback,
	})
	if err != nil {
		return sessionInfo{}, 0, err
	}
	if status != 200 {
		return sessionInfo{}, status, fmt.Errorf("開 session 失敗：HTTP %d %s", status, errCode(body))
	}
	var s sessionInfo
	if err := json.Unmarshal(body, &s); err != nil || s.SessionID == "" {
		return sessionInfo{}, status, errors.New("SessionOpened 格式不合")
	}
	c.mu.Lock()
	c.session, c.opened = s, true
	c.mu.Unlock()
	c.rec.add("open", fmt.Sprintf("epoch=%d", s.Epoch))
	return s, status, nil
}

func (c *nodeClient) heartbeatBody(extra object) object {
	b := object{"leases": c.leases()}
	for k, v := range extra {
		b[k] = v
	}
	return b
}

type endReason struct {
	code       string // session_expired、session_superseded、unauthenticated、ws_status_xxx、io 等
	fatal      bool
	gotState   bool
	upgradeErr bool
}

func (e endReason) Error() string { return e.code }

func (c *nodeClient) runWS(ctx context.Context, s sessionInfo) endReason {
	hc := newHTTPClient(0, false)
	url := "ws" + c.base[len("http"):] + s.Transports.WebSocket
	if c.prefix != "" {
		url = "ws" + c.base[len("http"):] + c.prefix + s.Transports.WebSocket
	}
	dctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	conn, resp, err := websocket.Dial(dctx, url, &websocket.DialOptions{
		HTTPClient: hc, Subprotocols: []string{"corgi.session.v1"},
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + c.token}},
	})
	cancel()
	if err != nil {
		if resp != nil {
			return classifyHTTP(resp.StatusCode, true)
		}
		return endReason{code: "dial_error"}
	}
	conn.SetReadLimit(1 << 20)
	c.rec.add("ws_up", "")
	rctx, stop := context.WithCancel(ctx)
	defer stop()
	incoming := make(chan stateMsg, 8)
	readErr := make(chan error, 1)
	go func() {
		for {
			_, data, err := conn.Read(rctx)
			if err != nil {
				readErr <- err
				return
			}
			var m stateMsg
			if json.Unmarshal(data, &m) == nil {
				incoming <- m
			}
		}
	}()
	interval := time.Duration(max(s.HeartbeatInterval, 1)) * time.Second
	tick := time.NewTicker(interval)
	defer tick.Stop()
	idle := time.NewTimer(45 * time.Second)
	defer idle.Stop()
	var seq int
	got := false
	send := func() error {
		seq++
		wctx, cancel := context.WithTimeout(rctx, 10*time.Second)
		defer cancel()
		raw, _ := json.Marshal(c.heartbeatBody(object{"type": "heartbeat", "seq": seq}))
		return conn.Write(wctx, websocket.MessageText, raw)
	}
	if err := send(); err != nil {
		_ = conn.CloseNow()
		return endReason{code: "write_error"}
	}
	for {
		select {
		case <-ctx.Done():
			_ = conn.Close(websocket.StatusNormalClosure, "")
			return endReason{code: "canceled", fatal: true}
		case <-tick.C:
			if err := send(); err != nil {
				_ = conn.CloseNow()
				return endReason{code: "write_error", gotState: got}
			}
		case m := <-incoming:
			got = true
			if !idle.Stop() {
				select {
				case <-idle.C:
				default:
				}
			}
			idle.Reset(45 * time.Second)
			c.rec.add("state", m.Session.WakeReason)
			if c.onState != nil {
				c.onState("websocket", m)
			}
		case <-idle.C:
			_ = conn.CloseNow()
			return endReason{code: "idle_45s", gotState: got}
		case err := <-readErr:
			_ = conn.CloseNow()
			return classifyClose(err, got)
		}
	}
}

func classifyClose(err error, got bool) endReason {
	switch websocket.CloseStatus(err) {
	case 4009:
		return endReason{code: "session_superseded", fatal: true, gotState: got}
	case 4010:
		return endReason{code: "session_expired", gotState: got}
	case 4011:
		return endReason{code: "transport_replaced", gotState: got}
	case 4001:
		return endReason{code: "unauthenticated", fatal: true, gotState: got}
	}
	return endReason{code: "ws_closed", gotState: got}
}

func classifyHTTP(status int, upgrade bool) endReason {
	switch status {
	case 401:
		return endReason{code: "unauthenticated", fatal: true}
	case 404:
		return endReason{code: "not_found", fatal: true}
	}
	return endReason{code: fmt.Sprintf("http_%d", status), upgradeErr: upgrade}
}

func (c *nodeClient) runPoll(ctx context.Context, s sessionInfo, until time.Time) endReason {
	c.rec.add("poll_up", "")
	got := false
	for ctx.Err() == nil && (until.IsZero() || time.Now().Before(until)) {
		pctx, cancel := context.WithTimeout(ctx, time.Duration(c.pollWait+30)*time.Second)
		status, body, err := c.api.do(pctx, "POST", "/v1/nodes/"+c.nodeID+"/sessions/"+s.SessionID+"/poll", c.heartbeatBody(object{"wait_seconds": c.pollWait}))
		cancel()
		if ctx.Err() != nil {
			return endReason{code: "canceled", fatal: true}
		}
		if err != nil {
			return endReason{code: "io", gotState: got}
		}
		if status != 200 {
			switch errCode(body) {
			case "session_superseded":
				return endReason{code: "session_superseded", fatal: true}
			case "session_expired":
				return endReason{code: "session_expired", gotState: got}
			}
			r := classifyHTTP(status, false)
			r.gotState = got
			return r
		}
		var m stateMsg
		if json.Unmarshal(body, &m) == nil {
			got = true
			c.rec.add("state", m.Session.WakeReason)
			if c.onState != nil {
				c.onState("long_poll", m)
			}
		}
	}
	return endReason{code: "poll_window_end", gotState: got}
}

// backoff 為契約退避；持有未結束 attempt 時上限 2 秒（契約 1.0.3）。
func backoff(n int, holding bool) time.Duration {
	limit := 30.0
	if holding {
		limit = 2
	}
	if n < 5 {
		limit = min(limit, float64(int(1)<<n))
	}
	return time.Duration(rand.Float64() * limit * float64(time.Second))
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// run 實作傳輸選擇與備援（契約 D1）。ctx 結束或遇到致命錯誤時返回。
func (c *nodeClient) run(ctx context.Context) error {
	failures, n := []time.Time{}, 0
	pollOnly := c.forcePoll
	var lastWSRetry time.Time
	for ctx.Err() == nil {
		s, status, err := c.open(ctx)
		if err != nil {
			if status == 404 || status == 405 {
				return err
			}
			c.rec.add("open_failed", "")
			n++
			if !sleepCtx(ctx, backoff(n, len(c.leases()) > 0)) {
				return nil
			}
			continue
		}
		var r endReason
		if !pollOnly {
			r = c.runWS(ctx, s)
			if r.gotState {
				n = 0
			}
			if r.fatal {
				c.rec.add("stop", r.code)
				return r
			}
			c.rec.add("ws_down", r.code)
			now := time.Now()
			failures = append(failures, now)
			recent := 0
			for _, t := range failures {
				if now.Sub(t) < 5*time.Minute {
					recent++
				}
			}
			if (r.upgradeErr || (recent >= 3 && !r.gotState)) && !c.forceWS {
				c.fallback++
				pollOnly = true
				lastWSRetry = now
				c.rec.add("fallback_to_poll", r.code)
			}
		}
		if pollOnly {
			// 長輪詢期間定時重試 WebSocket；到點就結束這一輪回到 WebSocket。
			until := lastWSRetry.Add(c.wsRetry)
			r = c.runPoll(ctx, s, until)
			if r.gotState {
				n = 0
			}
			if r.fatal {
				c.rec.add("stop", r.code)
				return r
			}
			if r.code == "poll_window_end" {
				pollOnly = false
				failures = nil
				c.rec.add("retry_ws", "")
				continue
			}
			c.rec.add("poll_down", r.code)
		}
		n++
		if r.code == "session_expired" || r.code == "transport_replaced" {
			n = 0
		}
		if !sleepCtx(ctx, backoff(n, len(c.leases()) > 0)) {
			return nil
		}
	}
	return nil
}

func (c *nodeClient) claim(ctx context.Context, requestID string) (*assignment, int, string, error) {
	status, body, err := c.api.do(ctx, "POST", c.path("/claim"), object{"request_id": requestID})
	if err != nil {
		return nil, 0, "", err
	}
	if status != 200 {
		return nil, status, errCode(body), nil
	}
	var out struct {
		Assignment assignment `json:"assignment"`
	}
	_ = json.Unmarshal(body, &out)
	return &out.Assignment, status, "", nil
}

func (c *nodeClient) loadResources(ctx context.Context, a assignment) error {
	m := a.Resources
	if m == nil || !m.VerifyText() {
		return fmt.Errorf("領件未提供可驗證的 Agent 資源")
	}
	caller := api{base: c.base, token: c.token, hc: c.hc}
	path := "/v1/nodes/" + c.nodeID + "/attempts/" + a.AttemptID + "/agent-resources/loaded"
	status, body, err := caller.do(ctx, "POST", path, object{
		"lease_version": a.LeaseVersion, "event_id": "fixture-loaded", "status": "loaded",
		"manifest_sha256": m.ManifestSHA256, "policy_snapshot_digest": m.PolicySnapshotDigest,
	})
	if err != nil {
		return err
	}
	if status != 200 {
		return fmt.Errorf("資源載入失敗：HTTP %d %s", status, errCode(body))
	}
	return nil
}

func (c *nodeClient) finish(ctx context.Context, a assignment) (int, string, error) {
	status, body, err := c.api.do(ctx, "POST", c.path("/attempts/"+a.AttemptID+"/finish"), object{
		"lease_version": a.LeaseVersion, "status": "succeeded", "reclaimed": true, "result_ref": "os12-fault",
	})
	return status, errCode(body), err
}
