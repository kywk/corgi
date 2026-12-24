package corgi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

type evidence struct {
	JWKS  JWKS
	Cards []struct {
		Name, Card string
		Valid      bool
	}
	Task, Output string
	JWSParts     []string
}

// See sdks/testdata/generate.go.
func readEvidence(t *testing.T) (e evidence) {
	t.Helper()
	b, err := os.ReadFile("../testdata/evidence.json")
	if err != nil || json.Unmarshal(b, &e) != nil || len(e.Cards) == 0 {
		t.Fatal("unreadable evidence", err)
	}
	e.Task = strings.Replace(e.Task, "JWS_PARTS", strings.Join(e.JWSParts, "."), 1)
	return e
}

func (e evidence) card(name string) []byte {
	for _, c := range e.Cards {
		if c.Name == name {
			return []byte(c.Card)
		}
	}
	return nil
}

func TestVerifyCard(t *testing.T) {
	e := readEvidence(t)
	for _, c := range e.Cards {
		if VerifyCard([]byte(c.Card), e.JWKS) != c.Valid {
			t.Errorf("%s: want %v", c.Name, c.Valid)
		}
		if VerifyCard([]byte(c.Card), JWKS{}) {
			t.Errorf("%s: verified without keys", c.Name)
		}
	}
	// A lenient decoder reads the invalid byte as the signed U+FFFD.
	broken := bytes.Replace(e.card("replacement character"), []byte(`\ufffd`), []byte("\xff"), 1)
	if VerifyCard(broken, e.JWKS) {
		t.Error("verified invalid UTF-8")
	}
	for _, change := range []func(*JWK){
		func(k *JWK) { k.Kty = "EC" }, func(k *JWK) { k.Crv = "X25519" }, func(k *JWK) { k.X = "AA" },
		func(k *JWK) { k.Alg = "ES256" }, func(k *JWK) { k.Use = "enc" }, func(k *JWK) { k.X = e.JWKS.Keys[0].X },
	} {
		key := e.JWKS.Keys[1]
		change(&key)
		if VerifyCard(e.card("plain"), JWKS{Keys: []JWK{key}}) {
			t.Errorf("verified with %+v", key)
		}
	}
}

func TestCardKeys(t *testing.T) {
	e := readEvidence(t)
	card, cards, lookups := []byte(nil), 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/agent-card.json") {
			cards++
			w.Write(card)
			return
		}
		lookups++
		w.Header().Set("A2A-Extensions", recoveryURI)
		w.Header().Set("Corgi-Lookup", "found")
		io.WriteString(w, `{"tasks":[{"id":"t"}]}`)
	}))
	defer server.Close()
	ctx, c := context.Background(), NewClient(server.URL, "token")
	a := Agent{Alias: "a", CardURL: server.URL + "/v1/projects/p/agents/a/.well-known/agent-card.json"}

	c.CardKeys = &e.JWKS
	card = e.card("unicode")
	if raw, err := c.GetCard(ctx, a); err != nil || !bytes.Equal(raw, card) {
		t.Fatal(string(raw), err)
	}
	if ok, err := c.SupportsRecovery(ctx, a); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if task, err := c.GetTaskByMessageID(ctx, a, "m"); err != nil || task["id"] != "t" || cards != 3 || lookups != 1 {
		t.Fatal(task, err, cards, lookups)
	}

	rejected := func(name string) {
		t.Helper()
		_, getErr := c.GetCard(ctx, a)
		_, supportErr := c.SupportsRecovery(ctx, a)
		_, taskErr := c.GetTaskByMessageID(ctx, a, "m")
		for _, err := range []error{getErr, supportErr, taskErr} {
			if !errors.Is(err, ErrUnverifiedCard) {
				t.Errorf("%s: %v", name, err)
			}
		}
		if lookups != 1 {
			t.Errorf("%s: sent a lookup", name)
		}
	}
	for _, name := range []string{"tampered value", "no signatures", "empty"} {
		card = e.card(name)
		rejected(name)
	}
	card = e.card("plain")
	c.CardKeys = &JWKS{}
	rejected("empty keys")

	// Without keys an unsigned card still works.
	c.CardKeys = nil
	card = e.card("no signatures")
	if raw, err := c.GetCard(ctx, a); err != nil || !bytes.Equal(raw, card) {
		t.Fatal(string(raw), err)
	}
	if task, err := c.GetTaskByMessageID(ctx, a, "m"); err != nil || task["id"] != "t" {
		t.Fatal(task, err)
	}
}
