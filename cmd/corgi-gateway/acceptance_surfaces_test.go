package main

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/scheduler/outbound"
)

// open starts a streaming request and returns once the Gateway answered.
func (f acc) open(r accReq) *http.Response {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(f.t.Context(), 30*time.Second)
	f.t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, "POST", f.srv.URL+"/v1/projects/"+projectID+"/"+r.path, strings.NewReader(r.body))
	if err != nil {
		f.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+f.apiKey)
	req.Header.Set("A2A-Version", "1.0")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("A2A-Extensions", r.ext)
	resp, err := f.srv.Client().Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

func accEvents(t *testing.T, resp *http.Response) []any {
	t.Helper()
	var out []any
	lines := bufio.NewScanner(resp.Body)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		if data, ok := strings.CutPrefix(lines.Text(), "data:"); ok {
			var v any
			if err := json.Unmarshal([]byte(data), &v); err != nil {
				t.Fatalf("event: %s", data)
			}
			out = append(out, v)
		}
	}
	if resp.StatusCode != 200 || len(out) == 0 {
		t.Fatalf("stream %d %v", resp.StatusCode, lines.Err())
	}
	return out
}

// accWalk visits every object in a decoded answer.
func accWalk(v any, visit func(map[string]any)) {
	switch x := v.(type) {
	case map[string]any:
		visit(x)
		for _, item := range x {
			accWalk(item, visit)
		}
	case []any:
		for _, item := range x {
			accWalk(item, visit)
		}
	}
}

// wantDelivered checks one answer: each occurrence of the key holds the ledger
// content, and a completed Task or status event carries it in its metadata.
func wantDelivered(t *testing.T, label string, answer any, want map[string]any) {
	t.Helper()
	terminal := false
	accWalk(answer, func(node map[string]any) {
		if value, ok := node[accUsage]; ok {
			got, _ := value.(map[string]any)
			content := map[string]any{}
			for k, v := range got {
				if k != "attemptId" {
					content[k] = v
				}
			}
			if want == nil || got["attemptId"] == nil || !reflect.DeepEqual(content, want) {
				t.Errorf("%s: delivered %#v, want %#v", label, value, want)
			}
		}
		if status, _ := node["status"].(map[string]any); status["state"] == "TASK_STATE_COMPLETED" {
			md, _ := node["metadata"].(map[string]any)
			terminal = terminal || md[accUsage] != nil
		}
	})
	if raw, _ := json.Marshal(answer); strings.Contains(string(raw), "UPSTREAM-RAW") {
		t.Errorf("%s: upstream value passed through: %s", label, raw)
	}
	if want != nil && !terminal {
		raw, _ := json.Marshal(answer)
		t.Errorf("%s: the completed result has no usage: %s", label, raw)
	}
}

func accRPC(method string, params any) string {
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	return string(body)
}

// queries reads one finished task through every query surface.
func (f acc) queries(alias, id, messageID string, want map[string]any) {
	f.t.Helper()
	rest := "agents/" + alias + "/http/v1/tasks"
	rpc := "agents/" + alias + "/a2a"
	for label, r := range map[string]accReq{
		"get": {method: "GET", path: rest + "/" + id}, "list": {method: "GET", path: rest},
		"list+artifacts": {method: "GET", path: rest + "?includeArtifacts=true"},
		"rpc get":        {method: "POST", path: rpc, body: accRPC("GetTask", map[string]any{"id": id})},
		"rpc list":       {method: "POST", path: rpc, body: accRPC("ListTasks", map[string]any{})},
	} {
		r.ext = accUsage
		res := f.do(r)
		if res.echoes(accUsage) != 1 {
			f.t.Errorf("%s: echo %v", label, res.header)
		}
		wantDelivered(f.t, alias+" "+label, res.json(f.t), want)
	}
	if messageID != "" {
		res := f.lookup(accReq{ext: accUsage}, alias, messageID)
		if res.header.Get("Corgi-Lookup") != "found" || res.echoes(accUsage) != 1 {
			f.t.Errorf("lookup: %d %v %s", res.status, res.header, res.body)
		}
		wantDelivered(f.t, alias+" after lookup", f.get(alias, id, accUsage), want)
	}
}

