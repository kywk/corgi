package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	corgi "github.com/whippet/corgi/sdks/go"
)

func check(ok bool, stage string) {
	if !ok {
		panic("PA41: " + stage)
	}
}

func main() {
	env := os.Getenv
	endpoint, a, b, x := env("CORGI_ENDPOINT"), env("PA41_A"), env("PA41_B"), env("PA41_X")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	client, err := corgi.Connect(ctx, corgi.Options{Endpoint: endpoint, APIKey: env("CORGI_API_KEY"), Projects: []string{a, b}, AllowInsecureHTTP: strings.HasPrefix(endpoint, "http://"), RefreshInterval: 250 * time.Millisecond})
	check(err == nil, "connect")
	defer client.Close()
	ax, ay, bx := client.Project(a).Agent(x), client.Project(a).Agent(env("PA41_Y")), client.Project(b).Agent(x)
	request := func(label string) corgi.SendMessageRequest {
		return corgi.SendMessageRequest{Message: corgi.Message{Parts: []corgi.Part{{Text: "pa41-" + label}}}}
	}
	send := func(agent *corgi.AgentClient, label string) string {
		call, stop := context.WithTimeout(ctx, 20*time.Second)
		defer stop()
		check(agent.WaitUntilReady(call) == nil, label+" readiness")
		task, err := agent.SendAndWait(call, request(label))
		check(err == nil && task != nil && task.ID != "" && task.Status.State == corgi.TaskStateCompleted, label)
		return task.ID
	}
	input := bufio.NewScanner(os.Stdin)
	first := send(ax, "fast")
	send(ay, "sibling")
	send(bx, "slow")
	rev := ax.Status().Revision
	fmt.Println("READY")
	check(input.Scan(), "input")
	switch input.Text() {
	case "STALE":
		_, err := ax.SendMessage(ctx, request("stale"))
		api, ok := corgi.IsAPIError(err)
		check(ok && api.StatusCode == 403 && api.Code == "target_disabled", "stale")
	case "DISABLED":
	default:
		panic("expected DISABLED")
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		s := ax.Status()
		if s.Revision > rev && !s.Enabled && s.Reason == "target_disabled" && !ax.IsAvailable() {
			break
		}
		check(time.Now().Before(deadline), "disabled snapshot")
		time.Sleep(20 * time.Millisecond)
	}
	_, err = ax.SendMessage(ctx, request("blocked"))
	var local *corgi.AgentUnavailableError
	check(errors.As(err, &local) && local.Status.Reason == "target_disabled", "local denial")
	send(ay, "sibling")
	send(bx, "peer")
	fmt.Println("BLOCKED")
	check(input.Scan() && input.Text() == "ENABLED", "expected ENABLED")
	check(send(ax, "restored") != first, "new task")
	fmt.Println("RESTORED")
}
