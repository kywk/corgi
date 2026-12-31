// Package controlplane implements the v1 HTTP boundary. Authorization and
// state changes belong to the injected domain services.
package controlplane

import (
	"bytes"
	"context"
	"crypto/ed25519"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
	"github.com/whippet/corgi/internal/billing"
	"github.com/whippet/corgi/internal/catalog"
	"github.com/whippet/corgi/internal/events"
	"github.com/whippet/corgi/internal/governance"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/platform/explain"
	"github.com/whippet/corgi/internal/platform/httpkit"
	"github.com/whippet/corgi/internal/scheduler"
)

//go:generate python3 generate.py
//go:embed contract.json
var contract []byte

type route struct {
	Name, Media, Response string
	Status                int
	Required              bool
	Path, Header, Query   []string
	schema, output        *jsonschema.Schema
}

var routes = sync.OnceValue(func() map[string]route {
	var spec struct{ Routes map[string]route }
	var doc map[string]any
	must(json.Unmarshal(contract, &spec))
	must(json.Unmarshal(contract, &doc))
	c := jsonschema.NewCompiler()
	const base = "urn:corgi:requests"
	must(c.AddResource(base, map[string]any{"$defs": doc["$defs"]}))
	for pattern, op := range spec.Routes {
		if op.Response != "" {
			var err error
			op.output, err = c.Compile(base + "#/$defs/" + op.Response)
			must(err)
			spec.Routes[pattern] = op
		}
		if op.Media == "application/json" {
			var err error
			op.schema, err = c.Compile(base + "#/$defs/" + op.Name)
			must(err)
			spec.Routes[pattern] = op
		}
	}
	return spec.Routes
})

func must(err error) {
	if err != nil {
		panic(err)
	}
}

type Config struct {
	PublicURL, AdminBasePath, AdminDir string
	PublicKey                          ed25519.PublicKey
	KeyID                              string
	Directory                          Directory
	Consumer                           func(context.Context, string, string, string) (Caller, error)
	Subprojects                        Subprojects
	Outbound                           http.Handler
	Admin                              Admin
	// Console is public, because the sign-in page needs it.
	Console Console
}

func New(c Config) http.Handler {
	mux := http.NewServeMux()
	for pattern, op := range routes() {
		serve := c.consumer
		if strings.Contains(pattern, " /v1/admin/") {
			serve = c.Admin.handle
		}
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			err := serve(w, r, op)
			if err == nil {
				return
			}
			if statusOf(err) == http.StatusInternalServerError {
				slog.ErrorContext(r.Context(), "control plane request failed", "operation", op.Name, "error", err)
			}
			problem(w, err)
		})
	}
	static := consoleHandler(c)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		p := r.URL.Path
		switch {
		case !cleanPath(p) || strings.ContainsAny(p, "\\\x00") || strings.Contains(strings.ToLower(r.URL.EscapedPath()), "%2f"):
			problem(w, status(400))
		case p != "/v1" && !strings.HasPrefix(p, "/v1/"):
			static.ServeHTTP(w, r)
		case !strings.HasPrefix(p, "/v1/upstream/outbound/"):
			w.Header().Set("Cache-Control", "no-store")
			mux.ServeHTTP(&problemWriter{ResponseWriter: w}, r)
		case c.Outbound == nil:
			problem(w, status(503))
		default:
			c.Outbound.ServeHTTP(w, r)
		}
	})
}

func cleanPath(p string) bool {
	return p == path.Clean(p) || p != "/" && p == path.Clean(p)+"/" && !strings.HasSuffix(p, "//")
}

// Convert errors emitted by ServeMux and ServeContent before their plain
// text bodies are committed. Explicit problem responses pass through.
type problemWriter struct {
	http.ResponseWriter
	replaced bool
}

func (p *problemWriter) WriteHeader(n int) {
	if n >= 400 && p.Header().Get("Content-Type") != "application/problem+json" {
		p.replaced = true
		problem(p.ResponseWriter, status(n))
		return
	}
	p.ResponseWriter.WriteHeader(n)
}
func (p *problemWriter) Write(b []byte) (int, error) {
	if p.replaced {
		return len(b), nil
	}
	return p.ResponseWriter.Write(b)
}
func (p *problemWriter) Unwrap() http.ResponseWriter { return p.ResponseWriter }

type status int

func (s status) Error() string { return http.StatusText(int(s)) }
func statusOf(err error) int {
	code := 500
	var s status
	var db interface{ SQLState() string }
	switch {
	case errors.As(err, &s):
		code = int(s)
	case errors.Is(err, identity.ErrDenied), errors.Is(err, governance.ErrReview):
		code = 403
	case errors.Is(err, pgx.ErrNoRows), errors.Is(err, billing.ErrNoPolicy):
		code = 404
	case errors.Is(err, identity.ErrInvalid), errors.Is(err, catalog.ErrInvalid), errors.Is(err, scheduler.ErrInvalid), errors.Is(err, billing.ErrInvalid), errors.Is(err, events.ErrEndpoint):
		code = 400
	case errors.Is(err, catalog.ErrConflict), errors.Is(err, scheduler.ErrConflict), errors.Is(err, governance.ErrTransition), errors.Is(err, billing.ErrReservation), errors.Is(err, events.ErrState), errors.Is(err, identity.ErrWorkspaceInUse), errors.Is(err, identity.ErrProtected):
		code = 409
	case errors.Is(err, billing.ErrBudget), errors.As(err, new(loginBlocked)):
		code = 429
	case errors.Is(err, context.DeadlineExceeded):
		code = 504
	case errors.As(err, &db):
		switch db.SQLState() {
		case "23505", "23503":
			code = 409
		case "23514", "23502":
			code = 400
		}
	}
	return code
}

