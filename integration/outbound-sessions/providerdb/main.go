// providerdb：provider.sh 使用的唯讀收據查詢工具（環境沒有 psql）。
// 只輸出狀態、錯誤碼、次數與 token 用量，不讀也不輸出任何密文或推論正文。
// 只連本機迴路的隔離資料庫，永遠拒絕 18081。
package main

import (
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
	"time"

	_ "github.com/lib/pq"
)

type modelCall struct {
	RequestID string `json:"request_id"`
	Status    string `json:"status"`
}

type ledger struct {
	RequestID    string  `json:"request_id"`
	State        string  `json:"state"`
	Outcome      *string `json:"outcome"`
	ReasonCode   string  `json:"reason_code"`
	InputTokens  *int64  `json:"input_tokens"`
	OutputTokens *int64  `json:"output_tokens"`
}

type providerCall struct {
	CallID     string     `json:"call_id"`
	RequestID  string     `json:"request_id"`
	State      string     `json:"state"`
	Reason     string     `json:"reason"`
	ErrorCode  string     `json:"error_code"`
	OfferCount int        `json:"offer_count"`
	Deadline   time.Time  `json:"deadline"`
	CreatedAt  time.Time  `json:"created_at"`
	FinishedAt *time.Time `json:"finished_at"`
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(2)
}

func guard(dsn string) {
	u, err := url.Parse(dsn)
	if err != nil || u.Host == "" || !strings.HasPrefix(u.Scheme, "postgres") {
		fail("資料庫位址無效")
	}
	if u.Port() == "18081" {
		fail("拒絕連線 18081（正式服務）")
	}
	if ip := net.ParseIP(u.Hostname()); u.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
		fail("只允許本機迴路的資料庫")
	}
}

func main() {
	dsn := flag.String("dsn", os.Getenv("PROVIDERDB_DSN"), "含 search_path 的隔離資料庫位址")
	attempt := flag.String("attempt", "", "attempt ID")
	provider := flag.String("provider", "", "Provider ID（列出該 Provider 的所有呼叫）")
	flag.Parse()
	guard(*dsn)
	db, err := sql.Open("postgres", *dsn)
	if err != nil {
		fail("%v", err)
	}
	defer db.Close()
	out := map[string]any{"model_calls": []modelCall{}, "ledger": []ledger{}, "provider_calls": []providerCall{}}
	if *attempt != "" {
		rows, err := db.Query(`SELECT request_id,status FROM gateway_model_calls WHERE attempt_id=$1 ORDER BY request_id`, *attempt)
		if err != nil {
			fail("%v", err)
		}
		calls := []modelCall{}
		for rows.Next() {
			var c modelCall
			if err := rows.Scan(&c.RequestID, &c.Status); err != nil {
				fail("%v", err)
			}
			calls = append(calls, c)
		}
		rows.Close()
		out["model_calls"] = calls
		rows, err = db.Query(`SELECT request_id,state,outcome,reason_code,input_tokens,output_tokens FROM gateway_model_ledger
			WHERE attempt_id=$1 ORDER BY request_id,route_attempt`, *attempt)
		if err != nil {
			fail("%v", err)
		}
		entries := []ledger{}
		for rows.Next() {
			var l ledger
			if err := rows.Scan(&l.RequestID, &l.State, &l.Outcome, &l.ReasonCode, &l.InputTokens, &l.OutputTokens); err != nil {
				fail("%v", err)
			}
			entries = append(entries, l)
		}
		rows.Close()
		out["ledger"] = entries
	}
	if *attempt != "" || *provider != "" {
		rows, err := db.Query(`SELECT call_id,request_id,state,reason,error_code,offer_count,deadline,created_at,finished_at
			FROM gateway_model_provider_calls WHERE ($1='' OR attempt_id=$1) AND ($2='' OR provider_id=$2) ORDER BY created_at`, *attempt, *provider)
		if err != nil {
			fail("%v", err)
		}
		calls := []providerCall{}
		for rows.Next() {
			var c providerCall
			if err := rows.Scan(&c.CallID, &c.RequestID, &c.State, &c.Reason, &c.ErrorCode, &c.OfferCount, &c.Deadline, &c.CreatedAt, &c.FinishedAt); err != nil {
				fail("%v", err)
			}
			calls = append(calls, c)
		}
		rows.Close()
		out["provider_calls"] = calls
	}
	_ = json.NewEncoder(os.Stdout).Encode(out)
}
