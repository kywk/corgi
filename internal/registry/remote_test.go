package registry

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

const testCard = `{
 "name":"Summary","version":"2","description":"Summarize text",
 "capabilities":{"streaming":true},"skills":[],
 "defaultInputModes":["text/plain"],"defaultOutputModes":["application/json"],
 "outputSchema":{"required":["summary"]},
 "supportedInterfaces":[
 {"url":"https://agent.invalid/http","protocolBinding":"HTTP+JSON","protocolVersion":"1.0"},
 {"url":"https://agent.invalid/rpc","protocolBinding":"JSONRPC","protocolVersion":"1.0","tenant":"demo"}
 ]}`

func TestDiscover(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/prefix/card":
			io.WriteString(w, testCard)
		case "/redirect":
			http.Redirect(w, r, "/prefix/card", http.StatusFound)
		case "/large":
			io.WriteString(w, testCard+strings.Repeat(" ", MaxCardBytes))
		case "/slow":
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	remote := Remote{CardURL: server.URL + "/prefix/card", AllowedEndpoints: []string{"https://agent.invalid/http", "https://agent.invalid/rpc"}, Timeout: time.Second}
	client := server.Client()
	first, err := remote.Discover(t.Context(), client, nil)
	if err != nil {
		t.Fatal(err)
	}
	approved := first.Candidate
	want := []Interface{
		{URL: remote.AllowedEndpoints[0], Binding: "HTTP+JSON", ProtocolVersion: "1.0"},
		{URL: remote.AllowedEndpoints[1], Binding: "JSONRPC", ProtocolVersion: "1.0", Tenant: "demo"},
	}
	if len(first.Changes) == 0 || approved.Version != "2" || !approved.Streaming || !slices.Equal(approved.Interfaces, want) {
		t.Fatalf("unexpected discovery: %+v", first)
	}
	for _, tc := range []struct {
		path string
		want error
	}{
		{"/redirect", nil}, {"/large", ErrCardTooLarge}, {"/slow", context.DeadlineExceeded},
	} {
		t.Run(tc.path, func(t *testing.T) {
			failed := remote
			failed.CardURL = server.URL + tc.path
			if tc.path == "/slow" {
				failed.Timeout = 100 * time.Millisecond
			}
			got, err := failed.Discover(t.Context(), client, &approved)
			if err == nil || tc.want != nil && !errors.Is(err, tc.want) || got.Candidate.Digest != "" {
				t.Fatalf("unexpected result: %+v, %v", got, err)
			}
		})
	}
	again, err := remote.Discover(t.Context(), client, &approved)
	if err != nil || len(again.Changes) != 0 || again.Candidate.Digest != approved.Digest {
		t.Fatalf("recovery: %+v, %v", again, err)
	}
	changed := strings.NewReplacer("true", "false", `["summary"]`, `["result"]`).Replace(testCard)
	next, err := remote.evaluate([]byte(changed), &approved)
	if err != nil || !slices.Equal(next.Changes, []string{"capabilities", "outputSchema"}) || next.Candidate.Digest == approved.Digest || !approved.Streaming {
		t.Fatalf("diff: %+v, %v", next, err)
	}
}

func TestInterfacePolicy(t *testing.T) {
	remote := Remote{AllowedEndpoints: []string{"https://agent.invalid/http", "http://agent.invalid/http"}}
	for _, tc := range []struct {
		endpoint, binding, version string
		want                       error
	}{
		{"https://agent.invalid/other", "JSONRPC", "1.0", ErrEndpoint},
		{"http://agent.invalid/http", "HTTP+JSON", "1.0", ErrEndpoint},
		{"https://agent.invalid/http", "GRPC", "1.0", ErrUnsupported},
		{"https://agent.invalid/http", "JSONRPC", "0.3", ErrUnsupported},
	} {
		body := fmt.Sprintf(`{"name":"Test","version":"1","supportedInterfaces":[{"url":%q,"protocolBinding":%q,"protocolVersion":%q}]}`, tc.endpoint, tc.binding, tc.version)
		if _, err := remote.evaluate([]byte(body), nil); !errors.Is(err, tc.want) {
			t.Errorf("%+v: %v", tc, err)
		}
	}
}
