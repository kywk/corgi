//go:build ignore

// Run from the SDK module so the example uses the checked-out SDK.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"time"

	corgi "github.com/whippet/corgi/sdks/go"
)

func main() {
	if len(os.Args) != 3 && !(len(os.Args) == 4 && os.Args[1] == "status") {
		fmt.Fprintln(os.Stderr, "validate|plan|register|status|send MANIFEST [NEXT_FOR_STATUS]")
		os.Exit(2)
	}
	if err := run(os.Args[1], os.Args[2], os.Args[3:]); err != nil {
		var sdk *corgi.SDKError
		if errors.As(err, &sdk) {
			fmt.Fprintln(os.Stderr, sdk.Code)
		} else {
			fmt.Fprintln(os.Stderr, "操作未完成")
		}
		os.Exit(1)
	}
}

func run(mode, path string, next []string) error {
	input := corgi.ManifestInput{Path: path}
	if mode == "validate" {
		m, err := corgi.Validate(input)
		if err != nil {
			return err
		}
		fmt.Println(m.ManifestHash)
		return nil
	}
	root, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(root, time.Minute)
	defer cancel()
	opts := corgi.Options{Endpoint: os.Getenv("CORGI_ENDPOINT"), APIKey: os.Getenv("CORGI_API_KEY"), Manifest: &input}
	switch mode {
	case "plan":
		plan, err := corgi.Plan(ctx, opts)
		if err != nil {
			return err
		}
		for _, p := range plan.Projects {
			fmt.Println(p.ID, p.AccessClient, len(p.Missing))
			for _, a := range p.Agents {
				fmt.Println(a.Name, a.Registration, a.Reason)
			}
		}
		return nil
	case "register":
		result, err := corgi.Register(ctx, opts)
		if err != nil {
			return err
		}
		for _, p := range result.Projects {
			if reg := p.Registration; reg != nil {
				for _, item := range reg.Items {
					fmt.Println(item.Name, item.Status)
				}
			}
		}
		return nil
	case "status", "send":
		opts.Registration = "verify-only"
	default:
		return errors.New("invalid mode")
	}
	client, err := corgi.Connect(ctx, opts)
	if err != nil {
		return err
	}
	defer client.Close()
	agent := client.Agent("invoice-reviewer")
	off := agent.Subscribe(func(e corgi.StatusEvent) { fmt.Println(e.Type, e.After.Online, e.Reason) })
	defer off()
	if err := client.Refresh(ctx); err != nil {
		return err
	}
	err = agent.WaitUntilAvailable(ctx)
	s := agent.Status()
	fmt.Println(s.Enabled, s.Online, s.Available, s.Ready, s.BindingRevision, s.Reason)
	if err == nil && len(next) == 1 {
		_, err = client.ReloadManifest(ctx, corgi.ManifestInput{Path: next[0]}, corgi.WhenApproved)
		if err == nil {
			info := agent.Info()
			fmt.Println(info.ActiveRevision, info.DesiredRevision, info.PendingApproval)
		}
	}
	if err != nil || mode == "status" {
		return err
	}
	task, err := agent.SendMessage(ctx, corgi.SendMessageRequest{
		Message: corgi.Message{Parts: []corgi.Part{corgi.NewDataPart(map[string]any{"invoice": "範例發票"})}},
	})
	if err != nil {
		return err
	}
	fmt.Println(task.ID, task.Status.State)
	return nil
}
