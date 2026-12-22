package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/platform/config"
	"github.com/whippet/corgi/internal/platform/redis"
	"github.com/whippet/corgi/internal/scheduler/outbound"
	corgi "github.com/whippet/corgi/sdks/go"
)

func managerInput(goal string) corgi.Object {
	return corgi.Object{
		"configuration": corgi.Object{"returnImmediately": true},
		"message":       corgi.Object{"messageId": "mm-1", "role": "ROLE_USER", "parts": []corgi.Object{{"data": corgi.Object{"goal": goal}}}},
	}
}

type heldReply struct {
	*httptest.ResponseRecorder
	socket http.ResponseWriter
}

// Let the gateway set the deadline on the real connection.
func (r heldReply) Unwrap() http.ResponseWriter { return r.socket }

// In a separate process, wait at the HTTP boundary after the real handler has
// committed the message and dispatched it to the other gateway's WS session.
// The pipe is a test-only observation point. No reply reaches the caller.
func holdAcceptedReply(t *testing.T, srv *httptest.Server, g gateway) {
	t.Helper()
	g.engine.Sessions = redis.Sessions{Client: g.redis}
	hub, err := outbound.NewHub(outbound.HubConfig{Redis: g.redis, Engine: g.engine, Catalog: g.catalog, DB: g.pool})
	if err != nil {
		t.Fatal(err)
	}
	g.hub = hub
	h, err := g.handler(config.DataPlane)
	if err != nil {
		t.Fatal(err)
	}
	enc := json.NewEncoder(os.Stdout)
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(heldReply{rec, w}, r)
		var response struct{ Task struct{ ID string } }
		if rec.Code/100 != 2 || json.Unmarshal(rec.Body.Bytes(), &response) != nil || response.Task.ID == "" {
			_ = enc.Encode(fmt.Sprintf("failure HTTP %d body bytes %d", rec.Code, rec.Body.Len()))
			return
		}
		_ = enc.Encode(response.Task.ID)
		<-r.Context().Done()
	})
	srv.Start()
	if err := enc.Encode(srv.URL); err != nil {
		t.Fatal(err)
	}
	<-t.Context().Done()
}

func (f restartFixture) loseReply(t *testing.T) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	payload, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestGatewaySeam2And3E2E$")
	cmd.Env = append(os.Environ(), "CORGI_TEST_RECOVERY_CHILD=drop")
	cmd.Stdin = bytes.NewReader(payload)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	dec := json.NewDecoder(out)
	var base, accepted string
	if err := dec.Decode(&base); err != nil {
		t.Fatalf("peer startup: %v", err)
	}
	a := f.Agent
	a.CardURL = base + a.CardURL
	done := make(chan error, 1)
	go func() {
		_, e := corgi.NewClient(base, f.APIKey).SendMessage(ctx, a, managerInput("query"))
		done <- e
	}()
	if err := dec.Decode(&accepted); err != nil || accepted == "" {
		t.Fatalf("peer did not accept: %v", err)
	}
	if strings.HasPrefix(accepted, "failure ") {
		t.Fatal(accepted)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err == nil || ctx.Err() != nil {
		t.Fatal("expected transport loss before deadline")
	}
	return accepted
}

func checkLostReply(t *testing.T, f restartFixture, client *corgi.Client, target corgi.Agent) string {
	t.Helper()
	id := f.loseReply(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	start := time.Now()
	task, err := client.GetTaskByMessageID(ctx, target, "mm-1")
	if err != nil || task["id"] != id {
		t.Fatalf("lost accepted task: %v", err)
	}
	_, err = client.SendMessage(ctx, target, managerInput("changed"))
	var p *corgi.ProblemDetail
	if !errors.As(err, &p) || p.Status != http.StatusBadRequest {
		t.Fatalf("changed replay was not rejected: %v", err)
	}
	other := managerInput("other")
	other["message"].(corgi.Object)["messageId"] = "must-not-enter"
	_, err = client.SendMessage(ctx, target, other)
	if !errors.As(err, &p) || p.Status != http.StatusTooManyRequests {
		t.Fatalf("new work was not limited: %v", err)
	}
	t.Logf("H1 killed accepting process, recovered on survivor and rejected changed input in %s", time.Since(start))
	return id
}
