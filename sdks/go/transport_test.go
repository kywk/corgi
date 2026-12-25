package corgi

import (
	"errors"
	"io"
	"net/http"
	"testing"
	"time"
)

type lostReply struct {
	t     *testing.T
	calls int
}

func (r *lostReply) RoundTrip(req *http.Request) (*http.Response, error) {
	r.calls++
	req.Body.Close()
	if _, ok := req.Context().Deadline(); ok {
		r.t.Error("Timeout=0 must override the injected client timeout")
	}
	return nil, io.ErrUnexpectedEOF
}

func TestLostReplyUsesInjectedTransportOnce(t *testing.T) {
	const base = "https://gateway.example.invalid/prefix"
	c := NewClient(base, "")
	if c.Timeout != 30*time.Second {
		t.Fatal(c.Timeout)
	}
	a := Agent{Alias: "a", CardURL: base + "/v1/projects/p/agents/a/.well-known/agent-card.json"}
	ctx := t.Context()
	c.Timeout = 0
	for name, call := range map[string]func() error{
		"send":   func() error { _, err := c.SendMessageRaw(ctx, a, Object{}); return err },
		"cancel": func() error { _, err := c.CancelTaskRaw(ctx, a, "t"); return err },
		"stream": func() error { _, err := c.StreamMessage(ctx, a, Object{}); return err },
	} {
		transport := &lostReply{t: t}
		c.HTTPClient = &http.Client{Transport: transport, Timeout: time.Minute}
		if err := call(); !errors.Is(err, io.ErrUnexpectedEOF) || transport.calls != 1 {
			t.Errorf("%s: %v, calls=%d", name, err, transport.calls)
		}
	}
}