func TestAcceptanceUsageOutboundSurfaces(t *testing.T) { // A6
	f := newAcc(t)
	_, w := f.outbound("node", "worker")
	finish := func() {
		p, _ := w.request()
		w.complete(p, accFullUsage())
	}
	id := f.send("node", "queried", "")["id"].(string)
	finish()
	f.queries("node", id, "queried", accContent())

	blocking := `{"message":{"messageId":"MID","role":"ROLE_USER","parts":[{"data":{}}]}}`
	for label, r := range map[string]accReq{
		"send":     {method: "POST", path: "agents/node/http/v1/message:send", body: blocking},
		"rpc send": {method: "POST", path: "agents/node/a2a", body: accRPC("SendMessage", json.RawMessage(blocking))},
	} {
		r.ext, r.body = accUsage, strings.Replace(r.body, "MID", label, 1)
		done := make(chan accRes, 1)
		go func() {
			defer close(done)
			done <- f.do(r)
		}()
		finish()
		res := <-done
		wantDelivered(t, label, res.json(t), accContent())
	}

	for label, r := range map[string]accReq{
		"stream":     {path: "agents/node/http/v1/message:stream", body: blocking},
		"rpc stream": {path: "agents/node/a2a", body: accRPC("SendStreamingMessage", json.RawMessage(blocking))},
	} {
		r.ext, r.body = accUsage, strings.Replace(r.body, "MID", label, 1)
		resp := f.open(r)
		if (accRes{header: resp.Header}).echoes(accUsage) != 1 {
			t.Errorf("%s: echo %v", label, resp.Header)
		}
		finish()
		wantDelivered(t, label, accEvents(t, resp), accContent())
	}

	for i, r := range []accReq{{path: "agents/node/http/v1/tasks/ID:subscribe", body: `{}`}, {path: "agents/node/a2a"}} {
		task := f.send("node", "sub"+string(rune('a'+i)), "")["id"].(string)
		p, _ := w.request()
		w.emit(p, outbound.A2AEventPayload{Status: &outbound.EventStatus{State: "working"}, Metadata: map[string]any{accUsage: accFullUsage()}})
		r.ext, r.path = accUsage, strings.Replace(r.path, "ID", task, 1)
		if r.body == "" {
			r.body = accRPC("SubscribeToTask", map[string]any{"id": task})
		}
		resp := f.open(r)
		w.complete(p, accFullUsage())
		wantDelivered(t, r.path, accEvents(t, resp), accContent())
	}
}

func accLedgerTrigger(f acc, body string) {
	f.t.Helper()
	f.exec(`CREATE FUNCTION acc_ledger() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN ` + body + ` RETURN NEW; END $$;
 CREATE TRIGGER acc_ledger BEFORE INSERT ON billing_cost_ledger FOR EACH ROW EXECUTE FUNCTION acc_ledger()`)
}

