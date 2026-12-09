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
	payload := []byte(`{"target":{"type":"agent","id":"summary"},"input":{"report":"monthly"},"idempotency_key":"monthly-example"}`)
	attempts := make(chan time.Time, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || !bytes.Equal(body, payload) || r.Method != http.MethodPost || r.URL.Path != "/v1/tasks" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.Header.Get("X-Gateway-User-ID") != "example-user" || r.Header.Get("Authorization") != "Bearer example-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if len(attempts) == 0 {
			attempts <- time.Now()
			w.Header().Set("Retry-After", retryAfter)
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		attempts <- time.Now()
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()
	request, err := http.NewRequest(http.MethodPost, server.URL+"/v1/tasks", bytes.NewReader(payload))
	if err != nil {
		t.Fatal("construct task request")
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer example-key")
	request.Header.Set("X-Gateway-User-ID", "example-user")
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(seconds+5)*time.Second)
	defer cancel()
	response, err := Submit(ctx, server.Client(), request)
	if err != nil {
		t.Fatal("submit task with backoff")
	}
	response.Body.Close()
	if response.StatusCode != http.StatusAccepted || len(attempts) != 2 {
		t.Fatalf("submission returned %d after %d attempts", response.StatusCode, len(attempts))
	}
	first, second := <-attempts, <-attempts
	if second.Sub(first) < time.Duration(seconds)*time.Second {
		t.Fatal("retried before Retry-After elapsed")
	}
}
