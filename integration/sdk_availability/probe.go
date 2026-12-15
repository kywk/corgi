//go:build ignore

package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	corgi "github.com/whippet/corgi/sdks/go"
)

func main() {
	in := bufio.NewScanner(os.Stdin)
	in.Scan()
	ctx := context.Background()
	client, err := corgi.Connect(ctx, corgi.Options{
		Endpoint: os.Args[1], APIKey: in.Text(), Projects: os.Args[2:],
		AllowInsecureHTTP: true, RefreshInterval: 200 * time.Millisecond,
	})
	if err != nil {
		os.Exit(1)
	}
	defer client.Close()
	for in.Scan() {
		f := strings.Fields(in.Text())
		p := client.Project(f[1])
		a := p.Agent(f[2])
		if f[0] == "status" {
			s := a.Status()
			if !p.IsAvailable() {
				fmt.Println(p.Status().State)
			} else if s.State == corgi.Available {
				fmt.Println("ready")
			} else {
				fmt.Println(s.Reason, s.Enabled)
			}
			continue
		}
		task, err := a.SendMessage(ctx, corgi.SendMessageRequest{
			Message: corgi.Message{MessageID: f[3], Role: "ROLE_USER",
				Parts: []corgi.Part{corgi.NewDataPart(map[string]any{"note_id": "welcome"})}},
			Configuration: &corgi.SendMessageConfig{ReturnImmediately: true},
		})
		if e, ok := corgi.IsAPIError(err); ok {
			fmt.Println(e.StatusCode, e.Code)
			continue
		}
		switch err.(type) {
		case nil:
			fmt.Println("task", task.ID)
		case *corgi.AgentUnavailableError:
			fmt.Println("agent")
		case *corgi.ProjectUnavailableError:
			fmt.Println("project")
		default:
			fmt.Printf("unexpected %T\n", err)
		}
	}
}
