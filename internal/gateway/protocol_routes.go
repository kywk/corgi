package gateway

import (
	"context"
	"encoding/base64"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/whippet/corgi/internal/protocol/a2a"
	"github.com/whippet/corgi/internal/protocol/mcp"
)

type protocolInternal struct{}

func (g *Gateway) protocolRoutes() {
	g.consumerAvailabilityRoutes()
	g.childTaskRoutes()
	g.mux.HandleFunc("POST /v1/projects/{project}/messages:send", g.nativeInvocation(false))
	g.mux.HandleFunc("POST /v1/projects/{project}/messages:stream", g.nativeInvocation(true))
	if g.publicBase == "" {
		return
	}
	g.route("GET /v1/projects/{project}/agents", gateConsumer, "", publishedAgents)
	g.mux.HandleFunc("/v1/projects/{project}/agents/{alias}/", g.protocolRequest)
	g.mux.HandleFunc("/v1/projects/{project}/mcp", g.protocolRequest)
	if g.oauth != nil {
		g.mux.HandleFunc("GET /.well-known/oauth-protected-resource/v1/projects/{project}/mcp", func(w http.ResponseWriter, r *http.Request) {
			writeReply(w, respond(200, map[string]any{"resource": g.publicBase + "/v1/projects/" + url.PathEscape(r.PathValue("project")) + "/mcp", "authorization_servers": []string{g.oauth.issuer}, "bearer_methods_supported": []string{"header"}}))
		})
	}
}

func publishedAgents(op *operation) (reply, error) {
	p := op.actor
	entries, err := op.effectivePublications(Scope{WorkspaceID: p.WorkspaceID, ProjectID: p.ProjectID}, "")
	if err != nil {
		return reply{}, err
	}
	type item struct {
		Alias   string `json:"alias"`
		CardURL string `json:"card_url"`
	}
	items := []item{}
	versions := []int64{}
	for _, entry := range entries {
		if p.allows("discover", entry.Alias) {
			items = append(items, item{entry.Alias, op.gateway.publicBase + "/" + entry.CardPath})
			versions = append(versions, entry.Revision)
		}
	}
	binding := base64.RawURLEncoding.EncodeToString(jsonHash([]any{p.WorkspaceID, p.ProjectID, p.consumerID, p.principalID, items, versions}))
	q := op.request.URL.Query()
	if len(q) > 1 || len(q) == 1 && len(q["cursor"]) != 1 {
		return reply{}, invalid("Invalid catalog query")
	}
	n := 0
	if cursor := q.Get("cursor"); cursor != "" {
		token, e := base64.RawURLEncoding.DecodeString(cursor)
		if e != nil {
			return reply{}, invalid("Invalid cursor")
		}
		offset, e := op.gateway.openCredential("agent-catalog", binding, token)
		if e != nil {
			return reply{}, invalid("Invalid cursor")
		}
		n, e = strconv.Atoi(offset)
		if e != nil || n < 0 || n >= len(items) {
			return reply{}, invalid("Invalid cursor")
		}
	}
	end := min(n+50, len(items))
	out := map[string]any{"items": items[n:end]}
	if end < len(items) {
		raw, e := op.gateway.sealCredential("agent-catalog", binding, strconv.Itoa(end))
		if e != nil {
			return reply{}, e
		}
		out["next_cursor"] = base64.RawURLEncoding.EncodeToString(raw)
	}
	return respond(200, out), nil
}

func (g *Gateway) protocolRequest(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	ref := r.PathValue("project")
	isMCP := r.PathValue("alias") == ""
	var projectID string
	_, err := g.execute(r, gateConsumer, "", func(op *operation) (reply, error) {
		projectID = op.actor.ProjectID
		return reply{}, nil
	})
	if err != nil {
		var fault *apiError
		if !errors.As(err, &fault) {
			fault = errInternal
		}
		if fault.status == 401 {
			challenge := "Bearer"
			if isMCP && g.oauth != nil {
				challenge += ` resource_metadata="` + g.publicBase + `/.well-known/oauth-protected-resource/v1/projects/` + url.PathEscape(ref) + `/mcp"`
			}
			w.Header().Set("WWW-Authenticate", challenge)
		}
		var rate *keyRateLimitError
		if errors.As(err, &rate) {
			w.Header().Set("Retry-After", rate.retryAfter)
		}
		writeError(w, fault)
		return
	}
	// Pin the resolved ID across every transaction in the same protocol request.
	r = r.Clone(context.WithValue(r.Context(), protocolInternal{}, true))
	r.SetPathValue("project", projectID)
	s := &protocolService{g: g, r: r}
	var h http.Handler
	if isMCP {
		h = mcp.Handler(s)
	} else {
		alias := r.PathValue("alias")
		if !publicationAlias.MatchString(alias) {
			http.NotFound(w, r)
			return
		}
		// The generic A2A adapter receives a local path and advertises the canonical base.
		r.URL.Path = strings.TrimPrefix(r.URL.Path, "/v1/projects/"+ref)
		r.URL.RawPath = ""
		h = a2a.Handler(s, g.publicBase+"/v1/projects/"+projectID, alias)
	}
	out := &protocolResponse{ResponseWriter: w}
	h.ServeHTTP(out, r)
	if !out.failed && out.written && r.Context().Err() == nil {
		for _, ack := range s.receipts {
			if ack() != nil {
				log.Print("artifact delivery acknowledgement failed")
			}
		}
	}
}

type protocolResponse struct {
	http.ResponseWriter
	written, failed bool
}

func (w *protocolResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *protocolResponse) WriteHeader(code int) {
	w.failed = w.failed || code >= 400
	w.ResponseWriter.WriteHeader(code)
}
func (w *protocolResponse) Write(b []byte) (int, error) {
	n, e := w.ResponseWriter.Write(b)
	w.written = w.written || n > 0
	w.failed = w.failed || e != nil || n != len(b)
	return n, e
}
func (w *protocolResponse) Flush() {
	if http.NewResponseController(w.ResponseWriter).Flush() != nil {
		w.failed = true
	}
}

func (g *Gateway) startProtocolWorkers(ctx context.Context) {
	if g.publicBase == "" {
		return
	}
	run := func(name string, next func(context.Context) (bool, error)) {
		g.background.Add(1)
		go func() {
			defer g.background.Done()
			for ctx.Err() == nil {
				worked, err := next(ctx)
				if ctx.Err() != nil {
					return
				}
				if err != nil {
					log.Printf("gateway: %s processing failed", name)
				}
				if worked && err == nil {
					continue
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(time.Second):
				}
			}
		}()
	}
	if len(g.remoteConfig) > 0 {
		run("remote", func(ctx context.Context) (bool, error) { return g.dispatchRemote(ctx, a2aTransport{}) })
	}
	run("push", g.deliverPush)
}
