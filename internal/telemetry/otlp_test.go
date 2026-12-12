package telemetry

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestOTLPIsolationAndRecovery(t *testing.T) {
	if e, err := New(""); e != nil || err != nil {
		t.Fatal("expected disabled exporter")
	}
	synctest.Test(t, func(t *testing.T) {
		var received []span
		blocked := make(chan struct{})
		e, err := newExporter("http://collector.invalid/v1/traces", roundTrip(func(r *http.Request) (*http.Response, error) {
			defer r.Body.Close()
			if r.Method != "POST" || r.URL.Path != "/v1/traces" || r.Header.Get("Content-Type") != "application/json" {
				t.Error("wrong OTLP request")
			}
			body, err := io.ReadAll(r.Body)
			if err != nil || strings.Contains(string(body), "private") {
				t.Error("invalid or unsafe body")
			}
			var payload struct {
				ResourceSpans []struct{ ScopeSpans []struct{ Spans []span } }
			}
			if json.Unmarshal(body, &payload) != nil || len(payload.ResourceSpans) != 1 || len(payload.ResourceSpans[0].ScopeSpans) != 1 {
				t.Error("invalid envelope")
				return nil, io.ErrUnexpectedEOF
			}
			received = append(received, payload.ResourceSpans[0].ScopeSpans[0].Spans...)
			code := 200
			if len(received) == 1 {
				<-blocked
				code = 503
			}
			return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader("{}"))}, nil
		}))
		if err != nil {
			t.Fatal(err)
		}
		defer e.Close()
		ctx := e.Start(context.Background())
		e.Committed(ctx, "private-task", "private-attempt", time.Now())
		synctest.Wait()
		for range cap(e.queue) + 1 {
			e.End(ctx, "/agents/{alias}/", 2, time.Now())
		}
		if e.Stats().Dropped != 1 {
			t.Fatal("queue was not bounded")
		}
		close(blocked)
		synctest.Wait()
		time.Sleep(time.Second)
		synctest.Wait()
		if got := e.Stats(); got.Failed != 1 || got.Sent != uint64(cap(e.queue)) {
			t.Fatalf("unexpected recovery: %+v", got)
		}
		child, parent := received[0], received[1]
		if len(child.TraceID) != 32 || len(parent.SpanID) != 16 || child.TraceID != parent.TraceID || child.Parent != parent.SpanID || len(child.Attributes) != 2 {
			t.Fatal("missing task/attempt correlation")
		}
	})
}
