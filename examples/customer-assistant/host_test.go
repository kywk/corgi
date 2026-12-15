package customerassistant

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestLostResponseAndDelivery(t *testing.T) {
	const base = "https://gateway.example/prefix/v1/projects/reports/agents/"
	const answer = `{"scope":"in","reply_text":"請開啟文件匣","links":[{"feature_id":"policy-documents"}],"cards":[],"handoff":"none"}`
	result := answer
	var first string
	sends := 0
	cfg := Config{Tenant: "demo", Directory: t.TempDir(), Passwords: map[string]string{"alice": "demo"}, ServiceKey: "project",
		SupportURL: base + "support/http", ReportURL: base + "report/http"}
	cfg.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "Bearer project" || r.Header.Get("A2A-Version") != "1.0" || r.Header.Get("Accept") != "application/a2a+json" {
			t.Fatal("missing backend credentials or A2A headers")
		}
		snapshot := object{"id": "task", "contextId": "ctx", "status": object{"state": "TASK_STATE_COMPLETED"}}
		if r.Method == "POST" {
			if r.URL.String() != cfg.SupportURL+"/message:send" || r.Header.Get("Content-Type") != "application/a2a+json" {
				t.Fatal("unexpected binding")
			}
			raw, _ := io.ReadAll(r.Body)
			sends++
			if sends == 1 {
				first = string(raw)
				return nil, io.ErrUnexpectedEOF
			}
			if string(raw) != first || !strings.Contains(first, `"messageId":"web-`) {
				t.Fatal("retry changed message")
			}
			snapshot = object{"task": snapshot}
		} else {
			if r.URL.String() != cfg.SupportURL+"/tasks/task" {
				t.Fatal("wrong reconnect path")
			}
			if result != "" {
				snapshot["artifacts"] = []object{{"artifactId": "answer", "parts": []object{{"data": json.RawMessage(result)}}}}
			}
		}
		raw, err := json.Marshal(snapshot)
		if err != nil {
			t.Fatal(err)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(raw)))}, nil
	})
	request := func(path, body string, status int) string {
		t.Helper()
		host, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		method := "GET"
		if body != "" {
			method = "POST"
		}
		req := httptest.NewRequest(method, "/conversations/demo"+path, strings.NewReader(body))
		req.SetBasicAuth("alice", "demo")
		w := httptest.NewRecorder()
		host.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("HTTP %d, want %d", w.Code, status)
		}
		return w.Body.String()
	}
	const input = `{"text":"文件"}`
	request("/support", input, 502)
	request("/support", `{"text":"不同問題"}`, 409)
	request("/support", input, 200)
	if !strings.Contains(request("", "", 200), "請開啟文件匣") {
		t.Fatal("valid answer missing")
	}
	result = strings.Replace(answer, "policy-documents", "unknown", 1)
	request("", "", 502)
	result = strings.Replace(answer, `"cards":[]`, `"extra":true`, 1)
	request("", "", 502)
	result = ""
	request("", "", 410)
	if sends != 2 {
		t.Fatal("reconnect or expiry resubmitted the job")
	}
}

func TestProjectRequired(t *testing.T) {
	cfg := Config{Tenant: "demo", Directory: t.TempDir(), Passwords: map[string]string{"alice": "demo"}, ServiceKey: "sample",
		SupportURL: "https://gateway.example/agents/support/http", ReportURL: "https://gateway.example/v1/projects/reports/agents/report/http"}
	if _, err := New(cfg); err == nil {
		t.Fatal("accepted unscoped target")
	}
	cfg.SupportURL = "https://gateway.example/v1/projects/other/agents/support/http"
	if _, err := New(cfg); err == nil {
		t.Fatal("accepted a different project for the second target")
	}
}
