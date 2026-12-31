package registry

import (
	"context"
	"errors"
	"fmt"
	"github.com/whippet/corgi/internal/platform/httpkit"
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
 "capabilities":{"streaming":true,"extensions":[{"uri":"https://corgi.internal/ext/usage/v1"}]},"skills":[],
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
			if r.Header.Get("Authorization") != "Bearer test-secret" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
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
	headers := http.Header{"Authorization": {"Bearer test-secret"}}
	remote := Remote{CardURL: server.URL + "/prefix/card", Timeout: time.Second, Headers: headers}
	client := server.Client()
	first, err := remote.Discover(t.Context(), client, nil)
	if err != nil {
		t.Fatal(err)
	}
	approved := first.Candidate
	want := []Interface{
		{URL: "https://agent.invalid/http", Binding: "HTTP+JSON", ProtocolVersion: "1.0"},
		{URL: "https://agent.invalid/rpc", Binding: "JSONRPC", ProtocolVersion: "1.0", Tenant: "demo"},
	}
	if len(first.Changes) == 0 || approved.Version != "2" || !approved.Streaming || !slices.Equal(approved.Interfaces, want) || !slices.Equal(approved.Extensions, []string{"https://corgi.internal/ext/usage/v1"}) {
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
	broken, err := remote.evaluate([]byte(`{"name":"other"}`), &approved)
	if !errors.Is(err, ErrInvalidCard) || broken.Candidate.Digest == "" || !slices.Contains(broken.Changes, "supportedInterfaces") {
		t.Fatalf("replaced card: %+v, %v", broken, err)
	}
}

// cutOff answers with a body that ends without an error once the request times
// out, as net/http may do when the deadline races with the read.
type cutOff struct{ ctx context.Context }

func (c cutOff) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Request: r, Body: io.NopCloser(cutOff{r.Context()})}, nil
}

func (c cutOff) Read([]byte) (int, error) {
	<-c.ctx.Done()
	return 0, io.EOF
}

func TestDiscoverTimeoutWithCleanEOF(t *testing.T) {
	remote := Remote{CardURL: "https://agent.invalid/card", Timeout: time.Millisecond}
	_, err := remote.Discover(t.Context(), &http.Client{Transport: cutOff{}}, nil)
	if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrInvalidCard) {
		t.Fatalf("error = %v, want a timeout", err)
	}
}

func TestInterfacePolicy(t *testing.T) {
	allowHTTP, err := httpkit.ParseUpstreamAllowlist("agent.invalid")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		allowlist httpkit.UpstreamAllowlist
		endpoint  string
		binding   string
		version   string
		want      error
	}{
		{"https allowed without allowlist", httpkit.UpstreamAllowlist{}, "https://agent.invalid/other", "JSONRPC", "1.0", nil},
		{"http blocked without allowlist", httpkit.UpstreamAllowlist{}, "http://agent.invalid/http", "HTTP+JSON", "1.0", ErrEndpoint},
		{"http allowed with allowlist", allowHTTP, "http://agent.invalid/http", "HTTP+JSON", "1.0", nil},
		{"http blocked for other host", allowHTTP, "http://other.invalid/http", "HTTP+JSON", "1.0", ErrEndpoint},
		{"unsupported binding", httpkit.UpstreamAllowlist{}, "https://agent.invalid/http", "GRPC", "1.0", ErrUnsupported},
		{"unsupported version", httpkit.UpstreamAllowlist{}, "https://agent.invalid/http", "JSONRPC", "0.3", ErrUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			remote := Remote{Allowlist: tc.allowlist}
			body := fmt.Sprintf(`{"name":"Test","version":"1","supportedInterfaces":[{"url":%q,"protocolBinding":%q,"protocolVersion":%q}]}`, tc.endpoint, tc.binding, tc.version)
			_, err := remote.evaluate([]byte(body), nil)
			if tc.want == nil && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestDiscoverSSRFAndAllowlist(t *testing.T) {
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"name":"Local","version":"1","supportedInterfaces":[{"url":%q,"protocolBinding":"HTTP+JSON","protocolVersion":"1.0"}]}`, srvURL+"/a2a")
	}))
	defer srv.Close()
	srvURL = srv.URL

	// Empty allowlist blocks http:// endpoint immediately.
	if _, err := (Remote{CardURL: srv.URL + "/card", Timeout: time.Second}).Discover(t.Context(), nil, nil); !errors.Is(err, ErrEndpoint) {
		t.Fatalf("expected ErrEndpoint for http:// without allowlist, got %v", err)
	}
	// SSRF: even HTTPS on 127.0.0.1 with default nil client is blocked by Allowlist.DialContext.
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer tlsSrv.Close()
	if _, err := (Remote{CardURL: tlsSrv.URL + "/card", Timeout: time.Second}).Discover(t.Context(), nil, nil); !errors.Is(err, httpkit.ErrBlocked) {
		t.Fatalf("expected ErrBlocked for loopback TLS without allowlist, got %v", err)
	}

	allowLoopback, err := httpkit.ParseUpstreamAllowlist("127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	got, err := (Remote{CardURL: srv.URL + "/card", Allowlist: allowLoopback, Timeout: time.Second}).Discover(t.Context(), nil, nil)
	if err != nil || got.Candidate.Name != "Local" || len(got.Candidate.Interfaces) != 1 || got.Candidate.Interfaces[0].URL != srv.URL+"/a2a" {
		t.Fatalf("allowlisted http discovery failed: %+v, err=%v", got, err)
	}
}
