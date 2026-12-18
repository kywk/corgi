package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"mime"
	"net/http"
	"regexp"
	"time"
	"unicode/utf8"

	"github.com/whippet/corgi/internal/protocol"
)

type childStreamPoll struct{}

var (
	nativeName    = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
	nativeBinding = regexp.MustCompile(`^bind_[A-Za-z0-9_-]{1,123}$`)
	nativeDigest  = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

func nativeObject(r *http.Request) (crObject, error) {
	bad := invalid("Invalid message")
	typ, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if typ != "application/json" || r.URL.RawQuery != "" || r.Body == nil {
		return nil, bad
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, requestLimit+1))
	if err != nil || len(raw) > requestLimit || !utf8.Valid(raw) || !json.Valid(raw) || !pairedSurrogates(raw) {
		return nil, bad
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	v, err := jsonTree(d, 0)
	m, ok := v.(crObject)
	if err != nil || !ok {
		return nil, bad
	}
	return m, nil
}

func nativeMessage(r *http.Request) (invocationMessage, error) {
	var msg invocationMessage
	m, err := nativeObject(r)
	if err != nil {
		return msg, err
	}
	bad := invalid("Invalid message")
	for k, v := range m {
		switch k {
		case "name", "bindingId", "bindingRevision", "messageId", "input":
		case "consumerTools":
			tools, ok := v.([]any)
			if !ok {
				return msg, bad
			}
			seen := map[string]bool{}
			for _, entry := range tools {
				tool, _ := entry.(crObject)
				name := regString(tool, "name")
				if len(tool) != 2 || !validID(name) || seen[name] || tool["execution"] != "consumer" {
					return msg, bad
				}
				seen[name] = true
				msg.ConsumerTools = append(msg.ConsumerTools, tool)
			}
		case "contextId", "taskId":
			if !validID(regString(m, k)) {
				return msg, bad
			}
		case "manifestHash":
			if !nativeDigest.MatchString(regString(m, k)) {
				return msg, bad
			}
		default:
			return msg, bad
		}
		if v == nil {
			return msg, bad
		}
	}
	msg.Name = regString(m, "name")
	msg.Binding.ID = regString(m, "bindingId")
	rev, ok := m["bindingRevision"].(json.Number)
	if !ok {
		return msg, bad
	}
	msg.Binding.Revision, err = rev.Int64()
	if err != nil || msg.Binding.Revision < 1 || msg.Binding.Revision > 9007199254740991 || !nativeName.MatchString(msg.Name) || !nativeBinding.MatchString(msg.Binding.ID) {
		return msg, bad
	}
	msg.MessageID, msg.ContextID, msg.TaskID = regString(m, "messageId"), regString(m, "contextId"), regString(m, "taskId")
	if msg.TaskID != "" && m["consumerTools"] != nil {
		return msg, bad
	}
	if !validID(msg.MessageID) || msg.TaskID != "" && msg.ContextID == "" {
		return msg, bad
	}
	msg.Source = "discover"
	msg.ManifestHash = regString(m, "manifestHash")
	if msg.ManifestHash != "" {
		msg.Source = "manifest"
	}
	switch m["input"].(type) {
	case string, crObject:
		msg.Input, err = json.Marshal(m["input"])
	default:
		return msg, bad
	}
	return msg, err
}

func nativeTask(t protocol.Task) crObject {
	status := t.Status
	switch status {
	case "waiting_input":
		status = "input_required"
	case "waiting_auth":
		status = "auth_required"
	case "succeeded":
		status = "completed"
	case "cancelled":
		status = "canceled"
	case "running":
		status = "working"
	}
	return crObject{"taskId": t.ID, "contextId": t.ContextID, "status": status}
}

// Native output is one authorized text or structured part. Leave multipart
// and file deliveries untouched for the artifact-capable transports.
func (g *Gateway) writeNativeTask(w http.ResponseWriter, r *http.Request, t protocol.Task, call crObject, stream bool) bool {
	body := nativeTask(t)
	if call != nil {
		body["toolCall"] = call
	}
	if t.Status == "succeeded" && g.artifacts != nil {
		svc := protocolService{g: g, r: r}
		result, err := svc.Get(r.Context(), t.Alias, t.ID, true)
		if err == nil && len(result.Artifacts) == 1 && len(result.Artifacts[0].Parts) == 1 {
			part := result.Artifacts[0].Parts[0]
			switch part.Kind {
			case "text":
				if part.URL == "" && utf8.Valid(part.Body) {
					body["output"] = string(part.Body)
				}
			case "data":
				b := bytes.TrimSpace(part.Body)
				if json.Valid(b) && (b[0] == '{' || b[0] == '"') {
					body["output"] = json.RawMessage(b)
				}
			}
			if body["output"] != nil {
				if !writeNativeEvent(w, r, body, stream) {
					return false
				}
				for _, ack := range svc.receipts {
					if ack() != nil {
						log.Print("native artifact delivery acknowledgement failed")
					}
				}
				return true
			}
		}
	}
	return writeNativeEvent(w, r, body, stream)
}

func writeNativeEvent(w http.ResponseWriter, r *http.Request, body crObject, stream bool) bool {
	data, err := json.Marshal(body)
	if err != nil || r.Context().Err() != nil {
		return false
	}
	if stream {
		data = append(append([]byte("data: "), data...), '\n', '\n')
	}
	n, err := w.Write(data)
	return err == nil && n == len(data) && http.NewResponseController(w).Flush() == nil && r.Context().Err() == nil
}

func (g *Gateway) nativeInvocation(stream bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var task protocol.Task
		var call crObject
		permission := "invoke"
		_, err := g.execute(r, gateConsumer, "task.create", func(op *operation) (reply, error) {
			if err := op.nativeScope(); err != nil {
				return reply{}, err
			}
			m, err := nativeMessage(r)
			if err != nil {
				return reply{}, err
			}
			if m.TaskID != "" {
				op.event.Action, permission = "task.resume", "resume"
			}
			if len(m.ConsumerTools) > 0 && op.actor.parentProjectID == "" {
				return reply{}, errConsumerToolDenied
			}
			task, err = op.sendInvocation(m)
			if err == nil {
				call, err = op.nativeToolCall(task)
			}
			return reply{}, err
		})
		if err != nil {
			routeHandler(func(*http.Request) (reply, error) { return reply{}, err })(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if !stream {
			w.Header().Set("Content-Type", "application/json")
			g.writeNativeTask(w, r, task, call, false)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		tick := time.NewTicker(300 * time.Millisecond)
		defer tick.Stop()
		// Polling and the separate terminal artifact read both recheck read access.
		r = r.WithContext(context.WithValue(r.Context(), childStreamPoll{}, true))
		var version int64
		for {
			if task.Version != version {
				if !g.writeNativeTask(w, r, task, call, true) {
					return
				}
				version = task.Version
			}
			if task.Terminal() || task.Interrupted() {
				return
			}
			select {
			case <-r.Context().Done():
				return
			case <-tick.C:
			}
			_, err = g.execute(r, gateConsumer, "", func(op *operation) (reply, error) {
				if err := op.nativeScope(); err != nil {
					return reply{}, err
				}
				if op.actor.parentProjectID != "" {
					permission = "read"
				}
				next, e := op.protocolTask(task.Alias, task.ID, permission)
				if e == nil {
					task = next
					call, e = op.nativeToolCall(task)
				}
				return reply{}, e
			})
			if err != nil {
				return
			}
		}
	}
}

// Initial suspension represents an empty configuration. Resolve the name
// before checking the child switch. Stream polling only needs current read access.
func (op *operation) nativeScope() error {
	if op.actor.parentProjectID != "" {
		return nil
	}
	return op.registrationScope(nil)
}
