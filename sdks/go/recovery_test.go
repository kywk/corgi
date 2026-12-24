package corgi

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestRecovery(t *testing.T) {
	const base = "/v1/projects/p/agents/a"
	var cards atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.RequestURI {
		case "GET " + base + "/.well-known/agent-card.json":
			if cards.Add(1) > 3 {
				io.WriteString(w, "{}")
				return
			}
			io.WriteString(w, `{"capabilities":{"extensions":[{"uri":"https://corgi.internal/ext/recovery/v1","params":{"lookupByMessageId":true,"retention":"taskLifetime"}}]}}`)
		case "GET " + base + "/http/v1/tasks?pageSize=1":
			if r.Header.Get("A2A-Extensions") != recoveryURI {
				t.Error("missing extension")
			}
			w.Header().Set("A2A-Extensions", recoveryURI)
			w.Header().Set("Corgi-Lookup", "unknown")
			if r.Header.Get("Corgi-Message-Id") == "5risP3g" {
				w.Header().Set("Corgi-Lookup", "found")
			}
			if r.Header.Get("Corgi-Message-Id") == "eA" {
				io.WriteString(w, `{"tasks":[]}`)
				return
			}
			io.WriteString(w, `{"tasks":[{"id":"t"}]}`)
		case "POST " + base + "/http/v1/tasks/t:subscribe":
			b, _ := io.ReadAll(r.Body)
			if cards.Load() != 0 || strings.TrimSpace(string(b)) != "{}" || r.Header.Get("Accept") != "text/event-stream" {
				t.Error("bad subscription")
			}
			io.WriteString(w, "data: {\"id\":\"t\"}\n\n")
		default:
			t.Error(r.RequestURI)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	c := NewClient(server.URL, "token")
	a := Agent{Alias: "a", CardURL: server.URL + base + "/.well-known/agent-card.json"}
	ctx := context.Background()
	stream, err := c.SubscribeToTask(ctx, a, "t")
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if event, err := stream.Next(); err != nil || event["id"] != "t" {
		t.Fatal(event, err)
	}
	if task, err := c.GetTaskByMessageID(ctx, a, "測?x"); err != nil || task["id"] != "t" {
		t.Fatal(task, err)
	}
	if task, err := c.GetTaskByMessageID(ctx, a, "x"); err != nil || task != nil {
		t.Fatal(task, err)
	}
	for _, id := range []string{"mismatch", "測?x"} {
		if _, err := c.GetTaskByMessageID(ctx, a, id); err == nil {
			t.Fatal(id)
		}
	}
}

func TestRecoverTaskWithoutCard(t *testing.T) {
	var echo, lookup, body string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.RequestURI != "/v1/projects/p/agents/a/http/v1/tasks?pageSize=1" || r.Header.Get("A2A-Extensions") != recoveryURI || r.Header.Get("Corgi-Message-Id") != "5risP3g" {
			t.Error("unexpected request", r.RequestURI, r.Header)
		}
		w.Header().Set("A2A-Extensions", echo)
		w.Header().Set("Corgi-Lookup", lookup)
		io.WriteString(w, body)
	}))
	defer server.Close()
	c := NewClient(server.URL, "token")
	c.CardKeys = &JWKS{}
	a := Agent{Alias: "a", CardURL: server.URL + "/v1/projects/p/agents/a/.well-known/agent-card.json"}
	const one, none = `{"tasks":[{"id":"t"}]}`, `{"tasks":[]}`
	for _, tc := range []struct {
		echo, lookup, body, id string
		fail                   bool
	}{
		{recoveryURI, "found", one, "t", false},
		{ReceiptURI + ", " + recoveryURI, "unknown", none, "", false},
		{"", "", one, "", true},
		{"", "unknown", none, "", true},
		{recoveryURI, "unknown", one, "", true},
		{recoveryURI, "found", none, "", true},
		{recoveryURI, "", none, "", true},
		{recoveryURI, "unknown", `{}`, "", true},
	} {
		echo, lookup, body = tc.echo, tc.lookup, tc.body
		task, err := c.RecoverTask(context.Background(), a, "測?x")
		if (err != nil) != tc.fail || tc.id == "" && task != nil || tc.id != "" && task["id"] != tc.id {
			t.Errorf("%+v: %v %v", tc, task, err)
		}
	}
	for _, id := range []string{"", "\xff"} {
		if _, err := c.RecoverTask(context.Background(), a, id); err == nil {
			t.Error("accepted an invalid message ID")
		}
	}
}
