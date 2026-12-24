package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/whippet/corgi/internal/scheduler/outbound"
)

func fullReport() map[string]any {
	return map[string]any{"modelProfile": "sonnet", "inputTokens": 50, "outputTokens": 20, "estimatedCost": "0.0125", "currency": "USD",
		"attemptId": "forged-attempt", "leak": "UPSTREAM-RAW"}
}

func extensionMetadata(task map[string]any, uri string) (map[string]any, bool) {
	md, _ := task["metadata"].(map[string]any)
	value, present := md[uri]
	out, _ := value.(map[string]any)
	return out, present
}

func (f consumerFixture) attempt(taskID string) (id string) {
	f.t.Helper()
	err := f.g.pool.QueryRow(f.t.Context(), `SELECT attempt_id FROM scheduler_task_attempts WHERE task_id=$1 ORDER BY created_at DESC,attempt_id LIMIT 1`, taskID).Scan(&id)
	if err != nil {
		f.t.Fatal(err)
	}
	return id
}

// wantUsage compares the delivered object with the ledger content, key by key,
// so that an omitted field is told apart from a zero.
func (f consumerFixture) wantUsage(task map[string]any, want map[string]any) {
	f.t.Helper()
	got, present := extensionMetadata(task, usageURI)
	if want == nil {
		if present {
			f.t.Fatalf("usage must be omitted: %+v", got)
		}
		return
	}
	want["attemptId"] = f.attempt(task["id"].(string))
	if !present || !reflect.DeepEqual(got, want) {
		f.t.Fatalf("usage = %#v, want %#v", got, want)
	}
}

// reported is one outbound task that completed with the given report.
func (f consumerFixture) reported(w worker, messageID string, usage any) string {
	f.t.Helper()
	task := f.send("node", messageID, "")
	p, _ := w.request()
	w.complete(p, usage)
	return task["id"].(string)
}

func ledgerContent() map[string]any {
	return map[string]any{"modelProfile": "sonnet", "inputTokens": 50.0, "outputTokens": 20.0, "estimatedCost": "0.0125", "currency": "USD"}
}

func TestUsageNegotiation(t *testing.T) {
	f := newConsumerFixture(t)
	_, w := f.outbound("node", "worker")
	id := f.reported(w, "m1", fullReport())
	path := "agents/node/http/v1/tasks/" + id

	plain := f.do(consumerRequest{method: "GET", path: path})
	f.wantUsage(plain.json(t), nil)
	if plain.echoes(usageURI) != 0 || strings.Contains(string(plain.body), "usage") {
		t.Fatalf("not negotiated: %v %s", plain.header, plain.body)
	}
	// Without a ledger table only a caller that negotiated usage may notice.
	f.exec(`ALTER TABLE billing_cost_ledger RENAME TO hidden_ledger`)
	if res := f.do(consumerRequest{method: "GET", path: path, ext: receiptURI}); res.status != 200 {
		t.Fatalf("the ledger was read without negotiation: %d %s", res.status, res.body)
	}
	if res := f.do(consumerRequest{method: "GET", path: "agents/node/http/v1/tasks", ext: receiptURI}); res.status != 200 {
		t.Fatalf("list read the ledger without negotiation: %d %s", res.status, res.body)
	}
	f.exec(`ALTER TABLE hidden_ledger RENAME TO billing_cost_ledger`)

	for _, ext := range []string{usageURI, receiptURI + ", " + usageURI + "," + usageURI} {
		res := f.do(consumerRequest{method: "GET", path: path, ext: ext})
		if res.echoes(usageURI) != 1 || strings.Contains(string(res.body), "UPSTREAM-RAW") || strings.Contains(string(res.body), "forged-attempt") {
			t.Fatalf("negotiated %q: %v %s", ext, res.header, res.body)
		}
		f.wantUsage(res.json(t), ledgerContent())
	}
	none := f.reported(w, "m2", nil)
	res := f.do(consumerRequest{method: "GET", path: "agents/node/http/v1/tasks/" + none, ext: usageURI})
	if res.echoes(usageURI) != 1 || res.json(t)["status"].(map[string]any)["state"] != "TASK_STATE_COMPLETED" {
		t.Fatalf("task without a record: %v %s", res.header, res.body)
	}
	f.wantUsage(res.json(t), nil)
}

