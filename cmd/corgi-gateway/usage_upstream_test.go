package main

import (
	"context"
	"fmt"
	"iter"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	sdk "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
)

// scriptedUpstream is a Direct Agent that reports usage and counts every call.
type scriptedUpstream struct {
	*httptest.Server
	a2asrv.RequestHandler
	mu         sync.Mutex
	report     map[string]any
	state      sdk.TaskState
	wholeTask  bool
	asMessage  bool
	callsTotal int
	conns      int
}

func newScriptedUpstream(t *testing.T) *scriptedUpstream {
	u := &scriptedUpstream{state: sdk.TaskStateCompleted}
	rest := a2asrv.NewRESTHandler(u)
	u.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/card" {
			_, _ = fmt.Fprintf(w, `{"name":"R","version":"1","capabilities":{"streaming":true},"supportedInterfaces":[{"url":%q,"protocolBinding":"HTTP+JSON","protocolVersion":"1.0"}]}`, u.URL)
			return
		}
		u.mu.Lock()
		u.callsTotal++
		u.mu.Unlock()
		rest.ServeHTTP(w, r)
	}))
	u.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			u.mu.Lock()
			u.conns++
			u.mu.Unlock()
		}
	}
	u.Start()
	t.Cleanup(u.Close)
	return u
}

func (u *scriptedUpstream) set(report map[string]any) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.report = report
}

func (u *scriptedUpstream) finalTask(on bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.wholeTask = on
}

func (u *scriptedUpstream) answer(state sdk.TaskState) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.state = state
}

// connections counts the sockets that the Gateway opened, including the probe.
func (u *scriptedUpstream) connections() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.conns
}

func (u *scriptedUpstream) calls() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.callsTotal
}

// usage returns a fresh copy for each place that carries it.
func (u *scriptedUpstream) usage() map[string]any {
	if u.report == nil {
		return nil
	}
	return map[string]any{usageURI: maps.Clone(u.report)}
}

func (u *scriptedUpstream) task(state sdk.TaskState) *sdk.Task {
	t := &sdk.Task{ID: "up", ContextID: "up-context", Status: sdk.TaskStatus{State: state}, Metadata: u.usage()}
	if state == sdk.TaskStateCompleted {
		t.Artifacts = []*sdk.Artifact{{ID: "a", Parts: sdk.ContentParts{sdk.NewDataPart(map[string]any{"ok": true})}, Metadata: u.usage()}}
	}
	return t
}

func (u *scriptedUpstream) message() *sdk.Message {
	m := sdk.NewMessage(sdk.MessageRoleAgent, sdk.NewTextPart("note"))
	m.Metadata = u.usage()
	return m
}

func (u *scriptedUpstream) SendMessage(context.Context, *sdk.SendMessageRequest) (sdk.SendMessageResult, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.asMessage {
		return u.message(), nil
	}
	return u.task(u.state), nil
}

func (u *scriptedUpstream) answerWithMessage() {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.asMessage = true
}

func (u *scriptedUpstream) GetTask(context.Context, *sdk.GetTaskRequest) (*sdk.Task, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.task(u.state), nil
}

func (u *scriptedUpstream) events() []sdk.Event {
	u.mu.Lock()
	defer u.mu.Unlock()
	start := u.task(sdk.TaskStateWorking)
	start.Status.Message = u.message()
	art := &sdk.TaskArtifactUpdateEvent{TaskID: "up", ContextID: "up-context", LastChunk: true, Metadata: u.usage(),
		Artifact: &sdk.Artifact{ID: "a", Parts: sdk.ContentParts{sdk.NewDataPart(map[string]any{"ok": true})}, Metadata: u.usage()}}
	progress := &sdk.TaskStatusUpdateEvent{TaskID: "up", ContextID: "up-context", Metadata: u.usage(),
		Status: sdk.TaskStatus{State: sdk.TaskStateWorking, Message: u.message()}}
	var last sdk.Event = &sdk.TaskStatusUpdateEvent{TaskID: "up", ContextID: "up-context", Metadata: u.usage(),
		Status: sdk.TaskStatus{State: sdk.TaskStateCompleted, Message: u.message()}}
	if u.wholeTask {
		last = u.task(sdk.TaskStateCompleted)
	}
	return []sdk.Event{start, art, progress, last}
}

func (u *scriptedUpstream) SendStreamingMessage(context.Context, *sdk.SendMessageRequest) iter.Seq2[sdk.Event, error] {
	return func(yield func(sdk.Event, error) bool) {
		for _, ev := range u.events() {
			if !yield(ev, nil) {
				return
			}
		}
	}
}