func problem(w http.ResponseWriter, err error) {
	w.Header().Del("Set-Cookie")
	w.Header().Del("X-CSRF-Token")
	w.Header().Del("Content-Length")
	w.Header().Del("Content-Encoding")
	w.Header().Del("ETag")
	var blocked loginBlocked
	if errors.As(err, &blocked) {
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(blocked.wait.Seconds()))))
	}
	why := explain.Of(err)
	httpkit.WriteProblem(w, httpkit.ProblemDetail{Status: statusOf(err), Detail: why.Detail, Code: string(why.Code), Params: why.Params})
}

// Check projections before writing headers. A store struct is not a wire DTO.
func (op route) respond(w http.ResponseWriter, v any) error {
	if op.output == nil {
		return respond(w, op.Status, v)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	var value any
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err := dec.Decode(&value); err != nil {
		return err
	}
	if err := op.output.Validate(value); err != nil {
		return fmt.Errorf("response does not match the contract at %s", mismatch(err))
	}
	return writeJSON(w, op.Status, b)
}

// mismatch locates the first invalid field. Values stay out of the logs
// because responses may carry one-time credentials.
func mismatch(err error) string {
	v := firstViolation(err)
	if v == nil {
		return "unknown location"
	}
	return "/" + strings.Join(v.InstanceLocation, "/")
}

// violation tells the caller which field to correct, without its value.
func violation(err error) (explain.Code, explain.Params) {
	v := firstViolation(err)
	if v == nil {
		return explain.BodyMalformed, nil
	}
	parent := strings.Join(v.InstanceLocation, ".")
	fields := func(top, nested explain.Code, names []string) (explain.Code, explain.Params) {
		if parent == "" {
			return top, explain.Params{"fields": names}
		}
		return nested, explain.Params{"parent": parent, "fields": names}
	}
	switch k := v.ErrorKind.(type) {
	case *kind.Required:
		return fields(explain.FieldsMissing, explain.NestedFieldsMissing, k.Missing)
	case *kind.AdditionalProperties:
		return fields(explain.FieldsUnknown, explain.NestedFieldsUnknown, k.Properties)
	}
	if parent == "" {
		return explain.BodyMalformed, nil
	}
	return explain.FieldInvalid, explain.Params{"field": parent}
}

func firstViolation(err error) *jsonschema.ValidationError {
	var v *jsonschema.ValidationError
	if !errors.As(err, &v) {
		return nil
	}
	for len(v.Causes) > 0 {
		v = v.Causes[0]
	}
	return v
}
func respond(w http.ResponseWriter, n int, v any) error {
	if n == 204 || n == 304 {
		w.WriteHeader(n)
		return nil
	}
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return writeJSON(w, n, data)
}
func writeJSON(w http.ResponseWriter, n int, data []byte) error {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(n)
	_, _ = w.Write(data)
	return nil
}

func bearer(r *http.Request) (string, error) {
	scheme, value, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if len(r.Header.Values("Authorization")) != 1 || !strings.EqualFold(scheme, "Bearer") || value == "" || strings.ContainsAny(value, " ,\t\r\n") {
		return "", status(401)
	}
	return value, nil
}

type Input struct {
	Path           map[string]string
	Query          url.Values
	IdempotencyKey string
	Body           json.RawMessage
	Attachment     []byte
}

func (op route) input(r *http.Request) (Input, error) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return Input{}, status(400)
	}
	in := Input{Path: map[string]string{}, Query: q, IdempotencyKey: r.Header.Get("Idempotency-Key")}
	for _, k := range op.Path {
		in.Path[k] = r.PathValue(k)
	}
	if !op.validParameters(q, r.Header) {
		return in, status(400)
	}
	if op.Media == "" {
		return in, nil
	}
	const maxBody = 16 << 20
	b, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil {
		return in, status(400)
	}
	if len(b) > maxBody {
		return in, status(413)
	}
	if len(b) == 0 && !op.Required {
		return in, nil
	}
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if media != op.Media {
		return in, status(415)
	}
	if media == "application/octet-stream" {
		in.Attachment = b
		return in, nil
	}
	if err := op.validateJSON(b); err != nil {
		return in, err
	}
	in.Body = b
	return in, nil
}

// validParameters requires exactly one usable value for each named parameter.
func (op route) validParameters(q url.Values, header http.Header) bool {
	for _, k := range op.Query {
		if len(q[k]) != 1 || q.Get(k) == "" {
			return false
		}
	}
	for _, k := range op.Header {
		v := header.Get(k)
		if len(header.Values(k)) != 1 || strings.TrimSpace(v) == "" || strings.ContainsRune(v, 0) || !utf8.ValidString(v) {
			return false
		}
	}
	return true
}

func (op route) validateJSON(b []byte) error {
	var v any
	decoder := json.NewDecoder(bytes.NewReader(b))
	decoder.UseNumber()
	if !utf8.Valid(b) || !json.Valid(b) || decoder.Decode(&v) != nil || v == nil {
		return explain.New(status(400), explain.InvalidJSON, nil)
	}
	if op.schema == nil {
		return nil
	}
	if err := op.schema.Validate(v); err != nil {
		code, params := violation(err)
		return explain.New(status(400), code, params)
	}
	return nil
}
