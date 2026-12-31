package httpkit

import (
	"encoding/json"
	"errors"
	"net"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"strings"
	"testing"
)

func TestSafeDialContext(t *testing.T) {
	for _, host := range []string{"localhost", "127.0.0.1", "0.0.0.0", "10.1.2.3", "172.31.255.255", "192.168.1.1", "169.254.169.254", "100.64.0.0", "100.127.255.255", "198.18.0.0", "198.19.255.255", "::1", "fe80::1", "fc00::1", "fdab::1", "::ffff:10.0.0.1"} {
		conn, err := SafeDialContext(t.Context(), "tcp", net.JoinHostPort(host, "80"))
		if conn != nil {
			conn.Close()
		}
		if !errors.Is(err, ErrBlocked) {
			t.Errorf("%s: %v", host, err)
		}
	}
	for _, host := range []string{"8.8.8.8", "100.128.0.1", "198.20.0.1", "2606:4700:4700::1111"} {
		if !allowed(netip.MustParseAddr(host)) {
			t.Errorf("blocked %s", host)
		}
	}
}

func TestProblem(t *testing.T) {
	w := httptest.NewRecorder()
	WriteProblem(w, ProblemDetail{Status: 404, Detail: "missing"})
	var p ProblemDetail
	if w.Code != 404 || w.Header().Get("Content-Type") != "application/problem+json" || json.Unmarshal(w.Body.Bytes(), &p) != nil || !reflect.DeepEqual(p, ProblemDetail{Type: "about:blank", Title: "Not Found", Status: 404, Detail: "missing"}) || strings.Contains(w.Body.String(), "code") {
		t.Fatal(w)
	}
}
