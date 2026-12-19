package main

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

func percentile(v []float64, p float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	i := int(float64(len(s))*p+0.9999) - 1
	if i < 0 {
		i = 0
	}
	if i >= len(s) {
		i = len(s) - 1
	}
	return s[i]
}

// scrape 取得 Prometheus 文字格式指標中的單一數值（不含標籤的序列或所有同名序列加總）。
func scrape(ctx context.Context, url, token string) map[string]float64 {
	if url == "" {
		return nil
	}
	r, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(r)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	out := map[string]float64{}
	for _, line := range strings.Split(string(body), "\n") {
		if line == "" || line[0] == '#' {
			continue
		}
		i := strings.LastIndexByte(line, ' ')
		if i < 0 {
			continue
		}
		name := line[:i]
		if j := strings.IndexByte(name, '{'); j >= 0 {
			name = name[:j]
		}
		v, err := strconv.ParseFloat(line[i+1:], 64)
		if err == nil {
			out[name] += v
		}
	}
	return out
}

// listenKiller 持續終止 LISTEN 連線，模擬關閉 LISTEN 後只剩輪詢的退化情境。
func listenKiller(ctx context.Context, dsn string) (stop func(), err error) {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, err
	}
	kctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		t := time.NewTicker(100 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-kctx.Done():
				return
			case <-t.C:
				_, _ = db.ExecContext(kctx, `select pg_terminate_backend(pid) from pg_stat_activity
					where datname = current_database() and pid <> pg_backend_pid() and query ilike 'listen %'`)
			}
		}
	}()
	return func() { cancel(); wg.Wait(); _ = db.Close() }, nil
}

type phase struct {
	Name       string    `json:"phase"`
	Status     string    `json:"status"`
	Reason     string    `json:"reason,omitempty"`
	Samples    int       `json:"samples"`
	Timeouts   int       `json:"timeouts"`
	P50Seconds float64   `json:"p50_seconds"`
	P95Seconds float64   `json:"p95_seconds"`
	MaxSeconds float64   `json:"max_seconds"`
	Target     float64   `json:"p95_target_seconds"`
	ListenUp   *float64  `json:"gateway_notify_listener_up,omitempty"`
	Raw        []float64 `json:"-"`
}

// measureNotify：session 掛在 sessionBase，從 submitAPI 送件，量測送件回應到 session 收到 work_available 的延遲。
func measureNotify(ctx context.Context, f *fixture, name, sessionBase, submitBase string, poll bool, samples int, wait time.Duration, target float64) phase {
	p := phase{Name: name, Target: target}
	id := fmt.Sprintf("os12-%s-%d", name, time.Now().Unix()%100000)
	token, err := f.issueNode(ctx, id)
	if err != nil {
		p.Status, p.Reason = "fail", err.Error()
		return p
	}
	got := make(chan time.Time, 64)
	rec := &recorder{}
	cl := newNodeClient(clientConfig{base: sessionBase, nodeID: id, token: token, rec: rec, forcePoll: poll, forceWS: !poll,
		onState: func(_ string, s stateMsg) {
			if s.WorkAvailable {
				select {
				case got <- time.Now():
				default:
				}
			}
		}})
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	errc := make(chan error, 1)
	go func() { errc <- cl.run(cctx) }()
	for i := 0; rec.count("state") == 0; i++ {
		select {
		case err := <-errc:
			if se, ok := err.(skipError); ok {
				p.Status, p.Reason = "skipped", se.reason
			} else {
				p.Status, p.Reason = "fail", fmt.Sprint(err)
			}
			return p
		case <-time.After(200 * time.Millisecond):
		}
		if i > 300 {
			p.Status, p.Reason = "fail", "60 秒內沒有收到第一則 state"
			return p
		}
	}
	submit := api{base: submitBase, token: f.consumer.token, hc: newHTTPClient(30*time.Second, true)}
	time.Sleep(time.Second)
	var lat []float64
	for i := 0; i < samples; i++ {
		for len(got) > 0 {
			<-got
		}
		t0 := time.Now()
		task, err := f.submit(ctx, submit)
		if err != nil {
			p.Status, p.Reason = "fail", err.Error()
			return p
		}
		t0 = time.Now() // 以送件回應後起算，不含 API 處理時間
		select {
		case t := <-got:
			lat = append(lat, t.Sub(t0).Seconds())
		case <-time.After(wait):
			p.Timeouts++
		case <-ctx.Done():
		}
		if err := f.cancel(ctx, submit, task); err != nil {
			p.Status, p.Reason = "fail", err.Error()
			return p
		}
		time.Sleep(1500 * time.Millisecond)
	}
	p.Samples = len(lat)
	p.P50Seconds, p.P95Seconds = percentile(lat, .5), percentile(lat, .95)
	p.MaxSeconds = percentile(lat, 1)
	p.Raw = lat
	p.Status = "pass"
	if p.Timeouts > 0 || p.P95Seconds > target || len(lat) == 0 {
		p.Status = "fail"
	}
	return p
}
