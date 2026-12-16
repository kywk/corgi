package corgi_test

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	corgi "github.com/whippet/corgi/sdks/go"
)

// The manifest declares invoice-reviewer. The credential needs invoke and resume.
func ExampleAgentClient_ResumeInput() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	client, err := corgi.Connect(ctx, corgi.Options{
		Endpoint: os.Getenv("CORGI_ENDPOINT"), APIKey: os.Getenv("CORGI_API_KEY"),
		Manifest: &corgi.ManifestInput{Path: "corgi.yaml"}, Registration: "verify-only",
	})
	if err != nil {
		log.Print(err)
		return
	}
	defer client.Close()
	agent := client.Agent("invoice-reviewer")
	if err := agent.WaitUntilReady(ctx); err != nil {
		log.Print(err)
		return
	}
	task, err := agent.SendMessage(ctx, corgi.SendMessageRequest{
		Message: corgi.Message{Parts: []corgi.Part{corgi.NewTextPart("檢查發票必填欄位")}},
	})
	if err != nil {
		log.Print(err)
		return
	}
	if task.Status.State == "input_required" {
		task, err = agent.ResumeInput(ctx, task.ID, task.ContextID, map[string]any{"currency": "TWD"})
		if err != nil {
			log.Print(err)
			return
		}
	}
	fmt.Println(task.ID, task.Status.State)
}

func ExampleAgentClient_StreamMessage() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	client, err := corgi.Connect(ctx, corgi.Options{
		Endpoint: os.Getenv("CORGI_ENDPOINT"), APIKey: os.Getenv("CORGI_API_KEY"),
		Projects: []string{"accounting"},
	})
	if err != nil {
		log.Print(err)
		return
	}
	defer client.Close()
	agent := client.Project("accounting").Agent("invoice-reviewer")
	if err := agent.WaitUntilReady(ctx); err != nil {
		log.Print(err)
		return
	}
	stream, err := agent.StreamMessage(ctx, corgi.SendMessageRequest{
		Message: corgi.Message{Parts: []corgi.Part{corgi.NewDataPart(map[string]any{"currency": "TWD"})}},
	})
	if err != nil {
		log.Print(err)
		return
	}
	defer stream.Close()
	for stream.Next() {
		task := stream.Event().Task
		fmt.Println(task.ID, task.Status.State)
	}
	if err := stream.Err(); err != nil {
		log.Print(err)
	}
}

func ExampleConnection_ReloadManifest() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client, err := corgi.Connect(ctx, corgi.Options{
		Endpoint: os.Getenv("CORGI_ENDPOINT"), APIKey: os.Getenv("CORGI_API_KEY"),
		Manifest: &corgi.ManifestInput{Path: "corgi.yaml"}, Registration: "verify-only",
		HeartbeatProfile: "standard", RequireOnline: true,
	})
	if err != nil {
		log.Print(err)
		return
	}
	defer client.Close()
	agent := client.Agent("invoice-reviewer")
	off := client.Subscribe(func(e corgi.StatusEvent) {
		if e.Type == "bindingChanged" {
			fmt.Println(e.Alias, e.Before.BindingRevision, e.After.BindingRevision)
		}
	})
	defer off()
	wait, stop := context.WithTimeout(ctx, time.Minute)
	defer stop()
	if err := agent.WaitUntilAvailable(wait); err != nil {
		log.Print(err)
		return
	}
	diff, err := client.ReloadManifest(wait, corgi.ManifestInput{Path: "next.yaml"}, corgi.WhenApproved)
	if err != nil {
		log.Print(err)
		return
	}
	status := agent.Info()
	fmt.Println(diff.Changed, status.ActiveRevision, status.DesiredRevision, status.PendingApproval)
}
