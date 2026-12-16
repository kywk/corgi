package ratelimit

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSubmitHonorsRetryAfter(t *testing.T) {
	file, err := os.Open("../../contracts/fixtures/consumer-governance/http.json")
	if err != nil {
		t.Fatal("open HTTP fixture")
	}
	defer file.Close()
	var fixture struct {
		Errors []struct {
			Status  int
			Headers map[string]string
		}
	}
	if json.NewDecoder(file).Decode(&fixture) != nil {
		t.Fatal("decode HTTP fixture")
	}
	var retryAfter string
	for _, sample := range fixture.Errors {
		if sample.Status == http.StatusTooManyRequests {
			retryAfter = sample.Headers["Retry-After"]
			break
		}
	}
	seconds, err := strconv.Atoi(retryAfter)
	if err != nil || seconds < 1 {
		t.Fatal("expected a positive Retry-After fixture")
	}
	payload := []byte(`{"message":{"messageId":"monthly-example","parts":[{"data":{"report":"monthly"}}],"role":"ROLE_USER"}}`)
	attempts := make(chan time.Time, 2)
	client := &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		defer r.Body.Close()
		w := httptest.NewRecorder()
		body, err := io.ReadAll(r.Body)
		if err != nil || !bytes.Equal(body, payload) || r.Method != http.MethodPost || r.URL.Path != "/prefix/v1/projects/reports/agents/summary/http/message:send" {
			t.Fatal("unexpected A2A request")
		}
		if r.Header.Get("A2A-Version") != "1.0" || r.Header.Get("Content-Type") != "application/a2a+json" || r.Header.Get("Accept") != "application/a2a+json" || r.Header.Get("Authorization") != "Bearer example-key" {
			t.Fatal("unexpected A2A headers")
		}
		if len(attempts) == 0 {
			attempts <- time.Now()
			w.Header().Set("Retry-After", retryAfter)
			w.WriteHeader(http.StatusTooManyRequests)
			return w.Result(), nil
		}
		attempts <- time.Now()
		w.Header().Set("Content-Type", "application/a2a+json")
		io.WriteString(w, `{"task":{"id":"t","contextId":"c","status":{"state":"TASK_STATE_COMPLETED"},"artifacts":[{"artifactId":"summary","parts":[{"data":{"summary":"done"}}]}]}}`)
		return w.Result(), nil
	})}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(seconds+5)*time.Second)
	defer cancel()
	response, err := Submit(ctx, client, "https://gateway.example.invalid/prefix/v1/projects/reports/agents/summary/http/", "example-key", "monthly-example", "monthly")
	if err != nil {
		t.Fatal("submit task with backoff")
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK || len(attempts) != 2 {
		t.Fatalf("submission returned %d after %d attempts", response.StatusCode, len(attempts))
	}
	first, second := <-attempts, <-attempts
	if second.Sub(first) < time.Duration(seconds)*time.Second {
		t.Fatal("retried before Retry-After elapsed")
	}
}

func TestSubmitStopsOnDenialOrVersionConflict(t *testing.T) {
	for _, code := range []int{http.StatusForbidden, http.StatusConflict} {
		calls := 0
		client := &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
			defer r.Body.Close()
			calls++
			w := httptest.NewRecorder()
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(code)
			return w.Result(), nil
		})}
		resp, err := Submit(t.Context(), client, "https://gateway.example.invalid/v1/projects/reports/agents/summary/http", "sample", "monthly-example", "monthly")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if calls != 1 || resp.StatusCode != code {
			t.Fatalf("HTTP %d: got %d after %d calls", code, resp.StatusCode, calls)
		}
	}
}
