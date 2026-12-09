package runtime

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
)

// sessionShim lets a transport stub written as a heartbeat endpoint serve a
// node session: the long poll is forwarded to the stub's "/heartbeat" case and
// its answer gains the session block. WebSocket upgrades are refused so the
// client uses long poll.
func sessionShim(inner testTransport) testTransport {
	return func(req *http.Request) (*http.Response, error) {
		path := req.URL.Path
		i := strings.Index(path, "/sessions")
		if i < 0 {
			return inner(req)
		}
		base, rest := path[:i], path[i:]
		root := base[strings.Index(base, "/v1/"):] + "/sessions/sess-1-shim"
		switch {
		case req.Method == http.MethodPost && rest == "/sessions":
			req.Body.Close()
			return respond(200, map[string]any{
				"session_id": "sess-1-shim", "epoch": 1, "heartbeat_interval_seconds": 1,
				"lease_ttl_seconds": 60, "poll_wait_max_seconds": 1,
				"transports": map[string]string{"websocket": root + "/stream", "long_poll": root + "/poll"},
			})
		case strings.HasSuffix(rest, "/stream"):
			return respond(400, map[string]any{"error": map[string]string{"code": "invalid_request", "message": "no upgrade"}})
		case req.Method == http.MethodDelete:
			return &http.Response{StatusCode: 204, Body: io.NopCloser(bytes.NewReader(nil))}, nil
		case strings.HasSuffix(rest, "/poll"):
			time.Sleep(150 * time.Millisecond)
			forwarded := req.Clone(req.Context())
			forwarded.URL.Path = base + "/heartbeat"
			resp, err := inner(forwarded)
			if err != nil || resp.StatusCode != 200 {
				return resp, err
			}
			var state map[string]any
			data, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if json.Unmarshal(data, &state) != nil {
				return nil, io.ErrUnexpectedEOF
			}
			state["session"] = map[string]any{"session_id": "sess-1-shim", "epoch": 1, "transport": "long_poll", "wake_reason": "heartbeat"}
			return respond(200, state)
		}
		return inner(req)
	}
}
