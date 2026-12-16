package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"time"

	corgi "github.com/whippet/corgi/sdks/go"
)

func main() {
	timeout := 45 * time.Second
	if os.Getenv("CORGI_SP2_LIVE") == "1" {
		timeout = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	id, err := run(ctx)
	cancel()
	if err != nil {
		var problem *corgi.SDKError
		if errors.As(err, &problem) {
			fmt.Fprintln(os.Stderr, "子專案操作失敗", problem.Code)
		} else {
			fmt.Fprintln(os.Stderr, "子專案操作失敗，請檢查連線與回應")
		}
		os.Exit(1)
	}
	if id != "" {
		fmt.Println(id)
	}
}

func run(ctx context.Context) (string, error) {
	client, err := corgi.NewSubprojectClient(ctx, corgi.Options{
		Endpoint: os.Getenv("CORGI_ENDPOINT"), APIKey: os.Getenv("CORGI_API_KEY"),
		Projects: []string{os.Getenv("CORGI_PARENT")}, AllowInsecureHTTP: true, // SDK 僅允許 loopback HTTP。
	})
	if err != nil {
		return "", err
	}
	external := os.Getenv("CORGI_EXTERNAL_ID")
	if os.Getenv("CORGI_SP2_LIVE") == "1" {
		return "", live(ctx, client, external)
	}
	return create(ctx, client, external)
}

func create(ctx context.Context, client *corgi.SubprojectClient, external string) (string, error) {
	var key [16]byte
	if _, err := rand.Read(key[:]); err != nil {
		return "", err
	}
	req := corgi.CreateSubprojectRequest{ExternalProjectID: external, Name: "結帳流程測試", IdempotencyKey: hex.EncodeToString(key[:])}
	first, err := client.CreateSubproject(ctx, req)
	if err != nil {
		return "", err
	}
	replay, err := client.CreateSubproject(ctx, req)
	if err != nil {
		return "", err
	}
	found, err := client.Subproject(ctx, req.ExternalProjectID)
	if err != nil {
		return "", err
	}
	detail, err := client.GetSubproject(ctx, found.ID)
	if err != nil {
		return "", err
	}
	for _, item := range []*corgi.SubprojectSummary{first, replay, found, &detail.SubprojectSummary} {
		if item.ID != first.ID || item.ParentProjectID != first.ParentProjectID || item.ExternalProjectID != req.ExternalProjectID || item.Status != "PENDING_CONFIGURATION" {
			return "", errors.New("unexpected subproject or status")
		}
	}
	return first.ID, nil
}

func live(ctx context.Context, client *corgi.SubprojectClient, external string) error {
	ids := []string{external, external + "-B"}
	var projects, tasks [2]string
	for i, id := range ids {
		project, err := create(ctx, client, id)
		if err != nil {
			return err
		}
		projects[i] = project
	}
	if projects[0] == projects[1] {
		return errors.New("duplicate project")
	}
	fmt.Println("SP2_CREATED", projects[0], projects[1])
	input := bufio.NewScanner(os.Stdin)
	if !input.Scan() || input.Text() != "ENABLED" {
		return errors.New("expected ENABLED")
	}
	var children [2]*corgi.Subproject
	for i, id := range ids {
		child, err := client.Open(ctx, id)
		if err != nil {
			return err
		}
		defer child.Close()
		children[i] = child
		detail, err := child.Status(ctx)
		if err != nil {
			return err
		}
		agents := map[string]corgi.AgentStatus{}
		for _, a := range detail.Agents {
			agents[a.Name] = a
		}
		if detail.ID != projects[i] || detail.Status != "PARTIALLY_AVAILABLE" || !agents["writer"].Available || agents["reviewer"].Available || agents["reviewer"].Reason != "agent_not_configured" {
			return errors.New("unexpected partial availability")
		}
	}
	req := corgi.SendMessageRequest{Message: corgi.Message{Parts: []corgi.Part{corgi.NewDataPart(map[string]string{"note_id": "welcome"})}}}
	for i, child := range children {
		_, err := child.Invoke(ctx, "reviewer", req)
		var problem *corgi.SDKError
		if !errors.As(err, &problem) || problem.Code != "agent_not_configured" || problem.Retryable || problem.ExternalProjectID != ids[i] || problem.AgentName != "reviewer" {
			return errors.New("expected unconfigured reviewer")
		}
	}
	for i, child := range children {
		task, err := child.Invoke(ctx, "writer", req)
		if err != nil {
			return err
		}
		tasks[i] = task.ID
	}
	if tasks[0] == tasks[1] {
		return errors.New("duplicate task")
	}
	fmt.Println("SP2_SENT", tasks[0], tasks[1])
	if !input.Scan() || input.Text() != "CLOSE" {
		return errors.New("expected CLOSE")
	}
	for _, child := range children {
		child.Close()
	}
	fmt.Println("SP2_CLOSED")
	if !input.Scan() || input.Text() != "EXIT" {
		return errors.New("expected EXIT")
	}
	return nil
}
