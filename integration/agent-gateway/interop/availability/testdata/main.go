package main

import (
	"context"
	"errors"
	"os"
	"time"

	corgi "github.com/whippet/corgi/sdks/go"
)

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func check(ok bool, stage string) {
	if !ok {
		panic(stage)
	}
}

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	c, err := corgi.Connect(ctx, corgi.Options{
		Endpoint: os.Args[1], APIKey: "synthetic", AllowInsecureHTTP: true,
		HeartbeatProfile: "background", ReportInstance: true, AppName: "interop", AppVersion: "1",
		ProjectOptions: []corgi.ProjectOptions{{Ref: "demo-a"}, {Manifest: &corgi.ManifestInput{Path: os.Args[2]}, Registration: "verify-only"}},
	})
	must(err)
	defer c.Close()
	a, b := c.Project("demo-a"), c.Project("demo-b")
	x := a.Agent("review")
	must(x.WaitUntilReady(ctx))
	must(b.Agent("review").WaitUntilReady(ctx))
	check(b.Agent("read").IsReady() && b.Agent("check").IsReady() && !b.Agent("report").IsAvailable(), "partial approval")
	must(a.Refresh(ctx))
	check(x.IsOnline() && x.IsAvailable() && !x.IsReady(), "busy")
	must(a.Refresh(ctx))
	check(x.IsOnline() && x.IsAvailable() && !x.IsReady(), "304")
	must(a.Refresh(ctx))
	check(!x.IsAvailable() && b.Agent("review").IsReady(), "isolated revocation")
	send := func(agent *corgi.AgentClient, input string) error {
		_, err := agent.SendMessage(ctx, corgi.SendMessageRequest{Message: corgi.Message{Parts: []corgi.Part{corgi.NewTextPart(input)}}})
		return err
	}
	var blocked *corgi.AgentUnavailableError
	check(errors.As(send(x, "blocked"), &blocked), "local rejection")
	must(b.Refresh(ctx))
	check(b.Agent("report").IsReady(), "approval")
	must(send(b.Agent("review"), "peer"))
	must(a.Refresh(ctx))
	check(x.IsReady(), "recovery")
	must(send(x, "restored"))
}
