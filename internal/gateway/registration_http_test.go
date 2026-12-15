package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRegistrationHTTPBoundary(t *testing.T) {
	const p = "/v1/projects/prj_a/"
	for _, path := range []string{"/v1/handshake", p + "registrations", p + "availability/query"} {
		t.Run(path, func(t *testing.T) {
			r := httptest.NewRequest("POST", path, strings.NewReader(strings.Repeat("x", 4<<20+1)))
			w := httptest.NewRecorder()
			g := Gateway{mux: http.NewServeMux()}
			g.serveHTTP(w, r)
			var body struct {
				Error struct {
					Code, TraceID, ActionRequired string
					Retryable                     *bool
				}
			}
			if w.Code != 413 || json.Unmarshal(w.Body.Bytes(), &body) != nil || body.Error.Code != "payload_too_large" || body.Error.TraceID == "" || body.Error.ActionRequired != "consumer" || body.Error.Retryable == nil || *body.Error.Retryable {
				t.Fatalf("unexpected oversize error: %d %s", w.Code, w.Body)
			}
		})
	}
	for _, path := range []string{p + "retirements", p + "agents/x/message:send", "/v1/admin/registrations", p + "registrations/other"} {
		if requestBodyLimit(httptest.NewRequest("POST", path, nil)) != requestLimit {
			t.Fatalf("changed unrelated limit for %s", path)
		}
	}
}

func TestRegistrationActionErrors(t *testing.T) {
	const p = "/v1/admin/workspaces/w/projects/p/"
	for _, path := range []string{p + "registrations", p + "registrations/reg_x/decisions", p + "registrations/reg_x/trials/t", p + "resources/r/actions", p + "bindings/b/actions", p + "access-clients/c/export", "/v1/projects/p/messages:send", "/v1/projects/p/messages:stream"} {
		r := httptest.NewRequest("POST", path, nil)
		w := httptest.NewRecorder()
		writeRequestError(w, r, errUnauthenticated)
		if requestBodyLimit(r) != requestLimit || !strings.Contains(w.Body.String(), `"traceId"`) || w.Code != 401 {
			t.Errorf("%s: unexpected limit or error %s", path, w.Body)
		}
		if (w.Header().Get("WWW-Authenticate") == "Bearer") == strings.HasPrefix(path, p) {
			t.Errorf("%s: wrong authentication challenge", path)
		}
	}
}
