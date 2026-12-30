package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestCommands(t *testing.T) {
	var fixture struct {
		Receipt  map[string]any
		JWKS     json.RawMessage
		JWSParts []string
	}
	b, err := os.ReadFile("../../sdks/go/testdata/receipt.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(b, &fixture); err != nil {
		t.Fatal(err)
	}
	fixture.Receipt["jws"] = strings.Join(fixture.JWSParts, ".")
	dir := t.TempDir()
	file := func(name, content string) string {
		path := dir + "/" + name
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	receipt, err := json.Marshal(fixture.Receipt)
	if err != nil {
		t.Fatal(err)
	}
	verify := "verify-receipt t " + file("receipt", string(receipt)) + " "
	const agent = "/gw/v1/projects/p/agents/bot"
	const child = "/gw/v1/projects/p/subprojects"
	const api = agent + "/http/v1/"
	for _, tc := range []struct{ args, last string }{
		{"discover list p c", "GET /gw/v1/projects/p/agents?cursor=c"},
		{"discover get p bot", "GET " + agent},
		{"subproject list p", "GET " + child},
		{"subproject create p ext name key", "POST " + child},
		{"subproject archive p sub 3 reason", "POST " + child + "/sub/archive"},
		{"a2a send p bot " + file("body", `{"message":{"messageId":"m"}}`), "POST " + api + "message:send"},
		{"a2a get p bot t", "GET " + api + "tasks/t"},
		{"a2a cancel p bot t", "POST " + api + "tasks/t:cancel"},
		{verify + file("out", "[]"), "GET /gw/v1/.well-known/jwks.json"},
	} {
		t.Run(tc.args, func(t *testing.T) {
			calls := make(chan string, 4)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls <- r.Method + " " + r.RequestURI
				if r.Header.Get("Authorization") != "Bearer test" {
					t.Error("missing credential")
				}
				if r.URL.Path == child && r.Method == "POST" && r.Header.Get("Idempotency-Key") != "key" {
					t.Error("missing key")
				}
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case agent:
					json.NewEncoder(w).Encode(map[string]string{"alias": "bot", "cardUrl": "http://" + r.Host + agent + "/.well-known/agent-card.json"})
				case "/gw/v1/.well-known/jwks.json":
					w.Write(fixture.JWKS)
				default:
					w.Write([]byte("{}"))
				}
			}))
			defer server.Close()
			t.Setenv("CORGI_ENDPOINT", server.URL+"/gw")
			t.Setenv("CORGI_API_KEY", "test")
			if _, err := run(t.Context(), strings.Split(tc.args, " ")); err != nil {
				t.Fatal(err)
			}
			var last string
			for len(calls) > 0 {
				last = <-calls
			}
			if last != tc.last {
				t.Fatalf("got %s want %s", last, tc.last)
			}
			if strings.HasPrefix(tc.args, verify) {
				if _, err := run(t.Context(), strings.Split(verify+file("bad", "[ ]"), " ")); err == nil {
					t.Error("accepted changed output")
				}
			}
		})
	}
}

func TestInvalidArguments(t *testing.T) {
	t.Setenv("CORGI_ENDPOINT", "http://127.0.0.1:1")
	t.Setenv("CORGI_API_KEY", "test")
	for _, args := range []string{
		"discover list", "discover list p c extra", "discover get p", "subproject list p c extra",
		"subproject create p ext name", "subproject archive p child 1", "a2a send p bot", "a2a unknown p bot t",
		"verify-receipt t receipt", "unknown list p",
	} {
		if _, err := run(t.Context(), strings.Split(args, " ")); err == nil || err.Error() != usage {
			t.Errorf("%s: got %v", args, err)
		}
	}
	if _, err := run(t.Context(), []string{"discover", "get", "p", " "}); err == nil || err.Error() != usage {
		t.Errorf("blank argument: got %v", err)
	}
	if _, err := run(t.Context(), strings.Split("subproject archive p child 0 reason", " ")); err == nil || !strings.Contains(err.Error(), "REVISION") {
		t.Errorf("revision: got %v", err)
	}
	t.Setenv("CORGI_API_KEY", "")
	if _, err := run(t.Context(), strings.Split("discover list p", " ")); err == nil || !strings.Contains(err.Error(), "CORGI_API_KEY") {
		t.Errorf("missing key: got %v", err)
	}
}
