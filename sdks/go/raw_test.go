package corgi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func a2aServer(t *testing.T, reply func(w http.ResponseWriter, call string)) (*Client, Agent) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("A2A-Extensions") != ReceiptURI+", "+ResourcesURI+", "+UsageURI || r.Header.Get("Authorization") != "Bearer token" {
			t.Error("missing headers")
		}
		body, _ := io.ReadAll(r.Body)
		reply(w, r.Method+" "+strings.TrimPrefix(r.URL.Path, "/v1/projects/p/agents/a/http/v1/")+" "+strings.TrimSpace(string(body)))
	}))
	t.Cleanup(server.Close)
	return NewClient(server.URL, "token"), Agent{Alias: "a", CardURL: server.URL + "/v1/projects/p/agents/a/.well-known/agent-card.json"}
}

func TestRawKeepsReceiptBytes(t *testing.T) {
	e := readEvidence(t)
	var response, call string
	c, a := a2aServer(t, func(w http.ResponseWriter, got string) {
		call = got
		io.WriteString(w, response)
	})
	ctx := context.Background()
	for _, test := range []struct {
		call, response string
		send           func() (json.RawMessage, error)
	}{
		{`POST message:send {"message":{}}`, `{"task":` + e.Task + "}\n", func() (json.RawMessage, error) { return c.SendMessageRaw(ctx, a, Object{"message": Object{}}) }},
		{`GET tasks/t `, " " + e.Task, func() (json.RawMessage, error) { return c.GetTaskRaw(ctx, a, "t") }},
		{`POST tasks/t:cancel {}`, e.Task, func() (json.RawMessage, error) { return c.CancelTaskRaw(ctx, a, "t") }},
	} {
		response = test.response
		raw, err := test.send()
		if err != nil || string(raw) != response || call != test.call {
			t.Fatal(call, string(raw), err)
		}
		output, err := OutputData(raw)
		if err != nil || len(output) != 1 || string(output[0]) != e.Output {
			t.Fatal(output, err)
		}
		var task Object
		if err := json.Unmarshal([]byte(e.Task), &task); err != nil {
			t.Fatal(err)
		}
		receipt := Object(task["metadata"].(map[string]any)[ReceiptURI].(map[string]any))
		if !VerifyReceipt(receipt, e.JWKS, "t", output[0]) {
			t.Fatal("receipt does not match the raw output")
		}
	}
	// The parsing methods still return float64.
	if task, err := c.GetTask(ctx, a, "t"); err != nil || task["artifacts"].([]any)[0].(map[string]any)["parts"].([]any)[0].(map[string]any)["data"].(map[string]any)["price"] != 1.0 {
		t.Fatal(task, err)
	}
}

func TestRawRejectsInvalidJSON(t *testing.T) {
	var response string
	status := 200
	c, a := a2aServer(t, func(w http.ResponseWriter, _ string) {
		w.WriteHeader(status)
		io.WriteString(w, response)
	})
	for _, response = range []string{"", "{", "{} {}", "\ufeff{}", "{\"a\":\"\xff\"}"} {
		if raw, err := c.GetTaskRaw(context.Background(), a, "t"); err == nil {
			t.Errorf("accepted %q as %q", response, raw)
		}
	}
	status, response = 403, `{"title":"Denied"}`
	var problem *ProblemDetail
	if _, err := c.GetTaskRaw(context.Background(), a, "t"); !errors.As(err, &problem) || problem.Title != "Denied" {
		t.Fatal(err)
	}
}

func TestNextRaw(t *testing.T) {
	c, a := a2aServer(t, func(w http.ResponseWriter, _ string) {
		io.WriteString(w, "\ufeffdata: {\"n\": 1.00,\r\ndata: \"s\":\"甲\"}\r\n\r\n: ping\n\ndata: {\"n\":2}\n\ndata: {\n\ndata: \"\xff\"\n\ndata: 9007199254740993\n\n")
	})
	stream, err := c.StreamMessage(context.Background(), a, Object{})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if raw, err := stream.NextRaw(); err != nil || string(raw) != "{\"n\": 1.00,\n\"s\":\"甲\"}" {
		t.Fatal(string(raw), err)
	}
	if event, err := stream.Next(); err != nil || event["n"] != 2.0 {
		t.Fatal(event, err)
	}
	for range 2 {
		if raw, err := stream.NextRaw(); err == nil || err == io.EOF {
			t.Fatal(string(raw), err)
		}
	}
	if raw, err := stream.NextRaw(); err != nil || string(raw) != "9007199254740993" {
		t.Fatal(string(raw), err)
	}
	if _, err := stream.NextRaw(); err != io.EOF {
		t.Fatal(err)
	}
}

func TestOutputData(t *testing.T) {
	const artifacts = ` [ {"parts" : [{"data":1.00 }, {"text":"\"data\":0"},{ "d\u0061ta":{"data":[1E+2,"]"]}}]},{"parts":[{"data":null},{"data":"é\u00e9"}]},{}, {"parts":null}] `
	want := []string{`1.00`, `{"data":[1E+2,"]"]}`, `null`, `"é\u00e9"`}
	for raw, want := range map[string][]string{
		`{"artifacts":` + artifacts + `}`:                                            want,
		" {\"task\" : {\"artifacts\":" + artifacts + "}}\n":                          want,
		`{"artifactUpdate":{"artifact":{"parts":[{"data":-0.0}]},"lastChunk":true}}`: {`-0.0`},
		`{"artifacts":[{"parts":[{"data":1,"data":2}]}]}`:                            {`2`},
		`{"artifacts":[{"parts":[{"Data":1}]}]}`:                                     {},
		`{}`:                                                                         {},
		`{"artifacts":null}`:                                                         {},
		`{"artifacts":[null]}`:                                                       {},
		`{"task":null}`:                                                              {},
		`{"artifactUpdate":{}}`:                                                      {},
		`{"statusUpdate":{"taskId":"t"}}`:                                            {},
	} {
		output, err := OutputData([]byte(raw))
		if err != nil || output == nil || !bytes.Equal(bytes.Join(asBytes(output), []byte("|")), []byte(strings.Join(want, "|"))) || len(output) != len(want) {
			t.Errorf("%s: %q %v", raw, output, err)
		}
	}
	for _, raw := range []string{``, `null`, `[]`, `1`, `{`, `{} {}`, "{\"a\":\"\xff\"}", "\ufeff{}", `{"artifacts":{}}`, `{"artifacts":[1]}`, `{"task":[]}`, `{"artifacts":[{"parts":"x"}]}`, `{"artifactUpdate":{"artifact":[]}}`} {
		if output, err := OutputData([]byte(raw)); err == nil {
			t.Errorf("accepted %q as %q", raw, output)
		}
	}
}

func asBytes(values []json.RawMessage) (out [][]byte) {
	for _, value := range values {
		out = append(out, value)
	}
	return out
}
