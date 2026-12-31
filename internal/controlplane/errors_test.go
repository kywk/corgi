package controlplane

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/whippet/corgi/internal/events"
	"github.com/whippet/corgi/internal/platform/httpkit"
)

func TestInvalidEventEndpointIsClientError(t *testing.T) {
	if got := statusOf(fmt.Errorf("%w: no such host", events.ErrEndpoint)); got != 400 {
		t.Fatal(got)
	}
	if got := statusOf(errors.New("unexpected")); got != 500 {
		t.Fatal(got)
	}
}

func TestContractMismatchNamesFieldWithoutValue(t *testing.T) {
	var issue route
	for _, op := range routes() {
		if op.Name == "listAgentGroups" {
			issue = op
		}
	}
	w := httptest.NewRecorder()
	err := issue.respond(w, map[string]any{"items": []map[string]any{{"id": map[string]string{"token": "one-time-secret"}}}})
	if err == nil || strings.Contains(err.Error(), "one-time-secret") || !strings.Contains(err.Error(), "/items/0") {
		t.Fatal(err)
	}
	if w.Body.Len() != 0 {
		t.Fatal("wrote an invalid response")
	}
}

func TestProblemNamesReason(t *testing.T) {
	ops := map[string]route{}
	for _, op := range routes() {
		ops[op.Name] = op
	}
	for _, c := range []struct{ op, body, want string }{
		{"createAdminUser", `{`, `invalid_json null 請求內容不是有效的 JSON。`},
		{"createAdminUser", `[]`, `body_malformed null 請求內容不符合 API 規格：格式不正確。`},
		{"createAdminUser", `{}`, `fields_missing {"fields":["id","login"]} 請求內容不符合 API 規格：缺少 id、login。`},
		{"createAdminUser", `{"id":"a","login":"b","extra":1}`, `fields_unknown {"fields":["extra"]} 請求內容不符合 API 規格：不接受 extra。`},
		{"createAdminUser", `{"id":1,"login":"b"}`, `field_invalid {"field":"id"} 請求內容不符合 API 規格：id 的值不正確。`},
		{"putWorkspaceMember", `{"role":"member","projects":[{"projectId":"prj_1"}]}`, `nested_fields_missing {"fields":["role"],"parent":"projects.0"} 請求內容不符合 API 規格：缺少 projects.0 的 role。`},
		{"putWorkspaceMember", `{"role":"member","projects":[{"projectId":"prj_1","role":"project admin","extra":1}]}`, `nested_fields_unknown {"fields":["extra"],"parent":"projects.0"} 請求內容不符合 API 規格：不接受 projects.0 的 extra。`},
	} {
		w := httptest.NewRecorder()
		problem(w, ops[c.op].validateJSON([]byte(c.body)))
		var p httpkit.ProblemDetail
		if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil || w.Code != 400 {
			t.Fatal(w.Code, err)
		}
		params, _ := json.Marshal(p.Params)
		if got := fmt.Sprintf("%s %s %s", p.Code, params, p.Detail); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.body, got, c.want)
		}
	}
}
