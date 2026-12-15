package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestGuards(t *testing.T) {
	for _, bad := range []string{"http://127.0.0.1:18081", "http://10.0.0.5:8080", "https://example.com"} {
		if guardURL(bad) == nil {
			t.Errorf("應拒絕 %s", bad)
		}
	}
	if guardURL("http://127.0.0.1:18490") != nil || guardDSN("postgres://u:p@127.0.0.1:55437/os12") != nil {
		t.Error("本機位址應通過")
	}
	if guardDSN("postgres://u:p@db.internal:5432/x") == nil || guardDSN("postgres://u:p@127.0.0.1:18081/x") == nil {
		t.Error("非本機或 18081 應拒絕")
	}
}

func TestPercentile(t *testing.T) {
	v := []float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	if got := percentile(v, .95); got != 10 {
		t.Errorf("p95 = %v", got)
	}
	if got := percentile(v, .5); got != 5 {
		t.Errorf("p50 = %v", got)
	}
}

func get(t *testing.T, url string, upgrade bool) (int, error) {
	t.Helper()
	r, _ := http.NewRequest("GET", url, nil)
	if upgrade {
		r.Header.Set("Connection", "Upgrade")
		r.Header.Set("Upgrade", "websocket")
	}
	resp, err := newHTTPClient(5*time.Second, false).Do(r)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode, nil
}

func TestFaultProxy(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "ok") }))
	defer up.Close()
	p, err := newFaultProxy("127.0.0.1:0", []string{strings.TrimPrefix(up.URL, "http://")})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	url := "http://" + p.Addr()
	if s, err := get(t, url, false); err != nil || s != 200 {
		t.Fatalf("一般請求 = %d %v", s, err)
	}
	p.RejectUpgrade(400)
	if s, _ := get(t, url, true); s != 400 {
		t.Fatalf("升級應被拒絕，得到 %d", s)
	}
	if s, err := get(t, url, false); err != nil || s != 200 {
		t.Fatalf("拒絕升級不應影響一般請求：%d %v", s, err)
	}
	p.RejectUpgrade(0)
	p.Down()
	if _, err := get(t, url, false); err == nil {
		t.Fatal("中斷期間請求應失敗")
	}
	p.Up()
	if s, err := get(t, url, false); err != nil || s != 200 {
		t.Fatalf("恢復後 = %d %v", s, err)
	}
}

func TestFaultProxyReadTimeout(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { time.Sleep(600 * time.Millisecond) }))
	defer up.Close()
	p, _ := newFaultProxy("127.0.0.1:0", []string{strings.TrimPrefix(up.URL, "http://")})
	defer p.Close()
	p.ReadTimeout(200 * time.Millisecond)
	if s, _ := get(t, "http://"+p.Addr(), false); s != 504 {
		t.Fatalf("讀取逾時應回 504，得到 %d", s)
	}
}

func TestFaultProxyFailover(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer up.Close()
	p, _ := newFaultProxy("127.0.0.1:0", []string{"127.0.0.1:1", strings.TrimPrefix(up.URL, "http://")})
	defer p.Close()
	for i := 0; i < 4; i++ {
		if s, err := get(t, "http://"+p.Addr(), false); err != nil || s != 200 {
			t.Fatalf("上游失敗時應改試其他上游：%d %v", s, err)
		}
	}
}

func TestMissingCandidateSessionEndpointFails(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusMethodNotAllowed} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) }))
			defer server.Close()
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			client := newNodeClient(clientConfig{base: server.URL, nodeID: "test-node", token: "fixture"})
			err := client.run(ctx)
			if err == nil || failOrSkip("candidate", err).Status != "fail" {
				t.Fatalf("session endpoint status %d: %v", status, err)
			}
		})
	}
}

func TestWorkspaceCredentialScan(t *testing.T) {
	for _, env := range []string{"live", "test"} {
		if !regexp.MustCompile(tokenPattern).MatchString("corgi_" + env + "_" + strings.Repeat("x", 43) + "_123456") {
			t.Errorf("missing %s credential pattern", env)
		}
	}
}
