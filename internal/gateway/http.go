package gateway

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"
)

type apiError struct {
	status  int
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *apiError) Error() string { return e.Code }

var (
	errUnauthenticated = &apiError{401, "unauthenticated", "Authentication required"}
	errForbidden       = &apiError{403, "forbidden", "Access denied"}
	errPolicy          = &apiError{403, "policy_denied", "Project policy denies this operation"}
	errNotFound        = &apiError{404, "not_found", "Resource not found"}
	errConflict        = &apiError{409, "idempotency_conflict", "Idempotency key is already in use"}
	errState           = &apiError{409, "invalid_state", "Resource is in an incompatible state"}
	errStale           = &apiError{409, "stale_lease", "Lease expired or version differs"}
	errVersion         = &apiError{409, "version_conflict", "Policy version differs"}
	errCapacity        = &apiError{409, "capacity_exhausted", "Resource capacity is unavailable"}
	errBudget          = &apiError{409, "model_budget_exhausted", "Model request budget exhausted"}
	errAlreadyExists   = &apiError{http.StatusPreconditionFailed, "already_exists", "Resource already exists"}
	errInternal        = &apiError{500, "internal_error", "Gateway operation failed"}
)

func invalid(message string) *apiError { return &apiError{400, "invalid_request", message} }

type reply struct {
	status   int
	body     any
	cookie   *http.Cookie
	location string
	headers  map[string]string
}

func respond(status int, body any) reply { return reply{status: status, body: body} }

type operation struct {
	// lockFree is set for a session transaction that runs without the global
	// advisory lock; code that must hold it returns errNeedsLock instead.
	lockFree      bool
	ctx           context.Context
	tx            *sql.Tx
	now           time.Time
	request       *http.Request
	gateway       *Gateway
	host          principal
	actor         principal
	gate          Gate
	selectedScope *Scope // set by reportScope; limits scopeFilter
	event         AuditEvent
	taskEvent     taskEventDetails
	metrics       transactionMetrics
}

type endpoint func(*operation) (reply, error)

func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if g.metrics != nil {
		g.serveMeasured(w, r)
		return
	}
	g.serveHTTP(w, r)
}

func (g *Gateway) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPut {
		_, pattern := g.mux.Handler(r)
		if strings.HasSuffix(pattern, agentResourceUploadRoute) {
			buffered := bufferAgentResourceUpload(w, r)
			g.mux.ServeHTTP(w, buffered)
			r.Pattern = buffered.Pattern
			return
		}
	}
	switch r.Method {
	case http.MethodPost, http.MethodPut, http.MethodPatch:
		// Read the network body before acquiring the database's scheduling lock.
		if r.Body != nil && r.Body != http.NoBody {
			original := r.Body
			defer original.Close()
			limitWriter := w
			if measured, ok := w.(*metricResponse); ok {
				limitWriter = measured.ResponseWriter
			}
			limit := requestBodyLimit(r)
			body, err := io.ReadAll(http.MaxBytesReader(limitWriter, original, limit))
			if err != nil {
				fault := invalid("Could not read JSON body or body exceeds " + strconv.FormatInt(limit>>20, 10) + " MiB")
				var tooLarge *http.MaxBytesError
				if registrationHTTP(r) && errors.As(err, &tooLarge) {
					fault = &apiError{413, "payload_too_large", "Registration envelope exceeds 4 MiB"}
				}
				writeRequestError(w, r, fault)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
		}
	}
	g.mux.ServeHTTP(w, r)
}