func TestUsageCard(t *testing.T) {
	f := newConsumerFixture(t)
	f.outbound("node", "worker")
	for _, path := range []string{".well-known/agent-card.json", "http/v1/card"} {
		card := f.do(consumerRequest{method: "GET", path: "agents/node/" + path}).json(t)
		declared := 0
		for _, item := range card["capabilities"].(map[string]any)["extensions"].([]any) {
			if ext := item.(map[string]any); ext["uri"] == usageURI {
				declared++
				if ext["required"] == true {
					t.Fatal("usage must stay optional")
				}
			}
		}
		if declared != 1 || len(card["signatures"].([]any)) == 0 {
			t.Fatalf("%s declares usage %d times", path, declared)
		}
	}
}

func TestUsageUnreportedIsNotZero(t *testing.T) {
	f := newConsumerFixture(t)
	_, w := f.outbound("node", "worker")
	cases := []struct {
		name         string
		report, want map[string]any
	}{
		{"cost-only", map[string]any{"estimatedCost": "0.5", "currency": "USD"}, map[string]any{"estimatedCost": "0.5", "currency": "USD"}},
		{"zero", map[string]any{"inputTokens": 0, "outputTokens": 0, "estimatedCost": "0", "currency": "USD"},
			map[string]any{"inputTokens": 0.0, "outputTokens": 0.0, "estimatedCost": "0", "currency": "USD"}},
		{"input-zero", map[string]any{"inputTokens": 0, "estimatedCost": "1", "currency": "TWD"},
			map[string]any{"inputTokens": 0.0, "estimatedCost": "1", "currency": "TWD"}},
		{"output-only", map[string]any{"outputTokens": 7, "estimatedCost": "1", "currency": "USD", "modelProfile": "m"},
			map[string]any{"outputTokens": 7.0, "estimatedCost": "1", "currency": "USD", "modelProfile": "m"}},
	}
	ids := map[string]string{}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g := consumerFixture{f.withT(t)}
			ids[c.name] = g.reported(w, c.name, c.report)
			g.wantUsage(g.get("node", ids[c.name], usageURI), c.want)
		})
	}
	null := `SELECT count(*) FROM billing_cost_ledger WHERE task_id=$1 AND input_tokens IS NULL AND output_tokens IS NULL`
	if f.count(null, ids["cost-only"]) != 1 || f.count(null, ids["zero"]) != 0 {
		t.Fatal("the ledger must keep unreported tokens as NULL and reported zero as 0")
	}
	// The admin API keeps showing 0 for both.
	entries := map[string]map[string]any{}
	for _, item := range f.author.call("GET", "/v1/admin/costs?workspaceId=w&projectId="+projectID, "", 200)["entries"].([]any) {
		e := item.(map[string]any)
		entries[e["taskId"].(string)] = e
	}
	for _, field := range []string{"inputTokens", "outputTokens"} {
		unreported, zero := entries[ids["cost-only"]][field], entries[ids["zero"]][field]
		if !reflect.DeepEqual(unreported, zero) || unreported != "0" && unreported != 0.0 {
			t.Fatalf("admin %s: unreported %#v, zero %#v", field, unreported, zero)
		}
	}
}

func TestUsageInvalidReports(t *testing.T) {
	f := newConsumerFixture(t)
	_, w := f.outbound("node", "worker")
	for name, report := range map[string]any{
		"negative":    map[string]any{"inputTokens": -1, "estimatedCost": "1", "currency": "USD"},
		"fraction":    map[string]any{"inputTokens": 1.5, "estimatedCost": "1", "currency": "USD"},
		"no-currency": map[string]any{"estimatedCost": "1"},
		"no-cost":     map[string]any{"currency": "USD"},
		"number-cost": map[string]any{"estimatedCost": 1, "currency": "USD"},
		"bad-cost":    map[string]any{"estimatedCost": "-1", "currency": "USD"},
		"not-object":  "lots",
	} {
		id := f.reported(w, name, report)
		task := f.get("node", id, usageURI)
		if state := task["status"].(map[string]any)["state"]; state != "TASK_STATE_COMPLETED" {
			t.Fatalf("%s: %s", name, state)
		}
		f.wantUsage(task, nil)
		if n := f.count(`SELECT count(*) FROM billing_cost_ledger WHERE task_id=$1`, id); n != 0 {
			t.Fatalf("%s: %d ledger rows", name, n)
		}
	}
	for _, state := range []string{"failed", "canceled"} {
		task := f.send("node", state, "")
		p, _ := w.request()
		w.emit(p, outbound.A2AEventPayload{Status: &outbound.EventStatus{State: state}, Metadata: map[string]any{usageURI: fullReport()}})
		id := task["id"].(string)
		f.wantUsage(f.get("node", id, usageURI), nil)
		if n := f.count(`SELECT count(*) FROM billing_cost_ledger WHERE task_id=$1`, id); n != 0 {
			t.Fatalf("%s entered the ledger", state)
		}
	}
}

