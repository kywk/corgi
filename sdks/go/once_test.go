package corgi

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"sync/atomic"
	"testing"
)

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// The server reads the POST and closes the reused connection without a reply.
func TestCreateSubprojectSendsOnce(t *testing.T) {
	var posts, answer atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			io.WriteString(w, `{}`)
			return
		}
		io.Copy(io.Discard, r.Body)
		if r.Header.Get("Idempotency-Key") != "key" {
			t.Error("missing key on the wire")
		}
		posts.Add(1)
		if answer.Load() == 0 {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			conn.Close()
			return
		}
		io.WriteString(w, `{"id":"s"}`)
	}))
	defer server.Close()
	transport := server.Client().Transport
	var seen string
	c := NewClient(server.URL, "token")
	c.HTTPClient = &http.Client{Transport: roundTripper(func(r *http.Request) (*http.Response, error) {
		seen = r.Header.Get("Idempotency-Key")
		// Middleware may read the body and restore it before sending.
		if r.GetBody != nil {
			io.Copy(io.Discard, r.Body)
			body, err := r.GetBody()
			if err != nil {
				return nil, err
			}
			r = r.Clone(r.Context())
			r.Body = body
		}
		return transport.RoundTrip(r)
	})}
	reused := false
	ctx := httptrace.WithClientTrace(context.Background(), &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) { reused = info.Reused }})
	if _, err := c.GetSubproject(ctx, "p", "s"); err != nil {
		t.Fatal(err)
	}
	created, err := c.CreateSubproject(ctx, "p", "external", "name", "key")
	if err == nil || !reused || posts.Load() != 1 || seen != "key" {
		t.Fatalf("created %v, error %v, reused %v, POSTs %d, header %q", created, err, reused, posts.Load(), seen)
	}
	answer.Store(1)
	if created, err = c.CreateSubproject(ctx, "p", "external", "name", "key"); err != nil || created["id"] != "s" || posts.Load() != 2 {
		t.Fatal(created, err, posts.Load())
	}
}

func TestSendOnceAllowsUnsentAndAnsweredRequests(t *testing.T) {
	req, err := http.NewRequest("POST", "https://gateway.example.invalid", bytes.NewBufferString("body"))
	if err != nil {
		t.Fatal(err)
	}
	req = sendOnce(req)
	trace := httptrace.ContextClientTrace(req.Context())
	rewind := func() error { _, err := req.GetBody(); return err }
	if err := rewind(); err != nil {
		t.Fatal("unsent request must move to another connection", err)
	}
	trace.WroteHeaders()
	if rewind() == nil {
		t.Fatal("resent without a response")
	}
	trace.GotFirstResponseByte()
	if err := rewind(); err != nil {
		t.Fatal("caller middleware may retry an answered request", err)
	}
}
