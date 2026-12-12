package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/whippet/corgi"
)

type metricsListener struct {
	addr string
	hash [sha256.Size]byte
}

func monitorSettings(addr, token, adminToken string, admin gateway.AdminConfig) (*metricsListener, error) {
	if addr == "" {
		return nil, nil
	}
	if len(token) < 32 || strings.ContainsAny(token, " \t\r\n") || isAdminSecret(token, adminToken, admin) {
		return nil, errors.New("GATEWAY_METRICS_ADDR requires a distinct GATEWAY_METRICS_TOKEN of at least 32 bytes without spaces")
	}
	return &metricsListener{addr: addr, hash: sha256.Sum256([]byte(token))}, nil
}

func isAdminSecret(token, adminToken string, admin gateway.AdminConfig) bool {
	if token == adminToken || admin.LDAP != nil && token == admin.LDAP.BindPassword {
		return true
	}
	for _, credential := range admin.BootstrapTokens {
		if token == credential.Token {
			return true
		}
	}
	for _, emergency := range admin.EmergencyTokens {
		if token == emergency {
			return true
		}
	}
	return false
}

func (m *metricsListener) server(metrics http.Handler) *http.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		hash := sha256.Sum256([]byte(token))
		if !strings.EqualFold(scheme, "Bearer") || subtle.ConstantTimeCompare(hash[:], m.hash[:]) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		metrics.ServeHTTP(w, r)
	})
	return &http.Server{
		Addr: m.addr, Handler: mux, ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second,
	}
}

// A malformed optional endpoint must not prevent the gateway from starting.
func startOTLP(app *gateway.Gateway, endpoint string) func() {
	if endpoint == "" {
		return func() {}
	}
	stop, err := app.EnableOTLP(endpoint)
	if err != nil {
		log.Print("gateway: OTLP traces disabled, check OTEL_EXPORTER_OTLP_TRACES_ENDPOINT")
		return func() {}
	}
	return stop
}