func TestUsageReportLocations(t *testing.T) { // status message and artifact metadata
	f := newConsumerFixture(t)
	_, w := f.outbound("node", "worker")
	usage := `{"` + usageURI + `":{"estimatedCost":"0.25","currency":"USD","leak":"UPSTREAM-RAW"}}`
	for name, ev := range map[string]string{
		"message":  `{"status":{"state":"completed","message":{"messageId":"r","role":"ROLE_AGENT","parts":[{"text":"ok"}],"metadata":` + usage + `}}}`,
		"artifact": `{"status":{"state":"completed"},"artifacts":[{"artifactId":"a","parts":[{"data":{"ok":1}}],"metadata":` + usage + `}]}`,
	} {
		task := f.send("node", name, "")
		p, _ := w.request()
		var event outbound.A2AEventPayload
		if err := json.Unmarshal([]byte(ev), &event); err != nil {
			t.Fatal(err)
		}
		w.emit(p, event)
		got := f.get("node", task["id"].(string), usageURI)
		f.wantUsage(got, map[string]any{"estimatedCost": "0.25", "currency": "USD"})
		if raw, _ := json.Marshal(got); strings.Contains(string(raw), "UPSTREAM-RAW") {
			t.Fatalf("%s: raw upstream value delivered: %s", name, raw)
		}
	}
}

func TestUsageOwnershipAndAttempts(t *testing.T) {
	f := newConsumerFixture(t)
	_, w := f.outbound("node", "worker")
	id := f.reported(w, "m1", fullReport())

	// Rows from another source never replace the report.
	f.exec(`INSERT INTO billing_cost_ledger(entry_id,workspace_id,project_id,task_id,attempt_id,amount,currency,source)
 SELECT 'manual',workspace_id,project_id,task_id,attempt_id,999,'XXX','manual' FROM billing_cost_ledger WHERE task_id=$1`, id)
	f.wantUsage(f.get("node", id, usageURI), ledgerContent())
	// Without a report, a row from another source is not usage.
	bare := f.reported(w, "bare", nil)
	f.exec(`INSERT INTO billing_cost_ledger(entry_id,workspace_id,project_id,task_id,attempt_id,amount,currency,source)
 SELECT 'manual-bare',workspace_id,project_id,task_id,attempt_id,999,'XXX','manual' FROM scheduler_task_attempts WHERE task_id=$1`, bare)
	f.wantUsage(f.get("node", bare, usageURI), nil)

	other := f.key("ac_other", "other-key")
	res := f.do(consumerRequest{method: "GET", path: "agents/node/http/v1/tasks/" + id, key: other, ext: usageURI})
	if res.status == 200 || strings.Contains(string(res.body), "0.0125") {
		t.Fatalf("another client: %d %s", res.status, res.body)
	}
	list := f.do(consumerRequest{method: "GET", path: "agents/node/http/v1/tasks", key: other, ext: usageURI}).json(t)
	if tasks, _ := list["tasks"].([]any); len(tasks) != 0 {
		t.Fatalf("another client lists %+v", tasks)
	}

	// The latest attempt has no record: an older attempt's usage is not shown.
	q := f.send("node", "m2", "")
	first, _ := w.request()
	w.emit(first, outbound.A2AEventPayload{Status: &outbound.EventStatus{State: "input-required"}})
	f.exec(`INSERT INTO billing_cost_ledger(entry_id,workspace_id,project_id,task_id,attempt_id,amount,currency,source)
 VALUES('old','w',$1,$2,$3,7,'USD','usage_ext')`, projectID, first.TaskID, first.AttemptID)
	f.do(consumerRequest{method: "POST", path: "agents/node/http/v1/message:send", body: sendBody("m2-reply", replyFields(q))}).json(t)
	second, _ := w.request()
	w.complete(second, nil)
	f.wantUsage(f.get("node", q["id"].(string), usageURI), nil)

	// With its own record the latest attempt wins.
	q = f.send("node", "m3", "")
	first, _ = w.request()
	w.emit(first, outbound.A2AEventPayload{Status: &outbound.EventStatus{State: "input-required"}})
	f.exec(`INSERT INTO billing_cost_ledger(entry_id,workspace_id,project_id,task_id,attempt_id,amount,currency,source)
 VALUES('old3','w',$1,$2,$3,7,'USD','usage_ext')`, projectID, first.TaskID, first.AttemptID)
	f.do(consumerRequest{method: "POST", path: "agents/node/http/v1/message:send", body: sendBody("m3-reply", replyFields(q))}).json(t)
	second, _ = w.request()
	w.complete(second, fullReport())
	f.wantUsage(f.get("node", q["id"].(string), usageURI), ledgerContent())
}
