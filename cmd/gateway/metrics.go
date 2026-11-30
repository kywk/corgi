package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"
	"time"
)

type metricsListener struct {
	addr string
	hash [sha256.Size]byte
}

func monitorSettings(addr, token, adminToken string) (*metricsListener, error) {
	if addr == "" {
		return nil, nil
	}
	if len(token) < 32 || strings.ContainsAny(token, " \t\r\n") || token == adminToken {
		return nil, errors.New("GATEWAY_METRICS_ADDR requires a distinct GATEWAY_METRICS_TOKEN of at least 32 bytes without spaces")
	}
	return &metricsListener{addr: addr, hash: sha256.Sum256([]byte(token))}, nil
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
