// osctl：對外常駐連線（outbound sessions）的多實例、網路故障與負載測試骨架。
// 以契約端點撰寫；候選版本必須提供 session 端點。不連 18081，不輸出 token。
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"syscall"
	"time"
)

func emit(v any) {
	raw, _ := json.Marshal(v)
	fmt.Println(string(raw))
}

func usage() {
	fmt.Fprintln(os.Stderr, `osctl <database|notify|fault|load|proxy|refclient> [flags]
  database create|drop                建立／刪除本次驗收的獨立測試資料庫
  notify              -gateway-a … -gateway-b …
  fault               -gateway … [-scenario all|outage_45s|outage_70s|reject_upgrade|proxy_read_timeout_60s|gateway_rolling_restart]
  load                -gateway … -n 2000
  proxy               -listen 127.0.0.1:18480 -upstream 127.0.0.1:18480,…   單獨執行故障 proxy
  refclient           -gateway … -node-bin … -dir …   以 cmd/node 驗證 SA5
  scan                -dsn … [-literals 檔] [-file 檔]…   SA13：掃描資料表與檔案有無 token／推論正文
管理 token 由環境變數 OS_ADMIN_TOKEN 提供，不接受命令列參數。`)
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var code int
	switch os.Args[1] {
	case "database":
		code = cmdDatabase(ctx, os.Args[2:])
	case "notify":
		code = cmdNotify(ctx, os.Args[2:])
	case "fault":
		code = cmdFault(ctx, os.Args[2:])
	case "load":
		code = cmdLoad(ctx, os.Args[2:])
	case "proxy":
		code = cmdProxy(ctx, os.Args[2:])
	case "refclient":
		code = cmdRefClient(ctx, os.Args[2:])
	case "scan":
		code = cmdScan(ctx, os.Args[2:])
	default:
		usage()
		code = 2
	}
	os.Exit(code)
}

func adminAPI(gateway string) (api, error) {
	if err := guardURL(gateway); err != nil {
		return api{}, err
	}
	tok := os.Getenv("OS_ADMIN_TOKEN")
	if tok == "" {
		return api{}, fmt.Errorf("缺少環境變數 OS_ADMIN_TOKEN")
	}
	return api{base: trimURL(gateway), token: tok, hc: newHTTPClient(30*time.Second, true)}, nil
}

func runID() string {
	if id := os.Getenv("OS_FIXTURE_RUN"); id != "" {
		return id
	}
	return fmt.Sprintf("%x", time.Now().UnixNano()%0xffffff)
}

var fixtureDatabaseName = regexp.MustCompile(`^corgi_os_[a-z0-9_]+_[0-9]+_[0-9]+$`)

func cmdDatabase(ctx context.Context, args []string) int {
	dsn, name := os.Getenv("GATEWAY_TEST_DATABASE_URL"), os.Getenv("OS_DATABASE")
	if len(args) != 1 || !fixtureDatabaseName.MatchString(name) || guardDSN(dsn) != nil {
		fmt.Fprintln(os.Stderr, "隔離驗收資料庫設定無效")
		return 2
	}
	commands := map[string]string{
		"create": `CREATE DATABASE "` + name + `"`,
		"drop":   `DROP DATABASE IF EXISTS "` + name + `" WITH (FORCE)`,
	}
	command := commands[args[0]]
	if command == "" {
		return 2
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		fmt.Fprintln(os.Stderr, "無法開啟隔離 PostgreSQL")
		return 1
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, command); err != nil {
		fmt.Fprintln(os.Stderr, "隔離驗收資料庫操作失敗")
		return 1
	}
	return 0
}

func exitFor(statuses ...string) int {
	for _, s := range statuses {
		if s == "fail" {
			return 1
		}
	}
	return 0
}

