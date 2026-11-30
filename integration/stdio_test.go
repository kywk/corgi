package integration

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"testing"
	"time"
)

const workerToolPrefix = "corgi_worker_"

type stdioSession struct {
	process *process
	input   io.WriteCloser
	encode  *json.Encoder
	lines   <-chan []byte
	id      int
}

func startStdio(t *testing.T, cmd *exec.Cmd) *stdioSession {
	t.Helper()
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = in.Close() })
	out, childOut, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = out.Close() })
	defer childOut.Close()
	cmd.Stdout = childOut
	p := start(t, cmd)
	lines := make(chan []byte)
	go func() {
		defer close(lines)
		scanner := bufio.NewScanner(out)
		scanner.Buffer(make([]byte, 4096), 1<<20)
		for scanner.Scan() {
			select {
			case lines <- []byte(scanner.Text()):
			case <-p.done:
				return
			}
		}
	}()
	m := &stdioSession{process: p, input: in, encode: json.NewEncoder(in), lines: lines}
	const protocol = "2025-11-25"
	init := readJSON[struct {
		Version string `json:"protocolVersion"`
	}](t, m.rpc(t, "initialize", object{
		"protocolVersion": protocol, "capabilities": object{}, "clientInfo": object{"name": "corgi-n6", "version": "1"},
	}))
	expect(t, "MCP protocol", init.Version, protocol)
	if err := m.encode.Encode(object{"jsonrpc": "2.0", "method": "notifications/initialized"}); err != nil {
		t.Fatal(err)
	}
	listed := readJSON[struct{ Tools []struct{ Name string } }](t, m.rpc(t, "tools/list", object{}))
	for _, name := range []string{"check_in", "claim", "status", "call_tool", "finish"} {
		if !slices.ContainsFunc(listed.Tools, func(tool struct{ Name string }) bool { return tool.Name == workerToolPrefix+name }) {
			t.Fatalf("MCP tools/list is missing %s%s", workerToolPrefix, name)
		}
	}
	return m
}

func (m *stdioSession) rpc(t *testing.T, method string, params object) response {
	t.Helper()
	m.id++
	if err := m.encode.Encode(object{"jsonrpc": "2.0", "id": m.id, "method": method, "params": params}); err != nil {
		t.Fatalf("%s request: %v", method, err)
	}
	select {
	case body, ok := <-m.lines:
		if !ok {
			t.Fatalf("bridge closed stdout while handling %s", method)
		}
		msg := readJSON[struct {
			Version string          `json:"jsonrpc"`
			ID      int             `json:"id"`
			Result  json.RawMessage `json:"result"`
			Error   *struct{ Code int }
		}](t, response{body: body})
		if msg.Error != nil {
			t.Fatalf("%s: JSON-RPC error %d", method, msg.Error.Code)
		}
		expect(t, "JSON-RPC version", msg.Version, "2.0")
		expect(t, "JSON-RPC response ID", msg.ID, m.id)
		return response{body: msg.Result}
	case <-time.After(retriesFor):
		t.Fatalf("timed out on MCP %s", method)
		return response{}
	}
}

func (m *stdioSession) call(t *testing.T, name string, args object, code string, retryable bool) response {
	t.Helper()
	r := m.rpc(t, "tools/call", object{"name": workerToolPrefix + name, "arguments": args})
	msg := readJSON[struct {
		IsError    *bool           `json:"isError"`
		Structured json.RawMessage `json:"structuredContent"`
		Content    []struct{ Type, Text string }
	}](t, r)
	structured := readJSON[object](t, response{body: msg.Structured})
	if msg.IsError == nil || structured == nil || len(msg.Content) != 1 || msg.Content[0].Type != "text" {
		t.Fatalf("%s: invalid MCP tool response", name)
	}
	text := readJSON[object](t, response{body: []byte(msg.Content[0].Text)})
	if !reflect.DeepEqual(structured, text) {
		t.Fatalf("%s: text and structured tool results differ", name)
	}
	if *msg.IsError != (code != "") || code != "" && (structured["code"] != code || structured["retryable"] != retryable) {
		t.Fatalf("%s: isError=%t code=%v retryable=%v, want code=%q retryable=%t",
			name, *msg.IsError, structured["code"], structured["retryable"], code, retryable)
	}
	return response{body: msg.Structured}
}

func (m *stdioSession) ok(t *testing.T, name string, args object) response {
	t.Helper()
	return m.call(t, name, args, "", false)
}

func (m *stdioSession) close(t *testing.T) {
	t.Helper()
	if err := m.input.Close(); err != nil {
		t.Fatal(err)
	}
	m.process.wait(t)
}
