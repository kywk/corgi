package gateway

import (
	"strings"
	"testing"
	"time"
)

const requestsPath = "/v1/admin/workspaces/one/key-requests"

func prodBody() string {
	return strings.Replace(keyIssueBody, `"non_prod"`, `"prod","description":"service"`, 1)
}

func prodIssue(t *testing.T, g *Gateway) map[string]any {
	t.Helper()
	keyCall(t, g, "alice", "POST", keyPath, prodBody(), 403)
	r := keyCall(t, g, "alice", "POST", requestsPath, prodBody(), 201)
	if len(r["grants"].([]any)) != 2 {
		t.Fatal("lost grants")
	}
	path := requestsPath + "/" + r["id"].(string)
	keyCall(t, g, "alice", "POST", path+"/approve", `{"revision":1}`, 403)
	keyCall(t, g, "bob", "POST", path+"/approve", `{"revision":1}`, 200)
	keyCall(t, g, "bob", "POST", path+"/issue", `{"revision":2}`, 404)
	v := keyCall(t, g, "alice", "POST", path+"/issue", `{"revision":2}`, 201)
	if !strings.HasPrefix(v["token"].(string), "corgi_live_") {
		t.Fatal("wrong prod token")
	}
	keyCall(t, g, "alice", "POST", path+"/issue", `{"revision":3}`, 409)
	return v
}

func TestPA12Approval(t *testing.T) {
	g := keyFixture(t)
	v := prodIssue(t, g)
	path := keyPath + "/" + v["key"].(map[string]any)["lineageId"].(string)
	keyCall(t, g, "alice", "PATCH", path, `{"revision":3,"grants":[]}`, 200)
	keyCall(t, g, "alice", "PATCH", path, `{"revision":4,"grants":[`+grantA+`]}`, 403)
}

func TestPA12RequestExpiry(t *testing.T) {
	g := keyFixture(t)
	r := keyCall(t, g, "alice", "POST", requestsPath, prodBody(), 201)
	now := time.Now().AddDate(0, 0, 8)
	g.clock = func() time.Time { return now }
	keyCall(t, g, "bob", "POST", requestsPath+"/"+r["id"].(string)+"/approve", `{"revision":1}`, 409)
	if len(keyCall(t, g, "alice", "GET", requestsPath+"?status=expired", "", 200)["items"].([]any)) != 1 {
		t.Fatal("request not expired")
	}
}

func TestPA12RequestRevalidation(t *testing.T) {
	g := keyFixture(t)
	r := keyCall(t, g, "alice", "POST", requestsPath, prodBody(), 201)
	path := requestsPath + "/" + r["id"].(string)
	keyCall(t, g, "bob", "POST", path+"/approve", `{"revision":1}`, 200)
	if _, err := g.db.Exec("UPDATE gateway_projects SET status='archived' WHERE id=$1", projectA); err != nil {
		t.Fatal(err)
	}
	keyCall(t, g, "alice", "POST", path+"/issue", `{"revision":2}`, 409)
	if len(keyCall(t, g, "alice", "GET", keyPath, "", 200)["items"].([]any)) != 0 {
		t.Fatal("partial production issue")
	}
	r = keyCall(t, g, "alice", "POST", requestsPath, strings.Replace(strings.Replace(prodBody(), grantA+",", "", 1), `"revision":0`, `"revision":2`, 1), 201)
	path = requestsPath + "/" + r["id"].(string)
	keyCall(t, g, "bob", "POST", path+"/reject", `{"revision":3,"reason":"declined"}`, 200)
	keyCall(t, g, "alice", "POST", path+"/issue", `{"revision":4}`, 409)
}
