package main

import (
	"fmt"
	"net"
	"net/url"
	"strings"
)

// 安全護欄：只允許本機迴路位址，且永遠拒絕 18081（正式服務）。
func guardURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("位址無效：%q", raw)
	}
	return guardHost(u.Hostname(), u.Port())
}

func guardHost(host, port string) error {
	if port == "18081" {
		return fmt.Errorf("拒絕連線 18081（正式服務）")
	}
	if host == "localhost" {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil
	}
	return fmt.Errorf("只允許本機迴路位址，拒絕 %s", host)
}

func guardDSN(dsn string) error {
	u, err := url.Parse(dsn)
	if err != nil || u.Host == "" {
		return fmt.Errorf("資料庫位址無效")
	}
	if !strings.HasPrefix(u.Scheme, "postgres") {
		return fmt.Errorf("資料庫位址須為 postgres://")
	}
	return guardHost(u.Hostname(), u.Port())
}
