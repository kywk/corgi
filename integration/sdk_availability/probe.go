//go:build ignore

package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync/atomic"

	corgi "github.com/whippet/corgi/sdks/go"
)

func main() {
	in := bufio.NewScanner(os.Stdin)
	cert, err := os.ReadFile(os.Getenv("SSL_CERT_FILE"))
	roots := x509.NewCertPool()
	if err != nil || !roots.AppendCertsFromPEM(cert) || !in.Scan() {
		os.Exit(1)
	}
	ctx := context.Background()
	client, err := corgi.Connect(ctx, corgi.Options{
		Endpoint: os.Args[1], APIKey: in.Text(), Registration: "verify-only",
		Manifest:   &corgi.ManifestInput{Path: os.Args[2]},
		HTTPClient: &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}}},
	})
	if err != nil {
		os.Exit(1)
	}
	defer client.Close()
	var recovered atomic.Bool
	unsubscribe := client.Subscribe(func(e corgi.StatusEvent) {
		if e.Type == "connectionChanged" && e.Before.State == corgi.Degraded && e.After.State == corgi.Connected {
			recovered.Store(true)
		}
	})
	defer unsubscribe()
	var lastContext string
	for in.Scan() {
		f := strings.Fields(in.Text())
		a := client.Agent(f[1])
		switch f[0] {
		case "status":
			s := a.Status()
			fmt.Printf("%s %t %s %t %t %s@%d %s\n", s.Connection, s.Enabled, s.Online, s.Available, s.Ready, s.BindingID, s.BindingRevision, s.Registration)
		case "recovered":
			fmt.Println(recovered.Load())
		case "reason":
			fmt.Println(a.Status().Reason)
		case "send", "follow":
			var contextID string
			if f[0] == "follow" {
				contextID = lastContext
			}
			task, err := a.SendMessage(ctx, corgi.SendMessageRequest{Message: corgi.Message{MessageID: f[2], ContextID: contextID, Role: "ROLE_USER", Parts: []corgi.Part{corgi.NewDataPart(map[string]any{"note_id": "welcome"})}}})
			var blocked *corgi.AgentUnavailableError
			var project *corgi.ProjectUnavailableError
			var api *corgi.APIError
			switch {
			case err == nil:
				lastContext = task.ContextID
				fmt.Println("task", task.ID)
			case errors.As(err, &api):
				fmt.Println("HTTP", api.StatusCode, api.Code)
			case errors.As(err, &blocked), errors.As(err, &project):
				fmt.Println("blocked")
			default:
				fmt.Printf("unexpected %T\n", err)
			}
		}
	}
}
