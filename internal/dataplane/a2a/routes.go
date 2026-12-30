package a2a

import (
	"context"
	"crypto/ed25519"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2acrypto"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
	"github.com/whippet/corgi/internal/platform/httpkit"
	"github.com/whippet/corgi/internal/protocol"
	"github.com/whippet/corgi/internal/scheduler"
)

const ReceiptURI = scheduler.ReceiptURI
const ResourcesURI = "https://corgi.internal/ext/resources/v1"

// Revision is one version that the latest attempt was given. Confirmed means
// the Agent reported loading exactly this content.
type Revision struct {
	ResourceID string `json:"resourceId"`
	Slug       string `json:"slug"`
	Revision   int64  `json:"revision"`
	SHA256     string `json:"sha256"`
	Confirmed  bool   `json:"confirmed"`
}
type Resources struct {
	Skills    []Revision `json:"skills"`
	Harnesses []Revision `json:"harnesses"`
}

// Evidence loads the immutable execution snapshot and scheduler-signed receipt
// for this caller's task, never the current catalog revision.
type Evidence func(context.Context, protocol.Task) (*scheduler.Receipt, *Resources, error)

func (h handler) attach(ctx context.Context, t protocol.Task, out *a2a.Task) error {
	if len(h.extensions) == 0 {
		return nil
	}
	out.Metadata = map[string]any{}
	if h.extensions[ReceiptURI] || h.extensions[ResourcesURI] {
		if err := h.attachEvidence(ctx, t, out); err != nil {
			return err
		}
	}
	if h.extensions[UsageURI] {
		return h.attachUsage(ctx, t, out)
	}
	return nil
}

func (h handler) attachEvidence(ctx context.Context, t protocol.Task, out *a2a.Task) error {
	if h.evidence == nil {
		return protocol.ErrMissing
	}
	receipt, resources, err := h.evidence(ctx, t)
	if err != nil {
		return err
	}
	if h.extensions[ReceiptURI] && receipt != nil {
		if receipt.TaskID != t.ID || receipt.JWS == "" {
			return protocol.ErrInvalid
		}
		out.Metadata[ReceiptURI] = receipt
	}
	if h.extensions[ResourcesURI] && resources != nil {
		out.Metadata[ResourcesURI] = resources
	}
	return nil
}

// Session must be bound afresh to one authenticated caller and canonical project.
type Session struct {
	checkRead func(context.Context, string) error
	lookup    initialLookup
	// workspaceID is empty when a caller builds the session by hand.
	workspaceID string
	ProjectID   string
	Service     protocol.TargetService
	Evidence    Evidence
	Usage       Usage
}
type Bind func(*http.Request, string) (Session, error)

func (bind Bind) Authorize(w http.ResponseWriter, r *http.Request) (Session, bool) {
	project := r.PathValue("projectId")
	if project == "" || strings.ContainsAny(project, "/\\") {
		http.NotFound(w, r)
		return Session{}, false
	}
	s, err := bind(r, project)
	if err != nil || s.ProjectID != project || s.Service == nil {
		code := http.StatusForbidden
		if errors.Is(err, protocol.ErrAuth) {
			code = 401
			w.Header().Set("WWW-Authenticate", "Bearer")
		}
		httpkit.WriteProblem(w, httpkit.ProblemDetail{Status: code})
		return Session{}, false
	}
	return s, true
}

const (
	agentPath = "/v1/projects/{projectId}/agents/{alias}"
	cardPath  = agentPath + "/.well-known/agent-card.json"
	rpcPath   = agentPath + "/a2a"
	restPath  = agentPath + "/http/{operation...}"
)

// Mount leaves the alias itself to control-plane discovery.
func Mount(mux *http.ServeMux, h http.Handler) {
	for _, pattern := range []string{cardPath, rpcPath, restPath} {
		mux.Handle(pattern, h)
	}
}

// negotiate echoes each supported extension once and counts recovery requests,
// which configureRecovery validates separately.
func (h handler) negotiate(w http.ResponseWriter, r *http.Request) (recovery int) {
	for _, header := range r.Header.Values("A2A-Extensions") {
		for uri := range strings.SplitSeq(header, ",") {
			switch uri = strings.TrimSpace(uri); uri {
			case RecoveryURI:
				recovery++
			case ReceiptURI, ResourcesURI, UsageURI:
				if !h.extensions[uri] {
					h.extensions[uri] = true
					w.Header().Add("A2A-Extensions", uri)
				}
			}
		}
	}
	return recovery
}

func (h handler) serveCard(w http.ResponseWriter, r *http.Request) {
	c, err := h.GetExtendedAgentCard(r.Context(), nil)
	if err != nil {
		status := 500
		switch err {
		case a2a.ErrUnauthorized:
			status = 403
		case a2a.ErrUnauthenticated:
			status = 401
		case a2a.ErrTaskNotFound:
			status = 404
		}
		httpkit.WriteProblem(w, httpkit.ProblemDetail{Status: status})
		return
	}
	a2asrv.NewStaticAgentCardHandler(c, a2asrv.WithAgentCardCacheControl("private, no-store")).ServeHTTP(w, r)
}

