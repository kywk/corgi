// Package telemetry exports a minimal OTLP/HTTP JSON trace without capturing
// request bodies, headers, URLs, errors or application objects.
package telemetry

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"sync/atomic"
	"time"
)

type Exporter struct {
	endpoint              string
	queue                 chan span
	cancel                context.CancelFunc
	done                  chan struct{}
	sent, failed, dropped atomic.Uint64
}

type Stats struct{ Sent, Failed, Dropped uint64 }

func (e *Exporter) Stats() Stats {
	return Stats{e.sent.Load(), e.failed.Load(), e.dropped.Load()}
}

// New takes a complete traces endpoint. Empty configuration starts no worker.
func New(endpoint string) (*Exporter, error) {
	return newExporter(endpoint, &http.Transport{MaxResponseHeaderBytes: 16384, IdleConnTimeout: 30 * time.Second})
}

func newExporter(endpoint string, transport http.RoundTripper) (*Exporter, error) {
	if endpoint == "" {
		return nil, nil
	}
	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("invalid OTLP traces endpoint")
	}
	ctx, cancel := context.WithCancel(context.Background())
	e := &Exporter{endpoint: endpoint, queue: make(chan span, 256), cancel: cancel, done: make(chan struct{})}
	go e.run(ctx, transport)
	return e, nil
}

// Close cancels in-flight I/O and discards pending spans.
func (e *Exporter) Close() {
	e.cancel()
	<-e.done
}

type span struct {
	TraceID    string      `json:"traceId"`
	SpanID     string      `json:"spanId"`
	Parent     string      `json:"parentSpanId,omitempty"`
	Name       string      `json:"name"`
	Kind       int         `json:"kind"`
	Start      string      `json:"startTimeUnixNano"`
	End        string      `json:"endTimeUnixNano"`
	Attributes []attribute `json:"attributes"`
}
type attribute struct {
	Key   string            `json:"key"`
	Value map[string]string `json:"value"`
}

func attr(key, value string) attribute {
	return attribute{key, map[string]string{"stringValue": value}}
}

type traceKey struct{}
type trace struct{ id, parent string }

func id(size int) string {
	b := make([]byte, size)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func (e *Exporter) Start(ctx context.Context) context.Context {
	return context.WithValue(ctx, traceKey{}, trace{id(16), id(8)})
}

// End accepts only a Gateway route template and a bounded status class.
func (e *Exporter) End(ctx context.Context, route string, class int, start time.Time) {
	t := ctx.Value(traceKey{}).(trace)
	e.enqueue(span{TraceID: t.id, SpanID: t.parent, Name: route, Kind: 2,
		Attributes: []attribute{attr("http.route", route), attr("corgi.status_class", strconv.Itoa(class)+"xx")}}, start)
}

func fingerprint(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:16])
}

// Committed also works for background operations without an HTTP parent.
// Stable fingerprints correlate attempts across traces and instances.
func (e *Exporter) Committed(ctx context.Context, task, attempt string, start time.Time) {
	t, ok := ctx.Value(traceKey{}).(trace)
	if !ok {
		t.id = id(16)
	}
	s := span{TraceID: t.id, SpanID: id(8), Parent: t.parent, Name: "task.commit", Kind: 1}
	if task != "" {
		s.Attributes = append(s.Attributes, attr("corgi.task.hash", fingerprint(task)))
	}
	if attempt != "" {
		s.Attributes = append(s.Attributes, attr("corgi.attempt.hash", fingerprint(attempt)))
	}
	e.enqueue(s, start)
}

func (e *Exporter) enqueue(s span, start time.Time) {
	s.Start = strconv.FormatInt(start.UnixNano(), 10)
	s.End = strconv.FormatInt(time.Now().UnixNano(), 10)
	select {
	case e.queue <- s:
	default:
		e.dropped.Add(1)
	}
}

func (e *Exporter) run(ctx context.Context, transport http.RoundTripper) {
	defer close(e.done)
	client := &http.Client{Timeout: 2 * time.Second, Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case s := <-e.queue:
			batch := []span{s}
			for len(batch) < 32 && len(e.queue) > 0 {
				batch = append(batch, <-e.queue)
			}
			if e.send(ctx, client, batch) {
				e.sent.Add(uint64(len(batch)))
			} else {
				e.failed.Add(uint64(len(batch)))
				// No replay. Rate-limit failed batches even on immediate refusal.
				select {
				case <-ctx.Done():
					return
				case <-time.After(time.Second):
				}
			}
		}
	}
}

func (e *Exporter) send(ctx context.Context, client *http.Client, batch []span) bool {
	body, err := json.Marshal(map[string]any{"resourceSpans": []any{map[string]any{
		"resource":   map[string]any{"attributes": []attribute{attr("service.name", "corgi-gateway")}},
		"scopeSpans": []any{map[string]any{"scope": map[string]string{"name": "corgi.gateway"}, "spans": batch}},
	}}})
	if err != nil {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.endpoint, bytes.NewReader(body))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return false
	}
	var ack struct {
		PartialSuccess struct {
			Rejected json.Number `json:"rejectedSpans"`
		} `json:"partialSuccess"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, res.Body, 4096)).Decode(&ack); err != nil {
		return false
	}
	return ack.PartialSuccess.Rejected == "" || ack.PartialSuccess.Rejected == "0"
}
