package main

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	sdk "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
	"github.com/whippet/corgi/internal/platform/httpkit"
	"github.com/whippet/corgi/internal/scheduler/dispatch"
)

func TestDirectRunnerReusesConnections(t *testing.T) {
	var opened atomic.Int32
	srv := httptest.NewUnstartedServer(a2asrv.NewRESTHandler(&mockDirectHandler{state: sdk.TaskStateCompleted}))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			opened.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()
	allow, err := httpkit.ParseUpstreamAllowlist("127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	runner := newDirectRunner(nil, allow)
	defer runner.client.CloseIdleConnections()
	for range 20 {
		if _, err := runner.RunDirect(t.Context(), dispatch.DirectDispatchInput{
			AttemptID: "att", Agent: dispatch.WorkerRecord{AgentID: "a", Endpoint: srv.URL, AuthType: "none"}, Input: json.RawMessage(`{}`),
		}); err != nil {
			t.Fatal(err)
		}
	}
	if n := opened.Load(); n != 1 {
		t.Fatalf("20 dispatches opened %d connections", n)
	}
}
