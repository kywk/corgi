// gateway-fixture serves the real Gateway over a Unix socket in a networkless container.
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/whippet/corgi"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context) error {
	provider := os.Getenv("CORGI_N6_PROVIDER_ADDR")
	host, _, err := net.SplitHostPort(provider)
	if err != nil || host != "127.0.0.1" {
		return errors.New("set CORGI_N6_PROVIDER_ADDR to a fixture loopback address")
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return err
	}
	app, err := gateway.OpenWithAdmin(ctx, gateway.Config{
		DatabaseURL: os.Getenv("CORGI_N6_DATABASE"), BootstrapToken: os.Getenv("CORGI_N6_ADMIN_TOKEN"),
		EncryptionKey: key, HeartbeatInterval: time.Second, LeaseTTL: 5 * time.Second,
		A2A: &gateway.A2AConfig{
			PublicURL: "http://gateway/a2a", ProjectID: "a2-primary", WorkspaceID: "qa", AgentID: "a2-notes",
			Description: "Summarize fixture notes.",
		},
	}, gateway.AdminConfig{Identity: fixtureAdminIdentity})
	if err != nil {
		return err
	}
	defer app.Close()
	listener, err := net.Listen("unix", os.Getenv("CORGI_N6_GATEWAY_SOCKET"))
	if err != nil {
		return err
	}
	defer listener.Close()

	mux := http.NewServeMux()
	mux.Handle("/", app.Handler())
	mux.HandleFunc("GET /__n6/provider-unreachable", func(w http.ResponseWriter, r *http.Request) {
		dialer := net.Dialer{Timeout: time.Second}
		conn, err := dialer.DialContext(r.Context(), "tcp4", provider)
		if err != nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		conn.Close()
		w.WriteHeader(http.StatusConflict)
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 3 * time.Second}
	stop := context.AfterFunc(ctx, func() { _ = server.Close() })
	defer stop()
	if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// The fixture socket is private to the networkless replay environment.
func fixtureAdminIdentity(r *http.Request) (gateway.AdminIdentity, error) {
	actor := r.Header.Get("X-Corgi-PT-Actor")
	switch actor {
	case "pt-fixture-author", "pt-fixture-reviewer":
		return gateway.AdminIdentity{
			Actor:       gateway.Actor{Kind: "human", ID: actor},
			Assignments: []gateway.RoleAssignment{{ID: actor, Role: "superadmin"}},
		}, nil
	default:
		return gateway.AdminIdentity{}, nil
	}
}
