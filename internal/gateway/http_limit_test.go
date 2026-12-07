package gateway

import (
	"net/http/httptest"
	"testing"
)

func TestRequestBodyLimitAllowsProviderResults(t *testing.T) {
	cases := []struct {
		method, path string
		want         int64
	}{
		{"POST", "/v1/model-providers/boreal/calls/call-1/result", providerResultLimit},
		{"POST", "/v1/model-providers/boreal/calls/call-1/accept", requestLimit},
		{"PUT", "/v1/model-providers/boreal/calls/call-1/result", requestLimit},
		{"POST", "/v1/nodes/n1/heartbeat", requestLimit},
	}
	for _, c := range cases {
		if got := requestBodyLimit(httptest.NewRequest(c.method, c.path, nil)); got != c.want {
			t.Errorf("%s %s: got %d want %d", c.method, c.path, got, c.want)
		}
	}
}