func (g *Gateway) routes() {
	g.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := g.db.PingContext(r.Context()); err != nil {
			writeReply(w, respond(503, map[string]string{"status": "unavailable"}))
			return
		}
		writeReply(w, respond(200, map[string]string{"status": "ok"}))
	})
	g.mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { writeError(w, errNotFound) })
	g.route("POST /v1/admin/session", "", "session.login", login)
	g.route("GET /v1/admin/session", gateSession, "", session)
	g.route("DELETE /v1/admin/session", gateSession, "session.logout", logout)
	g.mux.HandleFunc("POST /v1/admin/session/ldap", routeHandler(g.loginLDAP))
	g.route("DELETE /v1/admin/actors/{actor_id}/sessions", workbenchSession, "auth.sessions.revoke", revokeActorSessions)
	g.keyHandoverRoutes()
	g.route("GET /v1/admin/bootstrap-credentials", workbenchAssign, "", listBootstrapCredentials)
	g.route("DELETE /v1/admin/bootstrap-credentials/{credential_id}", workbenchAssign, "credential.revoke", revokeBootstrapCredential)
	g.workbenchRoutes()
	g.projectRoutes()
	g.subprojectAdminRoutes()
	g.subprojectAccessRoutes()
	g.subprojectRoutes()
	g.remoteAgentRoutes()
	g.upstreamMCPRoutes()
	if g.artifacts != nil {
		g.mux.HandleFunc("/artifacts/download", g.downloadArtifact)
	}
	g.workbenchProviderRoutes()
	g.rudyRoutes()
	g.rudyHistoryRoutes()
	g.rudyGatewayRoutes()
	g.rudyChatRoutes()
	g.rudyWorkspaceRoutes()
	g.rudyActionRoutes()
	// OS09 provider sessions: credentials, sessions, accept and result routes.
	g.outboundProviderRoutes()
	g.projectResourcePolicyRoutes()
	g.companyAgentRoutes()
	g.workbenchPublicationRoutes()
	g.route("POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agents/{agent_id}/agent-resources/preview", workbenchAgentWrite, "", previewAgentResources)
	g.evaluationRoutes()
	g.workbenchRehearsalRoutes()
	g.rudySandboxRoutes()
	g.rudyResourceEvidenceRoutes()
	g.taskRoutes()

	g.workflowRoutes()
	g.linearRoutes()
	g.enterpriseDiagnosticsRoutes()
	g.costRoutes()
	g.mux.HandleFunc("GET /v1/admin/operations/inbox", routeHandler(g.getOperationsInbox))
	g.mux.HandleFunc("GET /v1/admin/statistics", routeHandler(g.getAdminStatistics))
	g.nodeRoutes()
	g.resourceRoutes()
	g.agentResourceRoutes()
	g.agentResourcePackageRoutes()
	g.mux.HandleFunc("POST /v1/nodes/{node_id}/attempts/{attempt_id}/model", g.handleModel)
	g.protocolRoutes()
}
func (g *Gateway) route(pattern string, gate Gate, action string, handle endpoint) {
	g.mux.HandleFunc(pattern, routeHandler(func(r *http.Request) (reply, error) {
		return g.execute(r, gate, action, handle)
	}))
}

func routeHandler(handle func(*http.Request) (reply, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		out, err := handle(r)
		if err != nil {
			if canceledRequest(r.Context(), err) {
				return
			}
			var fault *apiError
			if !errors.As(err, &fault) {
				log.Printf("gateway: %s failed (%T)", r.Pattern, err)
				fault = errInternal
			}
			var limited *keyRateLimitError
			if errors.As(err, &limited) {
				w.Header().Set("Retry-After", limited.retryAfter)
			}
			var resourceProblem *agentResourceError
			if errors.As(err, &resourceProblem) {
				writeReply(w, respond(fault.status, map[string]*agentResourceError{"error": resourceProblem}))
				return
			}
			writeRequestError(w, r, fault)
			return
		}
		writeReply(w, out)
	}
}

func canceledRequest(ctx context.Context, err error) bool {
	if ctx.Err() != context.Canceled {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, sql.ErrTxDone) {
		return true
	}
	// PostgreSQL also uses query_canceled for server-side interruption.
	var queryErr *pq.Error
	return errors.As(err, &queryErr) && queryErr.Code.Name() == "query_canceled"
}

func (g *Gateway) execute(r *http.Request, gate Gate, action string, handle endpoint) (reply, error) {
	return g.executeOperation(r, gate, action, handle, false)
}

