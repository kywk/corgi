package corgi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

const accBase = "/v1/projects/p/agents/a"

type accAnswer struct {
	status     int
	echo       []string
	lookup     string
	body       string
	want       string // "task", "unknown" or "error"
	wantStatus int
}

func accFound(echo ...string) accAnswer {
	return accAnswer{echo: echo, lookup: "found", body: `{"tasks":[{"id":"t"}]}`, want: "task"}
}

func accBad(lookup, body string) accAnswer {
	return accAnswer{echo: []string{recoveryURI}, lookup: lookup, body: body, want: "error"}
}

func accAnswers() map[string]accAnswer {
	return map[string]accAnswer{
		"found":           accFound(recoveryURI),
		"listed echo":     accFound("x, " + recoveryURI),
		"repeated echo":   accFound("x", recoveryURI),
		"unknown":         {echo: []string{recoveryURI}, lookup: "unknown", body: `{"tasks":[]}`, want: "unknown"},
		"no echo":         {lookup: "found", body: `{"tasks":[{"id":"t"}]}`, want: "error"},
		"other echo":      {echo: []string{"x"}, lookup: "unknown", body: `{"tasks":[]}`, want: "error"},
		"old gateway":     {body: `{"tasks":[{"id":"newest"}]}`, want: "error"},
		"no lookup":       accBad("", `{"tasks":[{"id":"t"}]}`),
		"odd lookup":      accBad("maybe", `{"tasks":[]}`),
		"found nothing":   accBad("found", `{"tasks":[]}`),
		"found two":       accBad("found", `{"tasks":[{"id":"t"},{"id":"u"}]}`),
		"unknown a task":  accBad("unknown", `{"tasks":[{"id":"t"}]}`),
		"no tasks":        accBad("unknown", `{}`),
		"null tasks":      accBad("unknown", `{"tasks":null}`),
		"task without id": accBad("found", `{"tasks":[{}]}`),
		"number id":       accBad("found", `{"tasks":[{"id":1}]}`),
		"path id":         accBad("found", `{"tasks":[{"id":".."}]}`),
		"not JSON":        accBad("unknown", `{`),
		"forbidden":       {status: 403, body: `{"title":"no"}`, want: "error", wantStatus: 403},
		"missing":         {status: 404, body: `{}`, want: "error", wantStatus: 404},
	}
}

// accRecoveryServer refuses the card, as the Gateway does for a paused alias.
func accRecoveryServer(t *testing.T, answer *accAnswer, seen *[]string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*seen = append(*seen, r.Method+" "+r.RequestURI)
		if r.RequestURI != accBase+"/http/v1/tasks?pageSize=1" {
			http.NotFound(w, r)
			return
		}
		if !slices.Contains(accExtensions(r), recoveryURI) || r.Header.Get("Corgi-Message-Id") != "5risP3g" ||
			r.Header.Get("A2A-Version") != "1.0" || r.Header.Get("Authorization") != "Bearer token" || r.Method != "GET" {
			t.Errorf("bad lookup %s %v", r.Method, r.Header)
		}
		for _, value := range answer.echo {
			w.Header().Add("A2A-Extensions", value)
		}
		if answer.lookup != "" {
			w.Header().Set("Corgi-Lookup", answer.lookup)
		}
		if answer.status != 0 {
			w.WriteHeader(answer.status)
		}
		io.WriteString(w, answer.body)
	}))
}

func TestAcceptanceRecoverTask(t *testing.T) {
	var answer accAnswer
	var seen []string
	server := accRecoveryServer(t, &answer, &seen)
	defer server.Close()
	c := NewClient(server.URL, "token")
	a := Agent{Alias: "a", CardURL: server.URL + accBase + "/.well-known/agent-card.json"}
	ctx := context.Background()
	for _, keys := range []*JWKS{nil, {}} {
		c.CardKeys = keys
		for name, tc := range accAnswers() {
			answer, seen = tc, nil
			task, err := c.RecoverTask(ctx, a, "測?x")
			ok := map[string]bool{
				"task":    err == nil && task["id"] == "t",
				"unknown": err == nil && task == nil,
				"error":   err != nil && task == nil,
			}[tc.want]
			var problem *ProblemDetail
			if tc.wantStatus != 0 {
				ok = ok && errors.As(err, &problem) && problem.Status == tc.wantStatus
			}
			if !ok || len(seen) != 1 {
				t.Errorf("%s (card keys %v): task %v, err %v, requests %v", name, keys != nil, task, err, seen)
			}
		}
	}

	seen = nil
	for _, id := range []string{"", "\xff"} {
		if _, err := c.RecoverTask(ctx, a, id); err == nil {
			t.Errorf("message ID %q accepted", id)
		}
	}
	foreign := Agent{Alias: "a", CardURL: "http://other.invalid" + accBase + "/.well-known/agent-card.json"}
	if _, err := c.RecoverTask(ctx, foreign, "m"); err == nil || len(seen) != 0 {
		t.Errorf("sent a request for bad input: %v %v", err, seen)
	}

	// The existing method still reads the card first and so fails while paused.
	c.CardKeys, seen = nil, nil
	if _, err := c.GetTaskByMessageID(ctx, a, "測?x"); err == nil || len(seen) != 1 || seen[0] != "GET "+accBase+"/.well-known/agent-card.json" {
		t.Errorf("existing lookup: %v %v", err, seen)
	}
}
