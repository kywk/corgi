package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/whippet/corgi"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	key, err := base64.StdEncoding.DecodeString(os.Getenv("GATEWAY_ENCRYPTION_KEY"))
	if err != nil {
		return errors.New("GATEWAY_ENCRYPTION_KEY must be base64")
	}
	var a2a *gateway.A2AConfig
	if raw := os.Getenv("GATEWAY_A2A_CONFIG"); raw != "" {
		a2a = new(gateway.A2AConfig)
		decoder := json.NewDecoder(strings.NewReader(raw))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(a2a); err != nil {
			return fmt.Errorf("decode GATEWAY_A2A_CONFIG: %w", err)
		}
		if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
			return errors.New("GATEWAY_A2A_CONFIG must contain one JSON object")
		}
	}
	adminToken := os.Getenv("GATEWAY_ADMIN_TOKEN")
	monitor, err := monitorSettings(os.Getenv("GATEWAY_METRICS_ADDR"), os.Getenv("GATEWAY_METRICS_TOKEN"), adminToken)
	if err != nil {
		return err
	}
	var metrics *gateway.MetricsConfig
	if monitor != nil {
		metrics = new(gateway.MetricsConfig)
	}
	app, err := gateway.Open(ctx, gateway.Config{
		DatabaseURL: os.Getenv("GATEWAY_DATABASE_URL"), AdminToken: adminToken, Metrics: metrics,
		EncryptionKey: key, AdminOrigin: os.Getenv("GATEWAY_ADMIN_ORIGIN"), A2A: a2a,
	})
	if err != nil {
		return err
	}
	defer app.Close()
	addr := os.Getenv("GATEWAY_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	handler := app.Handler()
	if dir := os.Getenv("GATEWAY_ADMIN_DIR"); dir != "" {
		index, err := os.Stat(filepath.Join(dir, "index.html"))
		if err != nil || !index.Mode().IsRegular() {
			return errors.New("GATEWAY_ADMIN_DIR must contain a built admin index.html")
		}
		mux := http.NewServeMux()
		mux.Handle("/v1/", handler)
		mux.Handle("/healthz", handler)
		if a2a != nil {
			mux.Handle(gateway.A2APath, handler)
			mux.Handle(gateway.A2APath+"/{$}", handler)
			mux.Handle(gateway.A2AAgentCardPath, handler)
		}
		mux.Handle("/", http.FileServer(http.Dir(dir)))
		handler = mux
	}
	server := &http.Server{
		Addr: addr, Handler: handler,
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		WriteTimeout: 75 * time.Second, IdleTimeout: 60 * time.Second,
	}
	done := make(chan error, 2)
	defer server.Close()
	go func() { done <- server.ListenAndServe() }()
	var metricsServer *http.Server
	if monitor != nil {
		metricsServer = monitor.server(app.MetricsHandler())
		defer metricsServer.Close()
		go func() { done <- metricsServer.ListenAndServe() }()
		log.Printf("gateway: metrics listening on %s", monitor.addr)
	}
	log.Printf("gateway: listening on %s", addr)
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := server.Shutdown(shutdown)
		if metricsServer != nil {
			err = errors.Join(err, metricsServer.Shutdown(shutdown))
		}
		return err
	}
}
