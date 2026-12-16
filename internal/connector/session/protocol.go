// Package session defines the outbound Connector v1 protocol. Only endpoint
// names and validated relative operations cross the session, never origins.
package session

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	Path       = "/v1/connectors/"
	Limit      = 4 << 20
	FrameLimit = 6 << 20
)

var ErrDenied = errors.New("connector operation denied")
var segment = regexp.MustCompile(`^[a-zA-Z0-9_-][a-zA-Z0-9_.~-]{0,255}$`)

type Endpoint struct {
	Kind     string   `json:"kind"`
	URL      string   `json:"url"`
	Tools    []string `json:"tools,omitempty"`
	TokenEnv string   `json:"token_env,omitempty"`
}
type Targets map[string]Endpoint

// Fingerprint confirms both ends pinned the same destinations before claim.
// Token environment names are local and do not participate.
func (ts Targets) Fingerprint() string {
	public := Targets{}
	for id, t := range ts {
		t.TokenEnv = ""
		public[id] = t
	}
	data, _ := json.Marshal(public)
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}

func (ts Targets) Valid() bool {
	if len(ts) == 0 {
		return false
	}
	seen := map[string]bool{}
	for id, t := range ts {
		u, err := url.Parse(t.URL)
		if !segment.MatchString(id) || err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.String() != t.URL || strings.ContainsAny(t.URL, "?#%\\") || seen[t.URL] {
			return false
		}
		seen[t.URL] = true
		switch t.Kind {
		case "mcp":
			if len(t.Tools) == 0 || slices.Contains(t.Tools, "") {
				return false
			}
		case "rest", "rpc", "card", "push":
			if len(t.Tools) != 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

type Call struct {
	ID, Target, Method, Suffix, Query string
	Deadline                          time.Time
	Header                            http.Header
	Body                              []byte
}
type Result struct {
	ID     string
	Status int
	Header http.Header
	Body   []byte
}

func headers(h http.Header, request bool) http.Header {
	out := http.Header{}
	for k, v := range h {
		name := http.CanonicalHeaderKey(k)
		if name == "Content-Type" || name == "Mcp-Session-Id" || name == "Mcp-Protocol-Version" ||
			request && (name == "Accept" || name == "A2a-Version" || name == "A2a-Extensions" || name == "Mcp-Method" || name == "Mcp-Name" || strings.HasPrefix(name, "Mcp-Param-")) {
			out[name] = v
		}
	}
	return out
}

const healthNonce = "Corgi-Health-Nonce"

// Match the Gateway's 32 random bytes and reject ambiguous header values.
func validNonce(h http.Header) bool {
	values := h.Values(healthNonce)
	if len(values) != 1 || len(values[0]) != 43 {
		return false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(values[0])
	return err == nil && len(raw) == 32
}

func healthHeaders(h http.Header) http.Header {
	out := http.Header{}
	for _, name := range []string{healthNonce, "Corgi-Health", "Corgi-Health-Ttl"} {
		if values := h.Values(name); len(values) == 1 {
			out.Set(name, values[0])
		}
	}
	return out
}

func (ts Targets) Prepare(r *http.Request) (Call, error) {
	c := Call{Method: r.Method, Header: headers(r.Header, true), Query: r.URL.RawQuery}
	if r.Body != nil {
		defer r.Body.Close()
		if r.Method == http.MethodHead && r.Body != http.NoBody {
			return Call{}, ErrDenied
		}
		b, err := io.ReadAll(io.LimitReader(r.Body, Limit+1))
		if err != nil || len(b) > Limit {
			return Call{}, ErrDenied
		}
		c.Body = b
	}
	if r.URL.Fragment != "" || r.URL.User != nil || r.URL.ForceQuery {
		return Call{}, ErrDenied
	}
	if c.Method == http.MethodHead {
		if r.ContentLength != 0 || len(r.TransferEncoding) != 0 || !validNonce(r.Header) {
			return Call{}, ErrDenied
		}
		c.Header = http.Header{healthNonce: {r.Header.Get(healthNonce)}}
	}
	raw, _, _ := strings.Cut(r.URL.String(), "?")
	for id, t := range ts {
		base := t.URL
		if t.Kind == "rest" && c.Method != http.MethodHead {
			base = strings.TrimSuffix(base, "/")
		}
		suffix, ok := strings.CutPrefix(raw, base)
		if !ok {
			continue
		}
		c.Target, c.Suffix = id, suffix
		if t.allows(c) {
			return c, nil
		}
	}
	return Call{}, ErrDenied
}

func (t Endpoint) allows(c Call) bool {
	if c.Method == http.MethodHead {
		return (t.Kind == "rest" || t.Kind == "rpc") && c.Suffix == "" && c.Query == "" &&
			len(c.Body) == 0 && len(c.Header) == 1 && validNonce(c.Header)
	}
	if len(c.Body) > Limit || len(c.Query) > 8192 {
		return false
	}
	if c.Query != "" {
		if t.Kind != "rest" || c.Method != "GET" {
			return false
		}
		q, err := url.ParseQuery(c.Query)
		if err != nil {
			return false
		}
		for k, v := range q {
			switch k {
			case "contextId", "pageSize", "pageToken", "historyLength":
			default:
				return false
			}
			if len(v) != 1 {
				return false
			}
		}
	}
	if t.Kind != "rest" && c.Suffix != "" {
		return false
	}
	if c.Method == "GET" && len(c.Body) == 0 {
		return t.Kind == "card" || t.Kind == "rest" && (c.Suffix == "/tasks" || strings.HasPrefix(c.Suffix, "/tasks/") && segment.MatchString(c.Suffix[7:]))
	}
	if c.Method == "DELETE" {
		return t.Kind == "mcp" && len(c.Body) == 0
	}
	if c.Method != "POST" {
		return false
	}
	switch t.Kind {
	case "rest":
		id, ok := strings.CutPrefix(c.Suffix, "/tasks/")
		id, cancel := strings.CutSuffix(id, ":cancel")
		return c.Suffix == "/message:send" || ok && cancel && segment.MatchString(id)
	case "push":
		var event map[string]struct {
			TaskID string `json:"taskId"`
		}
		return json.Unmarshal(c.Body, &event) == nil && len(event) == 1 &&
			(event["statusUpdate"].TaskID != "" || event["artifactUpdate"].TaskID != "")
	case "rpc", "mcp":
		var rpc struct {
			Method  string
			JSONRPC string
			Params  struct{ Name string }
		}
		if json.Unmarshal(c.Body, &rpc) != nil || rpc.JSONRPC != "2.0" {
			return false
		}
		switch rpc.Method {
		case "SendMessage", "GetTask", "ListTasks", "CancelTask":
			return t.Kind == "rpc"
		case "tools/call":
			return t.Kind == "mcp" && slices.Contains(t.Tools, rpc.Params.Name)
		case "initialize", "notifications/initialized", "notifications/cancelled", "tools/list", "ping":
			return t.Kind == "mcp"
		}
	}
	return false
}

func (t Endpoint) execute(ctx context.Context, client *http.Client, token string, c Call) Result {
	fail := Result{ID: c.ID}
	if !t.allows(c) || !time.Now().Before(c.Deadline) {
		return fail
	}
	ctx, cancel := context.WithDeadline(ctx, c.Deadline)
	defer cancel()
	dest := t.URL
	if t.Kind == "rest" && c.Method != http.MethodHead {
		dest = strings.TrimSuffix(dest, "/") + c.Suffix
	}
	req, err := http.NewRequestWithContext(ctx, c.Method, dest, bytes.NewReader(c.Body))
	if err != nil {
		return fail
	}
	req.URL.RawQuery = c.Query
	req.Header = headers(c.Header, true)
	if c.Method == http.MethodHead {
		req.Body = nil
		req.Header = http.Header{healthNonce: {c.Header.Get(healthNonce)}}
		req.Header.Set("Cache-Control", "no-store")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fail
	}
	defer resp.Body.Close()
	if c.Method == http.MethodHead {
		return Result{ID: c.ID, Status: resp.StatusCode, Header: healthHeaders(resp.Header)}
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, Limit+1))
	if err != nil || len(b) > Limit {
		return fail
	}
	return Result{c.ID, resp.StatusCode, headers(resp.Header, false), b}
}

func (r Result) Response(req *http.Request) (*http.Response, error) {
	if r.Status < 200 || r.Status > 599 || len(r.Body) > Limit {
		return nil, errors.New("unconfirmed connector response")
	}
	if req.Method == http.MethodHead {
		if len(r.Body) != 0 {
			return nil, ErrDenied
		}
		return &http.Response{Request: req, StatusCode: r.Status, Header: healthHeaders(r.Header), Body: http.NoBody}, nil
	}
	return &http.Response{Request: req, StatusCode: r.Status, Header: headers(r.Header, false), Body: io.NopCloser(bytes.NewReader(r.Body)), ContentLength: int64(len(r.Body))}, nil
}
