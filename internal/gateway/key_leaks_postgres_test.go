package gateway

import (
	"strings"
	"testing"
)

func TestPA12Leak(t *testing.T) {
	g := keyFixture(t)
	v := keyCall(t, g, "alice", "POST", keyPath, keyIssueBody, 201)
	token := v["token"].(string)
	path := "/v1/admin/security/leaked-tokens"
	body := `{"token":"` + token + `","source":"` + token + `"}`
	keyCall(t, g, "manager", "POST", path, body, 403)
	keyCall(t, g, "auditor", "POST", path, body, 404)
	resolvePA12(t, g, token, "alpha", "/", nil)
	r := keyCall(t, g, "root", "POST", path, body, 200)
	if r["matched"] != true {
		t.Fatal("missed leak")
	}
	keyCall(t, g, "root", "POST", path, body, 200)
	resolvePA12(t, g, token, "beta", "/", errUnauthenticated)
	var exposed bool
	if err := g.db.QueryRow(`SELECT EXISTS(SELECT FROM gateway_audit a WHERE strpos(row_to_json(a)::text,$1)>0)
 OR EXISTS(SELECT FROM gateway_event_outbox WHERE strpos(convert_from(body,'UTF8'),$1)>0)
 OR EXISTS(SELECT FROM gateway_keys k WHERE strpos(row_to_json(k)::text,$1)>0)`, token).Scan(&exposed); err != nil || exposed {
		t.Fatal("secret retention", err)
	}
	var n int
	if err := g.db.QueryRow(`SELECT count(*) FROM gateway_event_outbox WHERE event_type='key.leaked'`).Scan(&n); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if keyCall(t, g, "root", "POST", path, strings.ReplaceAll(body, token, "unknown"), 200)["matched"] != false {
		t.Fatal("unknown credential matched")
	}
}