func cmdNotify(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("notify", flag.ExitOnError)
	a := fs.String("gateway-a", "", "實例 A：送件")
	b := fs.String("gateway-b", "", "實例 B：session")
	metricsB := fs.String("metrics-b", "", "實例 B 的 /metrics URL（選用）")
	dsn := fs.String("dsn", "", "資料庫位址（關閉 LISTEN 階段需要）")
	samples := fs.Int("samples", 20, "每階段樣本數")
	degraded := fs.Int("degraded-samples", 5, "退化階段樣本數")
	_ = fs.Parse(args)
	admin, err := adminAPI(*a)
	if err == nil {
		err = guardURL(*b)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	f, err := newFixture(ctx, admin, runID(), 8)
	if err != nil {
		emit(object{"phase": "setup", "status": "fail", "reason": err.Error()})
		return 1
	}
	token := os.Getenv("OS_METRICS_TOKEN")
	var results []string
	run := func(p phase) {
		if *metricsB != "" {
			if v, ok := scrape(ctx, *metricsB, token)["corgi_gateway_notify_listener_up"]; ok {
				p.ListenUp = &v
			} else if p.Status == "pass" {
				p.Status, p.Reason = "fail", "缺少 corgi_gateway_notify_listener_up 指標"
			}
		}
		emit(p)
		results = append(results, p.Status)
	}
	first := measureNotify(ctx, f, "single_instance_ws", trimURL(*a), trimURL(*a), false, *samples, 10*time.Second, 1)
	if first.Status == "skipped" {
		emit(first)
		return 0
	}
	run(first)
	run(measureNotify(ctx, f, "cross_instance_ws", trimURL(*b), trimURL(*a), false, *samples, 10*time.Second, 2))
	run(measureNotify(ctx, f, "cross_instance_poll", trimURL(*b), trimURL(*a), true, *samples, 10*time.Second, 2))
	if *dsn == "" {
		emit(phase{Name: "cross_instance_listen_down", Status: "skipped", Reason: "未提供 -dsn，無法關閉 LISTEN"})
	} else if err := guardDSN(*dsn); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	} else {
		stopKill, err := listenKiller(ctx, *dsn)
		if err != nil {
			emit(phase{Name: "cross_instance_listen_down", Status: "fail", Reason: err.Error()})
			return 1
		}
		time.Sleep(2 * time.Second)
		run(measureNotify(ctx, f, "cross_instance_listen_down", trimURL(*b), trimURL(*a), false, *degraded, 40*time.Second, 25))
		stopKill()
	}
	return exitFor(results...)
}

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

func cmdFault(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("fault", flag.ExitOnError)
	var gws multiFlag
	fs.Var(&gws, "gateway", "Gateway URL，可重複；第一個也用於管理")
	scenario := fs.String("scenario", "all", "情境名稱")
	listen := fs.String("listen", "127.0.0.1:18480", "proxy 監聽位址")
	backend := fs.String("proxy-backend", "go", "go 或 toxiproxy")
	toxi := fs.String("toxiproxy-api", "http://127.0.0.1:8474", "toxiproxy API")
	toxiHost := fs.String("toxiproxy-upstream-host", "host.docker.internal", "toxiproxy 容器連回本機 Gateway 用的主機名稱")
	restart := fs.String("restart-cmd", "", "滾動重啟用的腳本：<cmd> restart <編號>")
	_ = fs.Parse(args)
	if len(gws) == 0 {
		usage()
		return 2
	}
	admin, err := adminAPI(gws[0])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	var ups []string
	for i, g := range gws {
		if err := guardURL(g); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		gws[i] = trimURL(g)
		ups = append(ups, strings.TrimPrefix(gws[i], "http://"))
	}
	f, err := newFixture(ctx, admin, runID(), 16)
	if err != nil {
		emit(scenarioResult{Scenario: "setup", Status: "fail", Reason: err.Error(), Checks: []check{}})
		return 1
	}
	env := &faultEnv{f: f, gateways: gws, restartCmd: *restart, quiet: func(format string, a ...any) { fmt.Fprintf(os.Stderr, format+"\n", a...) }}
	env.newFaulter = func() (faulter, error) {
		if *backend == "toxiproxy" {
			if err := guardURL(*toxi); err != nil {
				return nil, err
			}
			_, port, _ := net.SplitHostPort(ups[0])
			return newToxiFaulter(ctx, *toxi, *listen, net.JoinHostPort(*toxiHost, port))
		}
		p, err := newFaultProxy(*listen, ups)
		if err != nil {
			return nil, err
		}
		return goFaulter{p}, nil
	}
	all := []struct {
		name string
		run  func() scenarioResult
	}{
		{"outage_45s", func() scenarioResult { return outage(ctx, env, "outage_45s", 45*time.Second, true) }},
		{"outage_70s", func() scenarioResult { return outage(ctx, env, "outage_70s", 70*time.Second, false) }},
		{"reject_upgrade", func() scenarioResult { return rejectUpgrade(ctx, env) }},
		{"proxy_read_timeout_60s", func() scenarioResult { return readTimeout(ctx, env, 60*time.Second, 150*time.Second, true) }},
		{"gateway_rolling_restart", func() scenarioResult { return rollingRestart(ctx, env) }},
	}
	var statuses []string
	for _, s := range all {
		if *scenario != "all" && *scenario != s.name {
			continue
		}
		r := s.run()
		emit(r)
		statuses = append(statuses, r.Status)
		if ctx.Err() != nil {
			break
		}
	}
	if len(statuses) == 0 {
		fmt.Fprintln(os.Stderr, "沒有符合的情境")
		return 2
	}
	return exitFor(statuses...)
}

