package main

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
)

// mountHealth serves the probes of every mode. They are for load balancers and
// service managers, so they need no credentials and name no addresses.
func (g gateway) mountHealth(mux *http.ServeMux) {
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeHealth(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		report, code := map[string]string{"status": "ok", "database": "ok", "redis": "ok"}, http.StatusOK
		for name, ping := range map[string]func(context.Context) error{
			"database": g.pool.Ping,
			"redis":    func(ctx context.Context) error { return g.redis.Ping(ctx).Err() },
		} {
			if ping(ctx) != nil {
				report[name], report["status"], code = "unavailable", "unavailable", http.StatusServiceUnavailable
			}
		}
		writeHealth(w, code, report)
	})
}

func writeHealth(w http.ResponseWriter, code int, report map[string]string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(report)
}
