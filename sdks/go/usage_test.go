package corgi

import (
	"encoding/json"
	"testing"
)

func usageTask(t *testing.T, record string) Object {
	t.Helper()
	var task Object
	if err := json.Unmarshal([]byte(`{"metadata":{"`+UsageURI+`":`+record+`}}`), &task); err != nil {
		t.Fatal(err)
	}
	return task
}

func TestReportedUsage(t *testing.T) {
	used := ReportedUsage(usageTask(t, `{"attemptId":"a","modelProfile":"m","inputTokens":0,"estimatedCost":"0.010","currency":"USD","later":1}`))
	if used == nil || used.InputTokens == nil || *used.InputTokens != 0 || used.OutputTokens != nil {
		t.Fatalf("zero and not reported must differ: %+v", used)
	}
	if used.AttemptID != "a" || used.ModelProfile != "m" || used.EstimatedCost != "0.010" || used.Currency != "USD" {
		t.Fatalf("usage = %+v", used)
	}
	null := ReportedUsage(usageTask(t, `{"inputTokens":null,"outputTokens":3,"estimatedCost":"1","currency":"USD"}`))
	if null == nil || null.InputTokens != nil || null.OutputTokens == nil || *null.OutputTokens != 3 {
		t.Fatalf("a null token count: %+v", null)
	}
	if ReportedUsage(nil) != nil || ReportedUsage(Object{}) != nil {
		t.Fatal("read a record from nothing")
	}
	bad := []string{`"x"`, `null`, `{}`, `{"estimatedCost":"1"}`, `{"currency":"USD"}`, `{"estimatedCost":1,"currency":"USD"}`, `{"estimatedCost":"1","currency":1}`}
	for _, count := range []string{`-1`, `1.5`, `"1"`, `true`, `{}`, `1e30`} {
		bad = append(bad, `{"estimatedCost":"1","currency":"USD","inputTokens":`+count+`}`, `{"estimatedCost":"1","currency":"USD","outputTokens":`+count+`}`)
	}
	for _, record := range bad {
		if got := ReportedUsage(usageTask(t, record)); got != nil {
			t.Errorf("%s was read as %+v", record, got)
		}
	}
}

// Callers may decode a raw response themselves.
func TestReportedUsageFromJSONNumber(t *testing.T) {
	record := map[string]any{"estimatedCost": "1", "currency": "USD", "inputTokens": json.Number("9007199254740993")}
	used := ReportedUsage(Object{"metadata": map[string]any{UsageURI: record}})
	if used == nil || *used.InputTokens != 9007199254740993 {
		t.Fatalf("usage = %+v", used)
	}
	record["inputTokens"] = json.Number("1.5")
	if ReportedUsage(Object{"metadata": map[string]any{UsageURI: record}}) != nil {
		t.Fatal("accepted a fraction")
	}
}
