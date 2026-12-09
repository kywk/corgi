// gateway-fixture serves the real Gateway for local outbound-session checks.
package main

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/whippet/corgi"
)

type actorContextKey struct{}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context) error {
	key, err := base64.StdEncoding.DecodeString(os.Getenv("GATEWAY_ENCRYPTION_KEY"))
	if err != nil || len(key) != 32 {
		return errors.New("fixture requires a 32-byte encryption key")
	}
	adminToken, metricsToken := os.Getenv("OS_ADMIN_TOKEN"), os.Getenv("OS_METRICS_TOKEN")
	if adminToken == "" || metricsToken == "" {
		return errors.New("fixture requires admin and metrics credentials")
	}
	var admin gateway.AdminConfig
	if raw := os.Getenv("GATEWAY_ADMIN_CONFIG"); raw != "" && json.Unmarshal([]byte(raw), &admin) != nil {
		return errors.New("invalid fixture admin configuration")
	}
	admin.Identity = func(r *http.Request) (gateway.AdminIdentity, error) {
		actor, _ := r.Context().Value(actorContextKey{}).(string)
		if actor == "" {
			return gateway.AdminIdentity{}, nil
		}
		return gateway.AdminIdentity{Actor: gateway.Actor{Kind: "human", ID: actor},
			Assignments: []gateway.RoleAssignment{{ID: actor, Role: "superadmin"}}}, nil
	}
	var timeout time.Duration
	if raw := os.Getenv("GATEWAY_MODEL_CALL_TIMEOUT"); raw != "" {
		seconds, err := strconv.Atoi(raw)
		if err != nil || seconds < 10 || seconds > 3600 {
			return errors.New("fixture model timeout must be between 10 and 3600 seconds")
		}
		timeout = time.Duration(seconds) * time.Second
	}
	app, err := gateway.OpenWithMetrics(ctx, gateway.Config{
		DatabaseURL: os.Getenv("GATEWAY_DATABASE_URL"), EncryptionKey: key, ModelCallTimeout: timeout,
	}, admin)
	if err != nil {
		return err
	}
	defer app.Close()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /fixture-provider/v1/models", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"assistant"}]}`))
	})
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if authenticated(r, adminToken) {
			actor := "fixture-author"
			if r.Header.Get("X-Integration-Actor") == "fixture-reviewer" {
				actor = "fixture-reviewer"
			}
			r = r.Clone(context.WithValue(r.Context(), actorContextKey{}, actor))
			r.Header.Del("Authorization")
		}
		app.Handler().ServeHTTP(w, r)
	}))
	metrics := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !authenticated(r, metricsToken) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		app.MetricsHandler().ServeHTTP(w, r)
	})
	return serve(ctx, mux, metrics)
}

func authenticated(r *http.Request, token string) bool {
	return subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) == 1
}

func serve(ctx context.Context, handler, metrics http.Handler) error {
	listeners := make([]net.Listener, 0, 2)
	for _, name := range []string{"GATEWAY_ADDR", "GATEWAY_METRICS_ADDR"} {
		addr := os.Getenv(name)
		host, _, err := net.SplitHostPort(addr)
		ip := net.ParseIP(host)
		if err != nil || ip == nil || !ip.IsLoopback() {
			return errors.New("fixture must listen on loopback")
		}
		listener, err := net.Listen("tcp", addr)
		if err != nil {
			return err
		}
		defer listener.Close()
		listeners = append(listeners, listener)
	}
	errs := make(chan error, 2)
	for i, h := range []http.Handler{handler, metrics} {
		server := &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second}
		defer server.Close()
		go func(listener net.Listener) { errs <- server.Serve(listener) }(listeners[i])
	}
	select {
	case <-ctx.Done():
		return nil
	case err := <-errs:
		return err
	}
}
