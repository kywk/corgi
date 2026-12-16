//go:build go1.25

package corgi

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"testing/synctest"
	"time"
)

func TestSubprojectTransferLateResponses(t *testing.T) {
	cases := runtimeCases(t)
	for _, late := range []int{200, 304} {
		t.Run(http.StatusText(late), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := t.Context()
				var detail SubprojectDetail
				if err := json.Unmarshal(cases["partialDetail"].Response, &detail); err != nil {
					t.Fatal(err)
				}
				release := make(chan struct{})
				beats, reads, sends := 0, 0, 0
				opts := subprojectOptions("testing", func(r *http.Request) *http.Response {
					switch r.URL.Path {
					case "/v1/handshake":
						return exchangeChild(t, r, cases["childHello"])
					case cases["partialAvailability"].Path:
						beats++
						v := cases["partialAvailability"]
						switch beats {
						case 1:
							return exchangeChild(t, r, v)
						case 2:
							if r.Header.Get("If-None-Match") != `"partial"` {
								t.Error("missing conditional heartbeat")
							}
							<-release
							if late == 304 {
								v.HTTP = 304
								v.Response = nil
							}
							return exchangeChild(t, r, v)
						case 3:
							if r.Header.Get("If-None-Match") != "" {
								t.Error("reused old validator")
							}
							var next ProjectResult
							json.Unmarshal(v.Response, &next)
							next.Revision = 30
							next.Agents[1].BindingID = "bind_beta"
							v.Response, _ = json.Marshal(next)
							res := exchangeChild(t, r, v)
							res.Header.Set("ETag", `"beta"`)
							return res
						}
					case cases["partialDetail"].Path:
						reads++
						if reads == 2 {
							<-release
							return exchangeChild(t, r, cases["partialDetail"])
						}
						b, _ := json.Marshal(detail)
						return response(200, string(b))
					case cases["send"].Path:
						sends++
						var msg nativeMessage
						if json.NewDecoder(r.Body).Decode(&msg) != nil || msg.BindingID != "bind_beta" {
							t.Error("stale binding")
						}
						return response(503, `{"error":{"code":"runtime_unavailable","retryable":true}}`)
					}
					t.Error("unexpected call", r.URL.Path)
					return response(500, "")
				})
				opts.RetryPolicy = nil
				s, err := NewSubprojectClient(ctx, opts)
				if err != nil {
					t.Fatal(err)
				}
				h, err := s.Open(ctx, "WS-001")
				if err != nil {
					t.Fatal(err)
				}
				defer h.Close()
				if err = h.Refresh(ctx); err != nil {
					t.Fatal(err)
				}
				if _, err = h.Status(ctx); err != nil {
					t.Fatal(err)
				}
				oldBeat, oldRead := make(chan error, 1), make(chan error, 1)
				go func() { oldBeat <- h.Refresh(ctx) }()
				go func() { _, err := h.Status(ctx); oldRead <- err }()
				synctest.Wait()
				detail.Revision++
				detail.Status = "PENDING_CONFIGURATION"
				detail.Agents[1] = detail.Agents[0]
				detail.Agents[1].Name = "writer"
				detail.Available, detail.Configured = 0, 0
				if _, err = h.Status(ctx); err != nil {
					t.Fatal(err)
				}
				req := SendMessageRequest{Message: Message{Parts: []Part{{Text: "test"}}}}
				_, err = h.Invoke(ctx, "writer", req)
				var problem *SDKError
				if !errors.As(err, &problem) || problem.Code != "agent_not_configured" || problem.Retryable || sends != 0 {
					t.Fatal(err, sends)
				}
				if err = h.Refresh(ctx); err != nil {
					t.Fatal(err)
				}
				close(release)
				if <-oldBeat == nil || !errors.As(<-oldRead, &problem) || problem.Code != "stale_snapshot" {
					t.Fatal("accepted stale response")
				}
				if st := h.project.Agent("writer").Status(); !st.Available || st.BindingID != "bind_beta" || h.project.tag != `"beta"` {
					t.Fatal(st)
				}
				if _, err = h.Invoke(ctx, "writer", req); err == nil || sends != 1 {
					t.Fatal(err, sends)
				}
				h.Close()
				time.Sleep(time.Minute)
				synctest.Wait()
				if beats != 3 || len(s.c.refs) != 0 {
					t.Fatal(beats, len(s.c.refs))
				}
			})
		})
	}
}

func TestSubprojectTransferDenialAndRotation(t *testing.T) {
	cases := runtimeCases(t)
	for name, status := range map[string]int{"forbidden": 403, "project_inaccessible": 404, "unauthenticated": 401} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := t.Context()
				open := func(key string) *Subproject {
					opts := subprojectOptions("testing", func(r *http.Request) *http.Response {
						if r.Header.Get("Authorization") != "Bearer "+key {
							t.Error("wrong credential")
						}
						switch r.URL.Path {
						case "/v1/handshake":
							return response(200, string(cases["childHello"].Response))
						case cases["partialAvailability"].Path:
							res := response(200, string(cases["partialAvailability"].Response))
							res.Header.Set("Date", "Thu, 01 Jan 2026 00:00:00 GMT")
							res.Header.Set("ETag", `"current"`)
							return res
						case cases["partialDetail"].Path:
							return response(status, `{"error":{"code":"`+name+`","message":"denied"}}`)
						case cases["send"].Path:
							if key == "rotated" {
								return response(200, string(cases["send"].Response))
							}
						}
						t.Error("unexpected call", r.URL.Path)
						return response(500, "")
					})
					opts.APIKey = key
					s, err := NewSubprojectClient(ctx, opts)
					if err != nil {
						t.Fatal(err)
					}
					h, err := s.Open(ctx, "WS-001")
					if err != nil {
						t.Fatal(err)
					}
					if err = h.Refresh(ctx); err != nil || !h.project.IsAvailable() {
						t.Fatal(err)
					}
					return h
				}
				old := open("original")
				defer old.Close()
				if _, err := old.Status(ctx); err == nil || old.project.Status().State != Unauthorized {
					t.Fatal(err)
				}
				req := SendMessageRequest{Message: Message{Parts: []Part{{Text: "test"}}}}
				if status == 401 {
					rotated := open("rotated")
					defer rotated.Close()
					if _, err := rotated.Invoke(ctx, "writer", req); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := old.Invoke(ctx, "writer", req); err == nil {
					t.Fatal("old credential still usable")
				}
			})
		})
	}
}