// observe polls until a completed task appears and returns that first sight.
func (f acc) observe(r accReq) map[string]any {
	f.t.Helper()
	for range 400 {
		var first map[string]any
		accWalk(f.do(r).json(f.t), func(node map[string]any) {
			if status, _ := node["status"].(map[string]any); status["state"] == "TASK_STATE_COMPLETED" {
				first = node
			}
		})
		if first != nil {
			return first
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.t.Fatal("the task never completed")
	return nil
}

func TestAcceptanceUsageVisibleWithCompletion(t *testing.T) { // A5
	f := newAcc(t)
	_, w := f.outbound("node", "worker")
	up := newAccUpstream(t)
	f.direct("remote", up)
	accLedgerTrigger(f, `PERFORM pg_sleep(1);`)

	id := f.send("node", "m1", "")["id"].(string)
	p, _ := w.request()
	sent := make(chan struct{})
	go func() {
		defer close(sent)
		w.complete(p, accFullUsage())
	}()
	wantDelivered(t, "outbound first sight", f.observe(accReq{method: "GET", path: "agents/node/http/v1/tasks/" + id, ext: accUsage}), accContent())
	<-sent

	up.set(accFullUsage())
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.send("remote", "m2", accUsage)
	}()
	wantDelivered(t, "direct first sight", f.observe(accReq{method: "GET", path: "agents/remote/http/v1/tasks", ext: accUsage}), accContent())
	<-done
}

func TestAcceptanceUsageLedgerFailure(t *testing.T) { // A5
	f := newAcc(t)
	_, w := f.outbound("node", "worker")
	up := newAccUpstream(t)
	f.direct("remote", up)
	accLedgerTrigger(f, `RAISE EXCEPTION 'ledger unavailable';`)

	id := f.send("node", "m1", "")["id"].(string)
	p, _ := w.request()
	w.complete(p, accFullUsage())
	up.set(accFullUsage())
	direct := f.send("remote", "m2", accUsage)["id"].(string)
	stream := f.open(accReq{path: "agents/remote/http/v1/message:stream", ext: accUsage, body: accMessage("m3", "")})
	wantDelivered(t, "stream without ledger", accEvents(t, stream), nil)
	for alias, task := range map[string]string{"node": id, "remote": direct} {
		got := f.get(alias, task, accUsage+", "+accReceipt)
		md, _ := got["metadata"].(map[string]any)
		if got["status"].(map[string]any)["state"] != "TASK_STATE_COMPLETED" || got["artifacts"] == nil || md[accReceipt] == nil {
			t.Fatalf("%s: completion was lost: %+v", alias, got)
		}
		f.wantUsage(got, nil)
	}
}

func TestAcceptanceUsageDirect(t *testing.T) { // A2, A3, A6
	f := newAcc(t)
	up := newAccUpstream(t)
	f.direct("remote", up)

	up.set(accFullUsage())
	id := f.send("remote", "m1", accUsage)["id"].(string)
	f.queries("remote", id, "", accContent())
	f.wantUsage(f.get("remote", id, ""), nil)

	up.set(map[string]any{"estimatedCost": "2", "currency": "USD"})
	for label, ext := range map[string]string{"send": accUsage, "rpc": accUsage} {
		body := accRPC("SendMessage", json.RawMessage(`{"message":{"messageId":"`+label+`x","role":"ROLE_USER","parts":[{"data":{}}]}}`))
		path := "agents/remote/a2a"
		if label == "send" {
			path, body = "agents/remote/http/v1/message:send", accMessage(label, "")
		}
		wantDelivered(t, "direct "+label, f.do(accReq{method: "POST", path: path, ext: ext, body: body}).json(t), map[string]any{"estimatedCost": "2", "currency": "USD"})
	}
	if n := f.count(`SELECT count(*) FROM billing_cost_ledger WHERE input_tokens IS NULL AND output_tokens IS NULL`); n != 2 {
		t.Fatalf("direct NULL rows = %d", n)
	}
}

// Every upstream event carries its own raw value. Only ledger content may pass.
func TestAcceptanceUsageDirectStream(t *testing.T) { // A6
	f := newAcc(t)
	up := newAccUpstream(t)
	f.direct("remote", up)
	invalid := accFullUsage()
	invalid["inputTokens"] = -1
	for name, c := range map[string]struct {
		report, want map[string]any
		finalTask    bool
	}{
		"status-final":  {report: accFullUsage(), want: accContent()},
		"task-final":    {report: accFullUsage(), want: accContent(), finalTask: true},
		"invalid":       {report: invalid},
		"invalid-whole": {report: invalid, finalTask: true},
	} {
		for _, rpc := range []bool{false, true} {
			up.set(c.report)
			up.finalTask(c.finalTask)
			r := accReq{path: "agents/remote/http/v1/message:stream", ext: accUsage, body: accMessage(name, "")}
			if rpc {
				r.path, r.body = "agents/remote/a2a", accRPC("SendStreamingMessage",
					json.RawMessage(`{"message":{"messageId":"`+name+`-rpc","role":"ROLE_USER","parts":[{"data":{}}]}}`))
			}
			wantDelivered(t, name+" "+r.path, accEvents(t, f.open(r)), c.want)
		}
	}
}
