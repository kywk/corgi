package gateway

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestConsumerSubprojectCreateVectors(t *testing.T) {
	var fixture struct {
		Wire map[string]struct {
			Method, Path string
			Body         json.RawMessage
			Headers      map[string]string
			HTTP         int
		}
	}
	data, err := os.ReadFile("../../integration/testdata/subproject/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	for name, v := range fixture.Wire {
		if v.Method != "POST" || !strings.HasSuffix(v.Path, "/subprojects") || v.HTTP != 400 && v.HTTP != 201 && v.HTTP != 200 {
			continue
		}
		t.Run(name, func(t *testing.T) {
			r := httptest.NewRequest(v.Method, v.Path, strings.NewReader(string(v.Body)))
			r.Header.Set("Content-Type", "application/json")
			for k, x := range v.Headers {
				r.Header.Set(k, x)
			}
			_, err := parseConsumerSubproject(r)
			if (err != nil) != (v.HTTP == 400) {
				t.Fatalf("HTTP %d vector, parse error %v", v.HTTP, err)
			}
		})
	}
}

func TestConsumerSubprojectCanonicalInput(t *testing.T) {
	parse := func(body string) (consumerSubprojectInput, error) {
		r := httptest.NewRequest("POST", "/", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Idempotency-Key", "repeat")
		return parseConsumerSubproject(r)
	}
	a, err := parse(`{"externalProjectId":"..","name":"甲"}`)
	if err != nil {
		t.Fatal(err)
	}
	b, err := parse(`{"name":"\u7532", "externalProjectId":".."}`)
	if err != nil || a != b || a.hash == "" {
		t.Fatalf("inconsistent request hash: %v", err)
	}
	for _, body := range []string{
		`{"name":"a","name":"b","externalProjectId":"x"}`,
		`{"name":"a","ExternalProjectId":"x"}`,
		`{"name":"\ud800","externalProjectId":"x"}`,
		`{"name":"a","externalProjectId":"x"}{}`,
	} {
		if _, err := parse(body); err == nil {
			t.Errorf("accepted %s", body)
		}
	}
}

func TestConsumerSubprojectCursor(t *testing.T) {
	block, err := aes.NewCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	op := operation{gateway: &Gateway{cipher: aead}}
	op.actor.WorkspaceID = "workspace"
	op.actor.ProjectID = projectA
	op.actor.keyID = "key"
	op.actor.accessClientID = "client"
	page := func(q string) (consumerSubprojectFilter, []any, error) {
		op.request = httptest.NewRequest("GET", "/?"+q, nil)
		return parseConsumerSubprojectPage(&op)
	}
	first, binding, err := page("externalProjectId=..")
	if err != nil || first.limit != 51 {
		t.Fatal(first, err)
	}
	cursor, err := op.projectResourceCursor(projectResourcePosition{projectB, projectA}, binding)
	if err != nil {
		t.Fatal(err)
	}
	q := "externalProjectId=..&cursor=" + cursor
	if next, _, err := page(q); err != nil || next.after != projectB {
		t.Fatal(next, err)
	}
	for _, bad := range []string{"limit=101", "limit=0", "limit=2&limit=2", "status=unknown", "cursor=", "externalProjectId=a%0A", "cursor=" + cursor, q + "&status=AVAILABLE"} {
		if _, _, err := page(bad); err == nil {
			t.Errorf("accepted invalid filter %q", bad)
		}
	}
	op.actor.keyID = "other"
	if _, _, err := page(q); err == nil {
		t.Error("cursor accepted for another key")
	}
	op.actor.keyID = "key"
	op.actor.ProjectID = projectB
	if _, _, err := page(q); err == nil {
		t.Error("cursor accepted for another parent")
	}
}

func TestConsumerSubprojectRoutes(t *testing.T) {
	g := &Gateway{mux: http.NewServeMux()}
	g.subprojectRoutes()
	const p = "/v1/projects/testing/subprojects"
	for _, tc := range []struct{ method, path, pattern string }{
		{"POST", p, "POST /v1/projects/{project}/subprojects"},
		{"GET", p, "GET /v1/projects/{project}/subprojects"},
		{"GET", p + "/" + projectB, "GET /v1/projects/{project}/subprojects/{childId}"},
		{"POST", p + "/status-query", "POST /v1/projects/{project}/subprojects/status-query"},
		{"PATCH", p + "/" + projectB, "PATCH /v1/projects/{project}/subprojects/{childId}"},
		{"POST", p + "/" + projectB + "/archive", "POST /v1/projects/{project}/subprojects/{childId}/archive"},
	} {
		_, pattern := g.mux.Handler(httptest.NewRequest(tc.method, tc.path, nil))
		if pattern != tc.pattern {
			t.Errorf("%s %s: got %q, want %q", tc.method, tc.path, pattern, tc.pattern)
		}
	}
}