func validPublicBase(base string) bool {
	u, err := url.Parse(base)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && u.Fragment == ""
}

// Handler uses only the configured public origin and deployment prefix for signed URLs.
func Handler(bind Bind, publicBase, keyID string, key ed25519.PrivateKey) (http.Handler, error) {
	if !validPublicBase(publicBase) || len(key) != ed25519.PrivateKeySize || keyID == "" || bind == nil {
		return nil, protocol.ErrInvalid
	}
	signer, err := a2acrypto.NewSigner(a2acrypto.SignerConfig{PrivateKey: key, KeyID: keyID})
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	Mount(mux, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		alias := r.PathValue("alias")
		if strings.ContainsAny(alias, "/\\") || alias == "." || alias == ".." {
			http.NotFound(w, r)
			return
		}
		session, ok := bind.Authorize(w, r)
		if !ok {
			return
		}
		base := strings.TrimRight(publicBase, "/") + "/v1/projects/" + url.PathEscape(session.ProjectID) + "/agents/" + url.PathEscape(alias)
		h := handler{checkRead: session.checkRead, service: session.Service, alias: alias, base: base, signer: signer, evidence: session.Evidence, usage: session.Usage, extensions: map[string]bool{}}
		recoveryCount := h.negotiate(w, r)
		if !h.configureRecovery(w, r, session.lookup, recoveryCount) {
			httpkit.WriteProblem(w, httpkit.ProblemDetail{Status: 400})
			return
		}
		h.serve(w, r)
	}))
	return mux, nil
}

func (h handler) serve(w http.ResponseWriter, r *http.Request) {
	switch r.Pattern {
	case cardPath:
		if allow(w, r, "GET") {
			h.serveCard(w, r)
		}
	case rpcPath:
		if allow(w, r, "POST") {
			serveLimited(a2asrv.NewJSONRPCHandler(h), w, r)
		}
	case restPath:
		h.serveREST(w, r)
	}
}

func allow(w http.ResponseWriter, r *http.Request, method string) bool {
	if r.Method == method {
		return true
	}
	w.Header().Set("Allow", method)
	w.WriteHeader(405)
	return false
}

func (h handler) serveREST(w http.ResponseWriter, r *http.Request) {
	op := r.PathValue("operation")
	if !strings.HasPrefix(op, "v1/") {
		http.NotFound(w, r)
		return
	}
	path := strings.TrimPrefix(op, "v1")
	if path == "/card" {
		path = "/extendedAgentCard"
	}
	r = r.Clone(r.Context())
	r.URL.Path, r.URL.RawPath = path, ""
	serveLimited(a2asrv.NewRESTHandler(h), w, r)
}

// serveLimited turns a rate limit raised inside the SDK into HTTP 429.
func serveLimited(sdk http.Handler, w http.ResponseWriter, r *http.Request) {
	var rateTrap atomic.Pointer[RateLimitError]
	r = r.WithContext(withRateLimitTrap(r.Context(), &rateTrap))
	sdk.ServeHTTP(&streamWriter{ResponseWriter: w, rateTrap: &rateTrap}, r)
}

// Clear httpkit's short write deadline only when the SDK commits an SSE
// response. JSON-RPC streams share a URL with ordinary requests.
type streamWriter struct {
	http.ResponseWriter
	rateTrap    *atomic.Pointer[RateLimitError]
	started     bool
	intercepted bool
}

func (w *streamWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *streamWriter) start() {
	if w.started {
		return
	}
	w.started = true
	if w.rateTrap != nil {
		if rl := w.rateTrap.Load(); rl != nil {
			w.intercepted = true
			w.ResponseWriter.Header().Del("Content-Type")
			w.ResponseWriter.Header().Set("Retry-After", strconv.Itoa(max(rl.RetryAfter, 1)))
			httpkit.WriteProblem(w.ResponseWriter, httpkit.ProblemDetail{
				Status: http.StatusTooManyRequests,
				Type:   "https://corgi.internal/errors/rate-limited",
				Title:  "Too Many Requests",
				Detail: rl.Error(),
			})
			return
		}
	}
	if strings.HasPrefix(w.Header().Get("Content-Type"), "text/event-stream") {
		_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
	}
}
func (w *streamWriter) WriteHeader(code int) {
	w.start()
	if w.intercepted {
		return
	}
	w.ResponseWriter.WriteHeader(code)
}
func (w *streamWriter) Write(b []byte) (int, error) {
	w.start()
	if w.intercepted {
		return len(b), nil
	}
	return w.ResponseWriter.Write(b)
}
func (w *streamWriter) Flush() {
	w.start()
	if w.intercepted {
		return
	}
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}
