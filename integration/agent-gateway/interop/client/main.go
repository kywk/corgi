// Exercise the public A2A and MCP bindings using only the standard library.
package main

import (
	"bytes"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

type object = map[string]any

func messageID() string {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		log.Fatal(err)
	}
	return fmt.Sprintf("%x", id)
}

type task struct {
	ID        string
	Status    struct{ State string }
	Artifacts []struct{ Parts []struct{ Data object } }
}
type result struct {
	Task              task
	Tools             []struct{ Name string }
	StructuredContent object
	IsError           bool
}
type envelope struct {
	JSONRPC string
	ID      int
	Error   *struct{ Code int }
	Result  json.RawMessage
}

const version = "2026-07-28"

var input = object{"text": "hello"}
var client = http.Client{Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func check(ok bool, label string) {
	if !ok {
		log.Fatal(label)
	}
}
func decode(data []byte, v any) {
	if err := json.Unmarshal(data, v); err != nil {
		log.Fatal(err)
	}
}

func request(endpoint, token string, body object, headers map[string]string, status int, out any) {
	method := "GET"
	var payload []byte
	if body != nil {
		method = "POST"
		payload, _ = json.Marshal(body)
	}
	req, err := http.NewRequest(method, endpoint, bytes.NewReader(payload))
	check(err == nil, "invalid URL")
	req.Header.Set("Authorization", "Bearer "+token)
	mime := "application/json"
	if headers == nil {
		mime = "application/a2a+json"
		req.Header.Set("A2A-Version", "1.0")
	}
	req.Header.Set("Content-Type", mime)
	req.Header.Set("Accept", mime)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := client.Do(req)
	if err != nil {
		log.Fatal(err)
	}
	defer res.Body.Close()
	check(res.StatusCode == status, fmt.Sprintf("HTTP %d, expected %d", res.StatusCode, status))
	if out == nil {
		return
	}
	data, err := io.ReadAll(res.Body)
	check(err == nil, "response read failed")
	if strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		for _, event := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n\n") {
			var lines []string
			for _, line := range strings.Split(event, "\n") {
				if part, ok := strings.CutPrefix(line, "data:"); ok {
					lines = append(lines, part)
				}
			}
			raw := strings.TrimSpace(strings.Join(lines, "\n"))
			if raw == "" {
				continue
			}
			var msg envelope
			decode([]byte(raw), &msg)
			if msg.ID == 1 {
				decode([]byte(raw), out)
				return
			}
		}
		log.Fatal("missing SSE response")
	}
	decode(data, out)
}

func rpc(endpoint, token, method string, params object, code int) json.RawMessage {
	headers := map[string]string{"A2A-Version": "1.0"}
	if strings.HasPrefix(method, "tools/") {
		headers = map[string]string{"Mcp-Method": method, "MCP-Protocol-Version": version, "Accept": "application/json, text/event-stream"}
		if name, ok := params["name"].(string); ok {
			headers["Mcp-Name"] = name
		}
		params["_meta"] = object{"io.modelcontextprotocol/protocolVersion": version,
			"io.modelcontextprotocol/clientInfo":         object{"name": "interop", "version": "1"},
			"io.modelcontextprotocol/clientCapabilities": object{}}
	}
	var reply envelope
	status := http.StatusOK
	if code == -32602 && strings.HasPrefix(method, "tools/") {
		status = http.StatusBadRequest
	}
	request(endpoint, token, object{"jsonrpc": "2.0", "id": 1, "method": method, "params": params}, headers, status, &reply)
	check(reply.JSONRPC == "2.0" && reply.ID == 1, method)
	if code != 0 {
		check(reply.Result == nil && reply.Error != nil && reply.Error.Code == code, method)
	} else {
		check(reply.Error == nil && reply.Result != nil, method)
	}
	return reply.Result
}

func send() object {
	return object{"message": object{"messageId": messageID(), "role": "ROLE_USER", "parts": []object{{"data": input}}}}
}
func echo(data object) bool { return len(data) == 1 && data["result"] == "hello" }
func verify(t task, id string) {
	check(id != "" && t.ID == id && t.Status.State == "TASK_STATE_COMPLETED" &&
		len(t.Artifacts) == 1 && len(t.Artifacts[0].Parts) == 1 && echo(t.Artifacts[0].Parts[0].Data), "echo task")
}
func discover(card, token string) string {
	var doc struct {
		SupportedInterfaces []struct{ ProtocolBinding, ProtocolVersion, URL string }
	}
	request(card, token, nil, map[string]string{}, 200, &doc)
	source, err := url.Parse(card)
	check(err == nil, "invalid card URL")
	for _, i := range doc.SupportedInterfaces {
		if i.ProtocolBinding == "JSONRPC" && i.ProtocolVersion == "1.0" {
			u, err := url.Parse(i.URL)
			check(err == nil && u.Scheme == source.Scheme && u.Host == source.Host && u.User == nil, "untrusted card endpoint")
			return i.URL
		}
	}
	log.Fatal("missing JSONRPC")
	return ""
}

func main() {
	// macOS uses the system keychain and does not load SSL_CERT_FILE.
	if path := os.Getenv("SSL_CERT_FILE"); path != "" {
		certs, err := os.ReadFile(path)
		roots := x509.NewCertPool()
		check(err == nil && roots.AppendCertsFromPEM(certs), "invalid SSL_CERT_FILE")
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.TLSClientConfig = &tls.Config{RootCAs: roots}
		client.Transport = transport
	}
	base := strings.TrimRight(os.Getenv("HTTP_URL"), "/")
	web, card, mcp := os.Getenv("WEB_TOKEN"), os.Getenv("CARD_URL"), os.Getenv("MCP_URL")
	var sent result
	request(base+"/message:send", web, send(), nil, 200, &sent)
	webID := sent.Task.ID
	var owned task
	request(base+"/tasks/"+url.PathEscape(webID), web, nil, nil, 200, &owned)
	verify(owned, webID)
	fmt.Println("PASS go web HTTP+JSON")
	for _, role := range []string{"SERVICE_TOKEN", "DELEGATED_TOKEN"} {
		token := os.Getenv(role)
		endpoint := discover(card, token)
		var agent result
		decode(rpc(endpoint, token, "SendMessage", send(), 0), &agent)
		id := agent.Task.ID
		var got task
		decode(rpc(endpoint, token, "GetTask", object{"id": id}, 0), &got)
		verify(got, id)
		rpc(endpoint, token, "GetTask", object{"id": webID}, -32001)
		request(base+"/tasks/"+url.PathEscape(id), web, nil, nil, 404, nil)
		fmt.Println("PASS go", role, "JSONRPC + isolation")
		var list, call result
		decode(rpc(mcp, token, "tools/list", object{}, 0), &list)
		found := false
		for _, tool := range list.Tools {
			if tool.Name == "echo" {
				found = true
			}
		}
		check(found, "missing echo")
		decode(rpc(mcp, token, "tools/call", object{"name": "echo", "arguments": input}, 0), &call)
		check(!call.IsError && echo(call.StructuredContent), "MCP result")
		rpc(mcp, token, "tools/call", object{"name": "absent", "arguments": input}, -32602)
		fmt.Println("PASS go", role, "MCP + unknown tool")
	}
}
