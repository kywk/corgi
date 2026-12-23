package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestReadAnswers reads populated records. The checked handler compares every
// answer with the contract.
func TestReadAnswers(t *testing.T) {
	f := newMountFixture(t)
	const workspace = "/v1/admin/workspaces/w"
	rules := f.resource("harness", "rules", rulesText)
	node := f.agent(`{"alias":"node","name":"Node","connectionMode":"outbound","role":"worker","capacity":1,"enabled":true,` + mounts(rules) + `}`)
	f.publish("upstreamAgent", node)

	// The next version mounts another resource and waits for its review.
	extra := f.resource("skill", "extra", skillText)
	f.author.call("PUT", mountProject+"/upstream-agents/"+node, `{"expectedRevision":1,`+mounts(rules, extra)+`}`, 200)
	asked := f.author.call("POST", mountProject+"/reviews", `{"targetType":"upstreamAgent","targetId":"`+node+`","revision":2,"action":"publish","reason":"more"}`, 201)
	list := f.reviewer.raw("GET", mountProject+"/reviews")
	var reviews struct {
		Items []struct {
			ReviewID string
			Mounts   []struct{ Proposed, Current []struct{ ResourceID string } }
		}
	}
	if err := json.Unmarshal(list, &reviews); err != nil || len(reviews.Items) != 2 || reviews.Items[0].ReviewID != asked["reviewId"] {
		t.Fatalf("reviews = %s, %v", list, err)
	}
	if m := reviews.Items[0].Mounts; len(m) != 1 || len(m[0].Proposed) != 2 || m[0].Proposed[1].ResourceID != extra || len(m[0].Current) != 1 {
		t.Fatalf("a reviewer sees %s", list)
	}
	f.reviewer.call("POST", mountProject+"/reviews/"+asked["reviewId"].(string)+"/reject", `{"reason":"later"}`, 200)

	f.author.call("POST", mountProject+"/upstream-agents/"+node+"/credentials", `{}`, 201)
	group := f.author.call("POST", mountProject+"/groups", `{"alias":"team","name":"Team","agentIds":["`+node+`"]}`, 201)
	key := f.author.call("POST", workspace+"/api-keys", `{"accessClient":"ac_client","name":"key","owner":"bob","owningTeam":"team","environment":"non_prod","revision":0,"grants":[{"projectId":"`+projectID+`","actions":["read"],"targets":[],"enabled":true,"createSubproject":false}]}`, 201)
	f.author.call("PUT", "/v1/admin/event-subscriptions/hook", `{"url":"https://example.org/hook","eventTypes":["publication.changed"],"workspaceId":"w","projectId":"`+projectID+`","enabled":true}`, 200)
	for path, want := range map[string]string{
		"/v1/admin/session":             `"author"`,
		"/v1/admin/event-subscriptions": "hook",
		workspace + "/access-clients":   "ac_client",
		workspace + "/api-keys":         "owningTeam",
		workspace + "/api-keys/" + key["key"].(map[string]any)["lineageId"].(string): "owningTeam",
		mountProject + "/groups":                                   "Team",
		mountProject + "/groups/" + group["id"].(string):           "Team",
		mountProject + "/agent-resources/" + rules:                 "rules",
		mountProject + "/agent-resources/" + rules + "/usage":      `"serving":true`,
		mountProject + "/upstream-agents/" + node + "/credentials": "expiresAt",
		mountProject + "/upstream-agents/" + node:                  `"slug":"extra"`,
	} {
		if got := string(f.author.raw("GET", path)); !strings.Contains(got, want) {
			t.Errorf("GET %s lacks %s: %s", path, want, got)
		}
	}
}

func TestSubprojectAnswers(t *testing.T) {
	f := newMountFixture(t)
	var child struct{ ID string }
	if err := json.Unmarshal(f.consumer("POST", projectID+"/subprojects", `{"externalProjectId":"ext","name":"Child"}`, 201), &child); err != nil {
		t.Fatal(err)
	}
	path := projectID + "/subprojects"
	if got := string(f.consumer("GET", path+"?limit=1", "", 200)); !strings.Contains(got, child.ID) {
		t.Fatalf("children = %s", got)
	}
	f.consumer("GET", path+"/"+child.ID, "", 200)
	f.consumer("PATCH", path+"/"+child.ID, `{"name":"Renamed","revision":1}`, 200)
	f.consumer("POST", path+"/"+child.ID+"/archive", `{"reason":"done","revision":2}`, 200)
	if got := string(f.consumer("GET", path+"?status=ARCHIVED", "", 200)); !strings.Contains(got, "Renamed") {
		t.Fatalf("archived children = %s", got)
	}
}
