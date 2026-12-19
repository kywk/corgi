// Package mcp binds each stateless Streamable HTTP request to a project.
package mcp

import (
	"net/http"

	"github.com/whippet/corgi/internal/dataplane/a2a"
	adapter "github.com/whippet/corgi/internal/protocol/mcp"
)

func Handler(bind a2a.Bind) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/projects/{projectId}/mcp", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		session, ok := bind.Authorize(w, r)
		if !ok {
			return
		}
		adapter.Handler(session.Service).ServeHTTP(w, r)
	})
	return mux
}
