package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"sync/atomic"
	"testing"

	corgi "github.com/whippet/corgi/sdks/go"
)

func TestSubprojectTransfer(t *testing.T) {
	data, err := os.ReadFile("../../../integration/testdata/subproject/sp4.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases struct {
		Wire map[string]struct {
			Method, Path   string
			Headers        map[string]string
			Body, Response json.RawMessage
			HTTP           int
		}
	}
	if err = json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	const child = "prj_019b4a2e-7c12-7000-8000-123456789ab1"
	const id = "019b4a2e-7c12-7000-8000-123456789ac1"
	ctx := context.Background()
	for name, v := range cases.Wire {
		t.Run(name, func(t *testing.T) {
			var calls atomic.Int32
			key := v.Headers["Idempotency-Key"]
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != v.Method || r.URL.RequestURI() != v.Path || r.Header.Get("Idempotency-Key") != key || len(r.Header.Values("Idempotency-Key")) > 1 || (name != "noSession" && r.Header.Get("Cookie") == "") {
					t.Error("incorrect transfer request")
				}
				if v.Body != nil {
					var got, want any
					if json.NewDecoder(r.Body).Decode(&got) != nil || json.Unmarshal(v.Body, &want) != nil || !reflect.DeepEqual(got, want) {
						t.Errorf("body %v", got)
					}
				}
				w.WriteHeader(v.HTTP)
				w.Write(v.Response)
			}))
			defer srv.Close()
			c, err := NewClient(Config{BaseURL: srv.URL, AllowInsecureHTTP: true})
			if err != nil {
				t.Fatal(err)
			}
			if name != "noSession" {
				c.SetSessionCookie("example")
			}
			var out any
			switch name {
			case "inbox", "acceptedList", "noSession":
				out, err = c.ListSubprojectTransfers(ctx, "beta")
			case "preview", "oldProjection", "readOnly":
				out, err = c.PreviewSubprojectTransfer(ctx, "alpha", child)
			case "accept", "reject", "cancel", "emptyDecision", "wrongSide", "staleEpoch":
				var req SubprojectTransferDecision
				if err = json.Unmarshal(v.Body, &req); err != nil {
					t.Fatal(err)
				}
				switch name {
				case "reject", "emptyDecision":
					out, err = c.RejectSubprojectTransfer(ctx, "beta", id, req)
				case "cancel":
					out, err = c.CancelSubprojectTransfer(ctx, "alpha", id, req)
				case "wrongSide":
					out, err = c.AcceptSubprojectTransfer(ctx, "alpha", id, req)
				default:
					out, err = c.AcceptSubprojectTransfer(ctx, "beta", id, req)
				}
			default:
				var req SubprojectTransferRequest
				if err = json.Unmarshal(v.Body, &req); err != nil {
					t.Fatal(err)
				}
				req.IdempotencyKey = key
				out, err = c.RequestSubprojectTransfer(ctx, "alpha", child, req)
			}
			if v.HTTP == 400 {
				if err == nil || calls.Load() != 0 {
					t.Fatal("invalid request sent")
				}
				return
			}
			if calls.Load() != 1 {
				t.Fatal("expected one request")
			}
			if v.HTTP != 200 {
				var problem struct{ Error struct{ Code string } }
				if json.Unmarshal(v.Response, &problem) != nil {
					t.Fatal("bad fixture")
				}
				if api, ok := corgi.IsAPIError(err); !ok || api.StatusCode != v.HTTP || api.Code != problem.Error.Code {
					t.Fatal(err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			raw, err := json.Marshal(out)
			var got, want any
			if err != nil || json.Unmarshal(raw, &got) != nil || json.Unmarshal(v.Response, &want) != nil || !reflect.DeepEqual(got, want) {
				t.Fatal("incorrect transfer response", got)
			}
		})
	}
}
