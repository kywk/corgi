package artifact

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// Exercise the real SDK wire format without relying on a developer's AWS account.
func testBucket(t *testing.T) *S3 {
	t.Helper()
	var mu sync.Mutex
	data := map[string][]byte{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		key, ok := strings.CutPrefix(r.URL.Path, "/results/")
		if !ok || !digestPattern.MatchString(key) {
			t.Errorf("unexpected object path %s", r.URL.Path)
			w.WriteHeader(400)
			return
		}
		switch r.Method {
		case "PUT":
			if r.Header.Get("If-None-Match") != "*" {
				t.Error("missing create-only precondition")
			}
			if _, ok := data[key]; ok {
				w.WriteHeader(412)
				return
			}
			b, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
				w.WriteHeader(400)
				return
			}
			data[key] = b
		case "GET":
			b, ok := data[key]
			if !ok {
				w.WriteHeader(404)
				return
			}
			w.Write(b)
		case "DELETE":
			delete(data, key)
			w.WriteHeader(204)
		default:
			w.WriteHeader(405)
		}
	}))
	t.Cleanup(func() {
		srv.Close()
		if len(data) != 0 {
			t.Error("uncollected S3 objects")
		}
	})
	client := s3.New(s3.Options{Region: "us-east-1", Credentials: aws.AnonymousCredentials{}, BaseEndpoint: &srv.URL, UsePathStyle: true, HTTPClient: srv.Client(), RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired})
	return &S3{client, "results"}
}
