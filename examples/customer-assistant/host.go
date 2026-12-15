// Package customerassistant demonstrates a single-tenant product backend.
package customerassistant

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
)

//go:embed platform-harness.txt
var harness string

// AnswerSchema is also the output schema pinned by the support publication.
func AnswerSchema() json.RawMessage {
	_, block, _ := strings.Cut(harness, "```json\n")
	schema, _, _ := strings.Cut(block, "\n```")
	return json.RawMessage(schema)
}

type Config struct {
	Directory, Tenant, SupportURL, ReportURL string
	Passwords                                map[string]string
	ServiceKey                               string
	Delegated                                map[string]string
	Transport                                http.RoundTripper
}

type host struct {
	Config
	client http.Client
	schema *jsonschema.Resolved
	locks  [32]sync.Mutex
}

var conversationID = regexp.MustCompile("^[a-zA-Z0-9_-]{1,64}$")
var target = regexp.MustCompile("/v1/projects/[a-z0-9][a-z0-9_-]{2,62}/agents/[a-z0-9][a-z0-9_-]*/http$")

func New(c Config) (http.Handler, error) {
	if c.Tenant == "" || c.Directory == "" || len(c.Passwords) == 0 || (c.ServiceKey == "") == (len(c.Delegated) == 0) || c.SupportURL == c.ReportURL {
		return nil, errors.New("請設定租戶、狀態目錄、產品帳密、兩個發布目標與單一認證模式")
	}
	seen := map[string]bool{}
	for user, password := range c.Passwords {
		token := c.Delegated[user]
		if user == "" || password == "" || c.ServiceKey == "" && (token == "" || seen[token]) {
			return nil, errors.New("缺少帳密或委派權杖重複")
		}
		seen[token] = true
	}
	var project string
	for _, base := range []string{c.SupportURL, c.ReportURL} {
		u, err := url.Parse(base)
		if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Scheme != "https" || !target.MatchString(u.EscapedPath()) {
			return nil, errors.New("請使用已核准的 HTTPS A2A HTTP+JSON 基底")
		}
		scope := base[:strings.LastIndex(base, "/agents/")]
		if project != "" && project != scope {
			return nil, errors.New("兩個發布目標須使用同一個 Gateway 與 Project")
		}
		project = scope
	}
	var schema jsonschema.Schema
	if err := json.Unmarshal(AnswerSchema(), &schema); err != nil {
		return nil, err
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(c.Directory, 0700); err != nil {
		return nil, err
	}
	h := &host{Config: c, schema: resolved, client: http.Client{Transport: c.Transport, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /conversations/{id}", h.handle)
	for _, action := range []string{"support", "report", "supplement", "approve", "cancel"} {
		mux.HandleFunc("POST /conversations/{id}/"+action, h.handle)
	}
	return http.NewCrossOriginProtection().Handler(mux), nil
}

// One initial message and one continuation per demo conversation. Never
// persist credentials, prompts or results. Recheck access on every read.
type conversation struct {
	Tenant, Owner, Base, Kind, Operation, Task, Context, Initial, Continuation string
	Resumed                                                                    bool
}

func save(path string, c conversation) error {
	f, err := os.CreateTemp(filepath.Dir(path), "pending-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(c)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

func (h *host) handle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	user, password, ok := r.BasicAuth()
	if !ok || password == "" || subtle.ConstantTimeCompare([]byte(password), []byte(h.Passwords[user])) != 1 {
		w.Header().Set("WWW-Authenticate", `Basic realm="product"`)
		w.WriteHeader(401)
		return
	}
	id := r.PathValue("id")
	if !conversationID.MatchString(id) {
		w.WriteHeader(400)
		return
	}
	token := h.ServiceKey
	if token == "" {
		token = h.Delegated[user]
	}
	key := sha256.Sum256([]byte(h.Tenant + "\x00" + id))
	lock := &h.locks[key[0]%32]
	lock.Lock()
	defer lock.Unlock()
	path := filepath.Join(h.Directory, fmt.Sprintf("%x.json", key))
	body, err := os.ReadFile(path)
	var c conversation
	if err == nil {
		if json.Unmarshal(body, &c) != nil {
			w.WriteHeader(500)
			return
		}
		if c.Owner != user || c.Tenant != h.Tenant {
			w.WriteHeader(404)
			return
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		w.WriteHeader(500)
		return
	}
	action := ""
	if r.Method == "POST" {
		action = filepath.Base(r.URL.Path)
	}
	initial := action == "support" || action == "report"
	if c.Owner == "" && !initial {
		w.WriteHeader(404)
		return
	}
	kind := c.Kind
	if initial {
		kind = action
	}
	base := h.SupportURL
	if kind == "report" {
		base = h.ReportURL
	}
	if c.Owner != "" && (c.Kind != kind || c.Base != base) {
		w.WriteHeader(409)
		return
	}
	if c.Owner == "" {
		c = conversation{Tenant: h.Tenant, Owner: user, Base: base, Kind: kind, Operation: "web-" + rand.Text()}
	}
	t, status := h.perform(r, token, action, path, &c)
	if status != 200 {
		w.WriteHeader(status)
		return
	}
	if !t.matches(c) {
		w.WriteHeader(502)
		return
	}
	out := object{"conversation": id, "kind": kind, "state": t.Status.State}
	if kind == "report" {
		out["approved"] = c.Resumed
	}
	if t.Status.State == "TASK_STATE_COMPLETED" && action == "" {
		if len(t.Artifacts) == 0 {
			w.WriteHeader(410)
			return
		}
		if !h.result(t, c, out) {
			w.WriteHeader(502)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}

// Only the owner may confirm a report. A chat message cannot act as approval.
func productInput(r *http.Request, action, kind string) (object, int) {
	if action == "approve" && kind != "report" || action == "supplement" && kind != "support" {
		return nil, 409
	}
	var data object
	raw, err := io.ReadAll(io.LimitReader(r.Body, 8193))
	if err != nil || len(raw) > 8192 || json.Unmarshal(raw, &data) != nil || data == nil {
		return nil, 400
	}
	if action == "approve" || action == "cancel" {
		if len(data) != 0 {
			return nil, 400
		}
		if action == "cancel" {
			return data, 200
		}
		return object{"approved": true}, 200
	}
	text, _ := data["text"].(string)
	if len(data) != 1 || strings.TrimSpace(text) == "" {
		return nil, 400
	}
	if kind == "support" {
		data["feature_candidates"] = []string{"policy-documents"}
	}
	return data, 200
}

func (h *host) perform(r *http.Request, token, action, path string, c *conversation) (task, int) {
	endpoint := c.Base + "/tasks/" + url.PathEscape(c.Task)
	read := func() (task, int) {
		var t task
		status := h.call(r, token, endpoint, nil, &t)
		return t, status
	}
	initial := action == "support" || action == "report"
	if !initial && c.Task == "" {
		return task{}, 409
	}
	if action == "" {
		return read()
	}
	data, status := productInput(r, action, c.Kind)
	if status != 200 {
		return task{}, status
	}
	if action == "cancel" {
		var t task
		status = h.call(r, token, endpoint+":cancel", data, &t)
		return t, status
	}

	raw, _ := json.Marshal(data)
	digest := fmt.Sprintf("%x", sha256.Sum256(raw))
	previous := c.Initial
	if !initial {
		previous = c.Continuation
	}
	if previous != "" && digest != previous {
		return task{}, 409
	}
	if initial && c.Task != "" || !initial && c.Resumed {
		return read()
	}

	msg := object{"role": "ROLE_USER", "messageId": c.Operation + "-" + action, "parts": []object{{"data": data}}}
	if initial {
		c.Initial = digest
	} else {
		if c.Continuation == "" {
			current, status := read()
			if status != 200 {
				return task{}, status
			}
			if !current.matches(*c) || current.Status.State != "TASK_STATE_INPUT_REQUIRED" {
				return task{}, 409
			}
			c.Continuation = digest
		}
		msg["taskId"], msg["contextId"] = c.Task, c.Context
	}

	// Reserve before sending so a lost response can only retry identical data.
	if save(path, *c) != nil {
		return task{}, 500
	}
	var reply struct{ Task task }
	payload := object{"message": msg, "configuration": object{"returnImmediately": true}}
	status = h.call(r, token, c.Base+"/message:send", payload, &reply)
	if status != 200 {
		return task{}, status
	}
	t := reply.Task
	if initial {
		c.Task, c.Context = t.ID, t.ContextID
	} else {
		c.Resumed = true
	}
	if !t.matches(*c) {
		return task{}, 502
	}
	if save(path, *c) != nil {
		return task{}, 500
	}
	return t, 200
}

type object = map[string]any
type task struct {
	ID, ContextID string
	Status        struct{ State string }
	Artifacts     []struct {
		ArtifactID string
		Parts      []struct{ Data json.RawMessage }
	}
}

func (t task) matches(c conversation) bool {
	return t.ID != "" && t.ContextID != "" && t.ID == c.Task && t.ContextID == c.Context && t.Status.State != ""
}

func (h *host) call(r *http.Request, token, endpoint string, payload object, out any) int {
	method := "GET"
	var body io.Reader
	if payload != nil {
		method = "POST"
		raw, _ := json.Marshal(payload)
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(r.Context(), method, endpoint, body)
	if err != nil {
		return 502
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("A2A-Version", "1.0")
	req.Header.Set("Accept", "application/a2a+json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/a2a+json")
	}
	res, err := h.client.Do(req)
	if err != nil {
		return 502
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case 401, 403, 404:
		return 404
	case 409, 410:
		return res.StatusCode
	case 200:
		raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
		if err == nil && json.Unmarshal(raw, out) == nil {
			return 200
		}
	}
	return 502
}

func (h *host) result(t task, c conversation, out object) bool {
	if len(t.Artifacts) != 1 || t.Artifacts[0].ArtifactID != "answer" || len(t.Artifacts[0].Parts) != 1 {
		return false
	}
	var data object
	if json.Unmarshal(t.Artifacts[0].Parts[0].Data, &data) != nil {
		return false
	}
	if c.Kind == "report" {
		report, ok := data["report"].(string)
		if !c.Resumed || !ok || report == "" || len(data) != 1 {
			return false
		}
		out["report"] = report
		return true
	}
	if h.schema.Validate(data) != nil || len(data["cards"].([]any)) != 0 {
		return false
	}
	links := data["links"].([]any)
	for _, v := range links {
		link := v.(object)
		if link["feature_id"] != "policy-documents" || link["params_from"] == "selection" {
			return false
		}
	}
	if data["scope"] == "out" {
		if len(links) != 0 || data["handoff"] != "chatweb" || data["reply_text"] != "這個問題需要轉接真人客服。" {
			return false
		}
		out["handoff"] = "chatweb"
	} else if data["handoff"] != "none" {
		return false
	}
	out["reply"], out["links"] = data["reply_text"], links
	return true
}
