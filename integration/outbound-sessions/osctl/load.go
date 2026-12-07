package main

import (
	"context"
	"database/sql"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type loadConfig struct {
	gateway, metricsURL, metricsToken, dsn string
	pid, n, rate                           int
	duration, ramp                         time.Duration
	probes                                 int
}

type loadSample struct {
	T          float64  `json:"t_seconds"`
	RSSMB      *float64 `json:"rss_mb,omitempty"`
	Goroutines *float64 `json:"goroutines,omitempty"`
	DBConns    *int     `json:"db_connections,omitempty"`
	WSActive   *float64 `json:"sessions_active_total,omitempty"`
	PollWait   *float64 `json:"poll_waiters,omitempty"`
}

func rssMB(pid int) *float64 {
	if pid <= 0 {
		return nil
	}
	out, err := exec.Command("ps", "-o", "rss=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return nil
	}
	kb, err := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	if err != nil {
		return nil
	}
	v := kb / 1024
	return &v
}

func runLoad(ctx context.Context, admin api, run string, c loadConfig, out func(any)) (string, string) {
	f, err := newFixture(ctx, admin, run, 8)
	if err != nil {
		return "fail", err.Error()
	}
	// 先確認端點存在，再大量核發節點。
	probeID := "os12-probe-" + run
	probeTok, err := f.issueNode(ctx, probeID)
	if err != nil {
		return "fail", err.Error()
	}
	if _, _, err := newNodeClient(clientConfig{base: c.gateway, nodeID: probeID, token: probeTok}).open(ctx); err != nil {
		if se, ok := err.(skipError); ok {
			return "skipped", se.reason
		}
		return "fail", err.Error()
	}
	total := 2 * c.n
	type node struct{ id, token string }
	nodes := make([]node, total)
	var wg sync.WaitGroup
	sem := make(chan struct{}, 32)
	var provErr atomic.Value
	for i := 0; i < total; i++ {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int) {
			defer wg.Done()
			defer func() { <-sem }()
			kind := "ws"
			if i >= c.n {
				kind = "poll"
			}
			id := fmt.Sprintf("os12-%s-%s-%05d", run, kind, i%c.n)
			tok, err := f.issueNode(ctx, id)
			if err != nil {
				provErr.Store(err.Error())
				return
			}
			nodes[i] = node{id, tok}
		}(i)
	}
	wg.Wait()
	if e := provErr.Load(); e != nil {
		return "fail", e.(string)
	}

	var seq, submitNs atomic.Int64
	var latMu sync.Mutex
	var wsLat, pollLat []float64
	var established atomic.Int64
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	started := time.Now()
	perSession := c.ramp / time.Duration(total)
	for i := 0; i < total; i++ {
		isPoll := i >= c.n
		idx := i % c.n
		probe := idx < c.probes
		var seen int64
		var first atomic.Bool
		cl := newNodeClient(clientConfig{base: c.gateway, nodeID: nodes[i].id, token: nodes[i].token, forcePoll: isPoll, forceWS: !isPoll,
			onState: func(_ string, s stateMsg) {
				if first.CompareAndSwap(false, true) {
					established.Add(1)
				}
				if !probe || !s.WorkAvailable {
					return
				}
				cur := seq.Load()
				if cur == seen || cur == 0 {
					return
				}
				seen = cur
				d := float64(time.Now().UnixNano()-submitNs.Load()) / 1e9
				latMu.Lock()
				if isPoll {
					pollLat = append(pollLat, d)
				} else {
					wsLat = append(wsLat, d)
				}
				latMu.Unlock()
			}})
		go func() { _ = cl.run(cctx) }()
		time.Sleep(perSession)
	}
	out(object{"event": "ramp_done", "sessions_started": total, "established": established.Load(), "elapsed_seconds": time.Since(started).Seconds()})

	var db *sql.DB
	if c.dsn != "" {
		db, _ = sql.Open("postgres", c.dsn)
		defer db.Close()
	}
	var samples []loadSample
	sample := func() {
		s := loadSample{T: time.Since(started).Seconds(), RSSMB: rssMB(c.pid)}
		m := scrape(ctx, c.metricsURL, c.metricsToken)
		if v, ok := m["corgi_gateway_goroutines"]; ok {
			s.Goroutines = &v
		} else if v, ok := m["go_goroutines"]; ok {
			s.Goroutines = &v
		}
		var active, waiters float64
		var haveActive, haveWaiters bool
		for k, v := range m {
			k = strings.TrimPrefix(k, "corgi_")
			switch {
			case strings.HasPrefix(k, "gateway_sessions_active"):
				active, haveActive = active+v, true
			case strings.HasPrefix(k, "gateway_poll_waiters"):
				waiters, haveWaiters = waiters+v, true
			}
		}
		if haveActive {
			s.WSActive = &active
		}
		if haveWaiters {
			s.PollWait = &waiters
		}
		if db != nil {
			var n int
			if db.QueryRowContext(ctx, `select count(*) from pg_stat_activity where datname = current_database() and pid <> pg_backend_pid()`).Scan(&n) == nil {
				s.DBConns = &n
			}
		}
		samples = append(samples, s)
		out(object{"event": "sample", "sample": s})
	}
	// 基準流量：固定速率送件，2 秒後取消，量測探針 session 的通知延遲。
	end := time.Now().Add(c.duration)
	tick := time.NewTicker(time.Second / time.Duration(max(c.rate, 1)))
	defer tick.Stop()
	sampleTick := time.NewTicker(15 * time.Second)
	defer sampleTick.Stop()
	sample()
	var submitted, submitErrs int
	for time.Now().Before(end) && ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case <-sampleTick.C:
			sample()
		case <-tick.C:
			t0 := time.Now()
			id, err := f.submit(ctx, f.consumer)
			if err != nil {
				submitErrs++
				continue
			}
			submitted++
			submitNs.Store(time.Now().UnixNano())
			seq.Add(1)
			_ = t0
			go func() { time.Sleep(2 * time.Second); f.cancel(context.Background(), f.consumer, id) }()
		}
	}
	sample()
	cancel()

	summary := object{
		"event": "summary", "sessions_ws": c.n, "sessions_poll": c.n, "established": established.Load(),
		"tasks_submitted": submitted, "submit_errors": submitErrs, "duration_seconds": c.duration.Seconds(),
		"ws_p95_notify_seconds": percentile(wsLat, .95), "poll_p95_notify_seconds": percentile(pollLat, .95),
		"ws_notify_samples": len(wsLat), "poll_notify_samples": len(pollLat),
	}
	var maxRSS, maxG float64
	var maxDB int
	for _, s := range samples {
		if s.RSSMB != nil && *s.RSSMB > maxRSS {
			maxRSS = *s.RSSMB
		}
		if s.Goroutines != nil && *s.Goroutines > maxG {
			maxG = *s.Goroutines
		}
		if s.DBConns != nil && *s.DBConns > maxDB {
			maxDB = *s.DBConns
		}
	}
	summary["max_rss_mb"], summary["max_goroutines"], summary["max_db_connections"] = maxRSS, maxG, maxDB
	var maxActive, maxWait float64
	for _, s := range samples {
		if s.WSActive != nil && *s.WSActive > maxActive {
			maxActive = *s.WSActive
		}
		if s.PollWait != nil && *s.PollWait > maxWait {
			maxWait = *s.PollWait
		}
	}
	summary["max_sessions_active"], summary["max_poll_waiters"] = maxActive, maxWait
	if maxG == 0 {
		summary["goroutines_note"] = "Gateway 未輸出 go_goroutines，無法取得"
	}
	out(summary)
	if established.Load() < int64(total) {
		return "fail", fmt.Sprintf("只有 %d／%d 個 session 建立成功", established.Load(), total)
	}
	return "pass", ""
}
