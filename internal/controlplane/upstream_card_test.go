package controlplane

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/catalog"
	"github.com/whippet/corgi/internal/platform/crypto"
	"github.com/whippet/corgi/internal/platform/httpkit"
)

func TestUpdateReadsTheCardAgain(t *testing.T) {
	version := "1"
	var sent []string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent = append(sent, r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{"name":"A","version":"` + version + `","supportedInterfaces":[{"url":"http://` + r.Host + `/a2a","protocolBinding":"JSONRPC","protocolVersion":"1.0"}]}`))
	}))
	defer up.Close()
	keys, err := crypto.NewKeyRing(1, map[int][]byte{1: []byte("12345678901234567890123456789012")})
	if err != nil {
		t.Fatal(err)
	}
	allow, err := httpkit.ParseUpstreamAllowlist("127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	store := &memUpstreamStore{}
	ops := UpstreamOperations(UpstreamConfig{Catalog: store, Credentials: store, KeyRing: keys, Allowlist: allow})
	call := func(op, id, body string) (map[string]any, error) {
		out, err := ops[op](t.Context(), Command{Input: Input{Path: map[string]string{"workspaceId": "w", "projectId": "p", "agentId": id}, Body: json.RawMessage(body)}})
		if err != nil {
			return nil, err
		}
		return out.(map[string]any), nil
	}

	// The endpoint differs from the advertised one, for example behind a proxy.
	proxied := up.URL + "/proxy"
	made, err := call("createUpstreamAgent", "", `{"alias":"a","name":"A","connectionMode":"direct","role":"worker","cardUrl":"`+up.URL+`/card","endpoint":"`+proxied+`","authType":"bearer","credential":"stored"}`)
	if err != nil {
		t.Fatal(err)
	}
	id := made["id"].(string)
	saved := store.agents[id]
	if made["cardUrl"] != up.URL+"/card" || saved.Endpoint != proxied || !strings.Contains(string(saved.AgentCard), proxied) || !strings.Contains(saved.FetchedCard, up.URL+"/a2a") {
		t.Fatalf("saved %+v", saved)
	}

	version = "2"
	if _, err = call("updateUpstreamAgent", id, `{"expectedRevision":1,"cardUrl":"`+up.URL+`/moved"}`); err != nil {
		t.Fatal(err)
	}
	saved = store.agents[id]
	if saved.CardURL != up.URL+"/moved" || saved.Endpoint != proxied || !strings.Contains(string(saved.AgentCard), `"version":"2"`) || !strings.Contains(string(saved.AgentCard), proxied) {
		t.Fatalf("updated %+v", saved)
	}
	if !slices.Equal(sent, []string{"Bearer stored", ""}) {
		t.Fatalf("a stored credential was sent to a new URL: %q", sent)
	}
	if _, err = call("updateUpstreamAgent", id, `{"expectedRevision":2,"cardUrl":"`+up.URL+`/card","credential":"typed"}`); err != nil || sent[2] != "Bearer typed" {
		t.Fatalf("sent %q, err=%v", sent, err)
	}

	store.agents["out"] = catalog.UpstreamAgent{Agent: catalog.Agent{AgentID: "out", Name: "O"}, Alias: "o", ConnectionMode: "outbound", AuthType: "none", Version: 1}
	if _, err = call("updateUpstreamAgent", "out", `{"expectedRevision":1,"cardUrl":"`+up.URL+`/card"}`); err == nil {
		t.Fatal("an outbound Agent accepted a card URL")
	}
}

func TestCardCheckStatus(t *testing.T) {
	at := time.Now()
	for want, c := range map[string]catalog.CardCheck{
		"":        {Version: 1},
		"matched": {Version: 1, CheckedAt: at},
		"failed":  {Version: 1, CheckedAt: at, Failure: "unreachable"},
		"drifted": {Version: 1, CheckedAt: at, Failure: "unreachable", Changes: []string{"skills"}},
	} {
		out := map[string]any{}
		addCardCheck(out, c)
		check, _ := out["cardCheck"].(map[string]any)
		got, _ := check["status"].(string)
		if got != want || want != "" && (check["error"] != nil) != (c.Failure != "") {
			t.Errorf("%+v reported %+v, want %q", c, check, want)
		}
	}
}
