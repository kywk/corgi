package controlplane

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestConsoleSettings(t *testing.T) {
	c := Config{AdminDir: t.TempDir(), AdminBasePath: "/ops/", Console: Console{PublicURL: "https://gw.example/base", AccountLogin: true}}
	w := httptest.NewRecorder()
	New(c).ServeHTTP(w, httptest.NewRequest("GET", "/ops/config.json", nil))
	if want := `{"publicUrl":"https://gw.example/base","tokenLogin":false,"accountLogin":true}`; w.Code != 200 || strings.TrimSpace(w.Body.String()) != want || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Code, w.Body, w.Header())
	}
	c.AdminDir = ""
	w = httptest.NewRecorder()
	New(c).ServeHTTP(w, httptest.NewRequest("GET", "/ops/config.json", nil))
	if w.Code != 404 {
		t.Fatal("served without a console", w.Code)
	}
}
