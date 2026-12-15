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

func TestCR11RequestedClient(t *testing.T) {
	g := keyFixture(t)
	path, _ := issuePA12(t, g)
	id := keyCall(t, g, "alice", "GET", path, "", 200)["accessClient"].(string)
	body := strings.Replace(prodBody(), `"revision":0`, `"revision":1,"accessClient":"`+id+`"`, 1)
	keyCall(t, g, "alice", "POST", requestsPath, strings.Replace(body, "invoke", "cancel", 1), 403)
	req := keyCall(t, g, "alice", "POST", requestsPath, body, 201)
	request := requestsPath + "/" + req["id"].(string)
	approved := keyCall(t, g, "bob", "POST", request+"/approve", `{"revision":2}`, 200)
	if req["accessClient"] != id || approved["accessClient"] != id {
		t.Fatal("request lost Client")
	}
	releaseExec(t, g.db, `UPDATE gateway_access_client_projects SET targets='{}' WHERE project_id=$1`, projectA)
	keyCall(t, g, "alice", "POST", request+"/issue", `{"revision":3}`, 403)
	releaseExec(t, g.db, `UPDATE gateway_access_client_projects SET targets='{x}' WHERE project_id=$1`, projectA)
	issued := keyCall(t, g, "alice", "POST", request+"/issue", `{"revision":3}`, 201)
	if issued["key"].(map[string]any)["accessClient"] != id {
		t.Fatal("issued with wrong Client")
	}
}

func TestCR11Replacement(t *testing.T) {
	g := keyFixture(t)
	path, _ := issuePA12(t, g)
	old := keyCall(t, g, "alice", "GET", path, "", 200)
	body := strings.Replace(prodBody(), `"revision":0`, `"revision":1,"replacesLineageId":"`+old["lineageId"].(string)+`"`, 1)
	keyCall(t, g, "alice", "POST", requestsPath, strings.Replace(body, `"name"`, `"accessClient":"ac_other","name"`, 1), 409)
	req := keyCall(t, g, "alice", "POST", requestsPath, body, 201)
	if req["accessClient"] != old["accessClient"] {
		t.Fatal("replacement changed Client")
	}
	request := requestsPath + "/" + req["id"].(string)
	keyCall(t, g, "bob", "POST", request+"/approve", `{"revision":2}`, 200)
	next := keyCall(t, g, "alice", "POST", request+"/issue", `{"revision":3}`, 201)["key"].(map[string]any)
	if next["accessClient"] != old["accessClient"] || next["lineageId"] == old["lineageId"] {
		t.Fatal("invalid promotion")
	}
}