func cmdLoad(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("load", flag.ExitOnError)
	gw := fs.String("gateway", "", "Gateway URL")
	n := fs.Int("n", 2000, "WebSocket 與長輪詢 session 各 N 個")
	dur := fs.Duration("duration", 30*time.Minute, "維持時間")
	ramp := fs.Duration("ramp", 2*time.Minute, "建立 session 的時間")
	rate := fs.Int("rate", 2, "基準送件速率（件／秒）")
	probes := fs.Int("probes", 25, "每種傳輸用於量測通知延遲的 session 數")
	pid := fs.Int("gateway-pid", 0, "Gateway 程序 PID（量測 RSS）")
	metrics := fs.String("metrics-url", "", "Gateway /metrics URL")
	dsn := fs.String("dsn", "", "資料庫位址（量測連線數）")
	_ = fs.Parse(args)
	admin, err := adminAPI(*gw)
	if err == nil && *dsn != "" {
		err = guardDSN(*dsn)
	}
	if err == nil && *metrics != "" {
		err = guardURL(*metrics)
	}
	if *probes > *n {
		*probes = *n
	}
	if err != nil || *n < 1 {
		fmt.Fprintln(os.Stderr, "參數無效", err)
		return 2
	}
	status, reason := runLoad(ctx, admin, runID(), loadConfig{
		gateway: trimURL(*gw), metricsURL: *metrics, metricsToken: os.Getenv("OS_METRICS_TOKEN"), dsn: *dsn,
		pid: *pid, n: *n, rate: *rate, duration: *dur, ramp: *ramp, probes: *probes,
	}, emit)
	emit(object{"event": "result", "status": status, "reason": reason})
	return exitFor(status)
}

func cmdProxy(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("proxy", flag.ExitOnError)
	listen := fs.String("listen", "127.0.0.1:18480", "")
	up := fs.String("upstream", "", "逗號分隔的上游 host:port")
	rej := fs.Int("reject-upgrade", 0, "拒絕 WebSocket 升級時回應的 HTTP 狀態")
	rto := fs.Duration("read-timeout", 0, "下游讀取逾時")
	_ = fs.Parse(args)
	p, err := newFaultProxy(*listen, strings.Split(*up, ","))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	p.RejectUpgrade(*rej)
	p.ReadTimeout(*rto)
	fmt.Fprintln(os.Stderr, "proxy 監聽", p.Addr())
	<-ctx.Done()
	p.Close()
	return 0
}
