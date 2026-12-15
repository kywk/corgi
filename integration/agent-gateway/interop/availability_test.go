package interop

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
)

func TestPA41(t *testing.T) {
	if os.Getenv("CORGI_PA41") != "1" {
		t.Skip("set CORGI_PA41=1 for three SDKs")
	}
	data, err := os.ReadFile("../../testdata/availability/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Wire map[string]struct {
			Path     string
			Body     struct{ Projects []struct{ Ref string } }
			Response json.RawMessage
		}
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	w := fixture.Wire
	for _, lang := range []string{"go", "java", "node"} {
		for _, mode := range []string{"snapshot", "stale"} {
			t.Run(lang+"/"+mode, func(t *testing.T) {
				stale := mode == "stale"
				a, b := w["helloA"].Body.Projects[0].Ref, w["helloB"].Body.Projects[0].Ref
				var mu sync.Mutex
				phase := 0
				hands, polls := map[string]int{}, map[string]int{}
				ids := map[string]bool{}
				sends := []string{"fast", "sibling", "slow"}
				if stale {
					sends = append(sends, "stale")
				}
				sends = append(sends, "sibling", "peer", "restored")
				denied := 0
				n := 0
				server := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
					mu.Lock()
					defer mu.Unlock()
					out.Header().Set("Content-Type", "application/json")
					if r.Header.Get("Authorization") != "Bearer synthetic" {
						t.Error("wrong credential")
						out.WriteHeader(401)
						return
					}
					path := r.URL.Path
					switch {
					case r.Method == "POST" && path == "/v1/handshake":
						var req struct{ Projects []struct{ Ref string } }
						if json.NewDecoder(r.Body).Decode(&req) == nil && len(req.Projects) == 1 {
							ref := req.Projects[0].Ref
							if key := map[string]string{a: "helloA", b: "helloB"}[ref]; key != "" {
								hands[ref]++
								out.Write(w[key].Response)
								return
							}
						}
					case r.Method == "GET" && path == w["B1"].Path:
						polls["B1"]++
						out.Write(w["B1"].Response)
						return
					case r.Method == "GET" && path == w["A1"].Path:
						key := "A1"
						// Keep the old snapshot until the stale request reaches the server.
						if phase == 1 && (!stale || denied == 1) {
							key = "A2"
						} else if phase == 2 {
							key = "A5"
						}
						polls[key]++
						out.Write(w[key].Response)
						return
					case r.Method == "POST" && n < len(sends) && path == w[sends[n]].Path:
						var req struct {
							Message struct {
								MessageID string
								Parts     []struct{ Text string }
							}
						}
						if json.NewDecoder(r.Body).Decode(&req) != nil || req.Message.MessageID == "" || ids[req.Message.MessageID] || len(req.Message.Parts) != 1 || req.Message.Parts[0].Text != "pa41-"+sends[n] {
							t.Errorf("bad or replayed message %d", n)
						}
						ids[req.Message.MessageID] = true
						label := sends[n]
						n++
						if label == "stale" {
							denied++
							out.WriteHeader(403)
							out.Write(w["stale"].Response)
							return
						}
						fmt.Fprintf(out, `{"task":{"id":"task-%d","status":{"state":"TASK_STATE_COMPLETED"}}}`, n)
						return
					}
					t.Errorf("unexpected HTTP %s %s at send %d", r.Method, path, n)
					out.WriteHeader(400)
				}))
				defer server.Close()
				Run(t, lang, Config{Endpoint: server.URL, APIKey: "synthetic", ProjectA: a, ProjectB: b, X: "x", Y: "y", Stale: stale}, func(enabled bool) {
					mu.Lock()
					defer mu.Unlock()
					if !enabled && phase == 0 && n == 3 || enabled && phase == 1 && n == len(sends)-1 && polls["A2"] > 0 {
						phase++
						return
					}
					t.Fatalf("bad transition phase=%d sends=%d polls=%v", phase, n, polls)
				})
				mu.Lock()
				defer mu.Unlock()
				if phase != 2 || n != len(sends) || hands[a] != 1 || hands[b] != 1 || polls["A1"] == 0 || polls["B1"] == 0 || polls["A5"] == 0 {
					t.Error("missing transition, handshake, snapshot or send")
				}
				t.Logf("handshake=%v snapshots=%v switches=%d sends=%d completed=%d", hands, polls, phase, n, n-denied)
			})
		}
	}
}
