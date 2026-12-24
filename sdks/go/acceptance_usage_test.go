package corgi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

const accUsageURI = "https://corgi.internal/ext/usage/v1"

func accExtensions(r *http.Request) []string {
	var out []string
	for _, item := range strings.Split(strings.Join(r.Header.Values("A2A-Extensions"), ","), ",") {
		out = append(out, strings.TrimSpace(item))
	}
	return out
}

func TestAcceptanceDefaultHeaders(t *testing.T) {
	if UsageURI != accUsageURI {
		t.Fatal(UsageURI)
	}
	seen := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen++
		got := accExtensions(r)
		for _, uri := range []string{ReceiptURI, ResourcesURI, accUsageURI} {
			if !slices.Contains(got, uri) {
				t.Errorf("%s %s lacks %s: %v", r.Method, r.URL.Path, uri, got)
			}
		}
		if r.Header.Get("Accept") == "text/event-stream" {
			io.WriteString(w, "data: {}\n\n")
			return
		}
		io.WriteString(w, "{}")
	}))
	defer server.Close()
	c := NewClient(server.URL, "token")
	a := Agent{Alias: "a", CardURL: server.URL + "/v1/projects/p/agents/a/.well-known/agent-card.json"}
	ctx := context.Background()
	calls := []func() error{
		func() error { _, err := c.SendMessage(ctx, a, Object{}); return err },
		func() error { _, err := c.GetTask(ctx, a, "t"); return err },
		func() error { _, err := c.CancelTask(ctx, a, "t"); return err },
		func() error { _, err := c.SendMessageRaw(ctx, a, Object{}); return err },
		func() error { _, err := c.GetTaskRaw(ctx, a, "t"); return err },
		func() error { _, err := c.CancelTaskRaw(ctx, a, "t"); return err },
		func() error { s, err := c.StreamMessage(ctx, a, Object{}); return accClose(s, err) },
		func() error { s, err := c.SubscribeToTask(ctx, a, "t"); return accClose(s, err) },
	}
	for _, call := range calls {
		if err := call(); err != nil {
			t.Fatal(err)
		}
	}
	if seen != len(calls) {
		t.Fatal(seen)
	}
}

func accClose(s *EventStream, err error) error {
	if err != nil {
		return err
	}
	return s.Close()
}

func accTask(t *testing.T, usage string) Object {
	t.Helper()
	var task Object
	if err := json.Unmarshal([]byte(`{"id":"t","metadata":{"`+accUsageURI+`":`+usage+`}}`), &task); err != nil {
		t.Fatal(err)
	}
	return task
}

func TestAcceptanceReportedUsage(t *testing.T) {
	full := ReportedUsage(accTask(t, `{"attemptId":"x","modelProfile":"m","inputTokens":5000000000,"outputTokens":0,"estimatedCost":"0.0125","currency":"USD"}`))
	if full == nil || full.AttemptID != "x" || full.ModelProfile != "m" || full.EstimatedCost != "0.0125" || full.Currency != "USD" ||
		full.InputTokens == nil || *full.InputTokens != 5000000000 || full.OutputTokens == nil || *full.OutputTokens != 0 {
		t.Fatalf("%+v", full)
	}
	bare := ReportedUsage(accTask(t, `{"attemptId":"x","estimatedCost":"0","currency":"USD"}`))
	if bare == nil || bare.InputTokens != nil || bare.OutputTokens != nil || bare.ModelProfile != "" || bare.EstimatedCost != "0" {
		t.Fatalf("%+v", bare)
	}
	null := ReportedUsage(accTask(t, `{"attemptId":"x","estimatedCost":"1","currency":"USD","inputTokens":null,"outputTokens":3}`))
	if null == nil || null.InputTokens != nil || null.OutputTokens == nil || *null.OutputTokens != 3 || null.AttemptID != "x" || null.EstimatedCost != "1" {
		t.Fatalf("a null token count: %+v", null)
	}
	for _, usage := range []string{
		`null`, `"x"`, `[]`, `{}`,
		`{"currency":"USD"}`, `{"estimatedCost":"1"}`,
		`{"estimatedCost":1,"currency":"USD"}`, `{"estimatedCost":"1","currency":2}`,
		`{"estimatedCost":null,"currency":"USD"}`,
		`{"estimatedCost":"1","currency":"USD","inputTokens":-1}`,
		`{"estimatedCost":"1","currency":"USD","outputTokens":-1}`,
		`{"estimatedCost":"1","currency":"USD","inputTokens":1.5}`,
		`{"estimatedCost":"1","currency":"USD","outputTokens":"5"}`,
		`{"estimatedCost":"1","currency":"USD","inputTokens":true}`,
	} {
		if got := ReportedUsage(accTask(t, usage)); got != nil {
			t.Errorf("%s read as %+v", usage, got)
		}
	}
	for _, task := range []Object{nil, {}, {"metadata": "x"}, {"metadata": map[string]any{}}} {
		if ReportedUsage(task) != nil {
			t.Errorf("%v", task)
		}
	}
}