func (g *Gateway) executeOperation(r *http.Request, gate Gate, action string, handle endpoint, isolatedEvaluation bool) (reply, error) {
	ctx := r.Context()
	host, err := g.hostIdentity(r, gate)
	if err != nil {
		return reply{}, err
	}
	tx, now, err := g.transaction(ctx)
	if err != nil {
		return reply{}, err
	}
	defer tx.Rollback()
	op := operation{ctx: ctx, tx: tx, now: now, request: r, gateway: g, host: host, gate: gate}
	if gate != "" {
		op.actor, err = op.authenticate(gate)
		if err != nil {
			return reply{}, err
		}
	}
	if err := op.authorizeAdminPath(); err != nil {
		return reply{}, err
	}
	if isolatedEvaluation {
		// Reject service identities before the audit savepoint. Authentication's
		// credential usage update rolls back with the denied request.
		if !op.namedReleaseActor() {
			return reply{}, errForbidden
		}
	} else if ctx.Value(lockFreeKey{}) == nil {
		if err := op.expire(); err != nil {
			return reply{}, err
		}
	}
	op.event = AuditEvent{
		At: now, Action: action, Outcome: "ok",
		WorkspaceID: op.actor.WorkspaceID, ProjectID: op.actor.ProjectID, UserID: op.actor.UserID, NodeID: op.actor.nodeID,
		CredentialID: op.actor.credentialID,
	}
	if op.actor.Actor.ID != "" {
		actor := op.actor.Actor
		op.event.Actor = &actor
	}
	if action != "" {
		if _, err := op.exec("SAVEPOINT gateway_operation"); err != nil {
			return reply{}, err
		}
	}
	metricsBeforeHandler := op.metrics
	out, err := handle(&op)
	if action != "" {
		if err != nil {
			var fault *apiError
			if !errors.As(err, &fault) {
				return reply{}, err
			}
			if _, rollbackErr := op.exec("ROLLBACK TO SAVEPOINT gateway_operation"); rollbackErr != nil {
				return reply{}, rollbackErr
			}
			op.metrics = metricsBeforeHandler
			op.event.Outcome = fault.Code
		}
		if op.event.Action != "" {
			if auditErr := op.audit(op.event); auditErr != nil {
				return reply{}, auditErr
			}
		}
	} else if err != nil {
		return reply{}, err
	}
	if commitErr := op.commit(); commitErr != nil {
		return reply{}, commitErr
	}
	return out, err
}

func (op *operation) exec(query string, args ...any) (sql.Result, error) {
	return op.tx.ExecContext(op.ctx, query, args...)
}

func (op *operation) row(query string, args ...any) *sql.Row {
	return op.tx.QueryRowContext(op.ctx, query, args...)
}

func (op *operation) rows(query string, args ...any) (*sql.Rows, error) {
	return op.tx.QueryContext(op.ctx, query, args...)
}

func writeReply(w http.ResponseWriter, out reply) {
	w.Header().Set("Cache-Control", "no-store")
	for name, value := range out.headers {
		w.Header().Set(name, value)
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if out.location != "" {
		w.Header().Set("Location", out.location)
	}
	if out.cookie != nil {
		http.SetCookie(w, out.cookie)
	}
	if asset, ok := out.body.(agentResourceAssetReply); ok {
		w.Header().Set("Content-Type", agentResourceBinaryType)
		w.Header().Set("Content-Length", strconv.Itoa(len(asset)))
		w.WriteHeader(out.status)
		_, _ = w.Write(asset)
		return
	}
	if out.body != nil {
		w.Header().Set("Content-Type", "application/json")
	}
	w.WriteHeader(out.status)
	if out.body != nil {
		_ = json.NewEncoder(w).Encode(out.body)
	}
}

func writeError(w http.ResponseWriter, err *apiError) {
	if err.status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", "Bearer")
	}
	writeReply(w, respond(err.status, map[string]*apiError{"error": err}))
}

// Registration operations carry the same actionable problem shape even
// when authentication or buffering fails before the handler runs.
var adminRegistrationPath = regexp.MustCompile(`^/v1/admin/workspaces/[^/]+/projects/[^/]+/(registrations(/[^/]+(/(preview|test|decisions|trials/[^/]+))?)?|(bindings|resources)/[^/]+/actions|access-clients/[^/]+/(export|instances))$`)

func registrationHTTP(r *http.Request) bool {
	if r.Context().Value(childTaskRoute{}) != nil {
		return true
	}
	if strings.HasPrefix(r.URL.Path, "/v1/admin/") {
		return adminRegistrationPath.MatchString(r.URL.Path)
	}
	if r.URL.Path == "/v1/handshake" {
		return r.Method == http.MethodPost
	}
	rest, ok := strings.CutPrefix(r.URL.Path, "/v1/projects/")
	if !ok {
		return false
	}
	project, op, ok := strings.Cut(rest, "/")
	if !ok || project == "" {
		return false
	}
	if r.Method == http.MethodPost {
		return op == "registrations" || op == "retirements" || op == "availability/query" || op == "messages:send" || op == "messages:stream"
	}
	return r.Method == http.MethodGet && (op == "availability" || op == "bindings" || strings.HasPrefix(op, "registrations/"))
}

