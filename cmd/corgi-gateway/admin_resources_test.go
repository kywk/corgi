package main

import "testing"

func TestAdminSkillContract(t *testing.T) {
	call := pageRequest(t, adminPageFixture(t))
	const settings = `"settings":{"slug":"demo","name":"Demo","description":"","contentFormat":"text/plain","textBody":"技能","requiredTools":[]},"changeReasonCode":"edit"`
	path := parentID + "/agent-resources"
	call("GET", path, "", 200)
	r := call("POST", path, `{"kind":"skill","idempotencyKey":"create",`+settings+"}", 201)
	id := r["resource"].(map[string]any)["resourceId"].(string)
	item := path + "/" + id
	call("GET", item+"/draft", "", 200)
	call("PUT", item+"/draft", `{"baseRevision":0,"expectedDraftVersion":1,`+settings+"}", 200)
	pub := `{"expectedDraftVersion":2,"idempotencyKey":"publish"}`
	call("POST", item+"/publish", pub, 200)
	call("POST", item+"/publish", pub, 200)
	v := call("GET", item+"/versions", "", 200)
	if len(v["versions"].([]any)) != 1 {
		t.Fatal(v)
	}
	published := call("GET", item+"/versions/1", "", 200)
	if published["settings"].(map[string]any)["textBody"] != "技能" {
		t.Fatal(published)
	}
	call("GET", item+"/versions/2", "", 404)
	call("POST", item+"/archive", `{"changeReasonCode":"retire","idempotencyKey":"archive"}`, 200)
	call("GET", path, "", 200)
	call("POST", path, `{"kind":"skill","idempotencyKey":"another",`+settings+"}", 201)
	page := call("GET", path+"?limit=1&q=demo", "", 200)
	next := call("GET", path+"?limit=1&q=demo&cursor="+page["nextCursor"].(string), "", 200)
	if next["resources"].([]any)[0].(map[string]any)["resourceId"] != id {
		t.Fatal(next)
	}
	call("GET", item+"/versions?beforeRevision=1", "", 200)
}