func writeRequestError(w http.ResponseWriter, r *http.Request, fault *apiError) {
	if !registrationHTTP(r) {
		writeError(w, fault)
		return
	}
	if fault.status == http.StatusUnauthorized && !strings.HasPrefix(r.URL.Path, "/v1/admin/") {
		w.Header().Set("WWW-Authenticate", "Bearer")
	}
	trace, err := randomID("trace_")
	if err != nil {
		trace = "trace_unavailable"
	}
	retry := fault.status == 429 || fault.status >= 502 && fault.status <= 504
	action := "consumer"
	if retry {
		action = "none"
	} else if fault.status == 403 || fault.status == 404 {
		action = "admin"
	}
	problem := map[string]any{"code": fault.Code, "message": fault.Message, "retryable": retry, "actionRequired": action, "traceId": trace}
	if seconds, err := strconv.Atoi(w.Header().Get("Retry-After")); err == nil && seconds >= 0 {
		problem["retryAfter"] = seconds
	}
	writeReply(w, respond(fault.status, map[string]any{"error": problem}))
}

const requestLimit = 1 << 20

// providerResultLimit matches the 2 MiB inbound model response limit so outbound
// Providers can return the same results (node-sessions-v1 1.0.2).
const providerResultLimit = 2 << 20

func requestBodyLimit(r *http.Request) int64 {
	if r.Method == http.MethodPost && registrationHTTP(r) && !strings.HasPrefix(r.URL.Path, "/v1/admin/") &&
		(r.URL.Path == "/v1/handshake" || strings.HasSuffix(r.URL.Path, "/registrations") || strings.HasSuffix(r.URL.Path, "/availability/query")) {
		return 4 << 20
	}
	if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/v1/model-providers/") && strings.HasSuffix(r.URL.Path, "/result") {
		return providerResultLimit
	}
	return requestLimit
}

func decode(r *http.Request, value any, optional bool) error {
	var body []byte
	if r.Body != nil {
		var err error
		body, err = io.ReadAll(r.Body)
		if err != nil {
			return invalid("Could not read JSON body")
		}
	}
	body = bytes.TrimSpace(body)
	if optional && len(body) == 0 {
		return nil
	}
	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || contentType != "application/json" || len(body) == 0 || body[0] != '{' {
		return invalid("Expected a JSON object")
	}
	d := json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if err := d.Decode(value); err != nil || d.Decode(new(any)) != io.EOF {
		return invalid("Invalid JSON object or fields")
	}
	return nil
}

var identifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
var resultRef = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,511}$`)

func validID(value string) bool { return identifier.MatchString(value) }

func validLabel(value string, max int) bool {
	return len(value) <= max && strings.TrimSpace(value) != "" && !strings.ContainsRune(value, 0)
}

func ids(values []string) ([]string, error) {
	out := append([]string{}, values...)
	for _, value := range out {
		if !validID(value) {
			return nil, invalid("Invalid identifier in list")
		}
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

func subset(values, allowed []string) bool {
	for _, value := range values {
		if !slices.Contains(allowed, value) {
			return false
		}
	}
	return true
}

func randomID(prefix string) (string, error) {
	var value [32]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	return prefix + base64.RawURLEncoding.EncodeToString(value[:]), nil
}

func tokenHash(value string) []byte {
	hash := sha256.Sum256([]byte(value))
	return hash[:]
}

func canonicalJSON(raw json.RawMessage) (json.RawMessage, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var value any
	if err := d.Decode(&value); err != nil {
		return nil, invalid("Expected a JSON value")
	}
	return json.Marshal(value)
}

func jsonHash(value any) []byte {
	// Callers supply typed input whose raw JSON has already been decoded.
	body, _ := json.Marshal(value)
	hash := sha256.Sum256(body)
	return hash[:]
}

type scanner interface{ Scan(...any) error }

func collect[T any](rows *sql.Rows, scan func(scanner) (T, error)) ([]T, error) {
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		value, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, value)
	}
	return out, rows.Err()
}

func missing(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return errNotFound
	}
	return err
}

func asUTC(value *time.Time) {
	if value != nil {
		*value = value.UTC()
	}
}
