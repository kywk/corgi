package gateway

import (
	"strings"
	"testing"
)

func historyItem(t *testing.T, review crObject, kind string) crObject {
	t.Helper()
	for _, raw := range array(review, "items") {
		if i := raw.(crObject); i["kind"] == kind {
			return i
		}
	}
	t.Fatalf("missing %s", kind)
	return nil
}

func TestCR31SavedReview(t *testing.T) {
	f := newReviewFixture(t, true)
	items, ev := f.prepare()
	f.call("reviewer", f.path+"/decisions", f.batch("activate", items), 200)
	detail := f.call("manager", f.path, nil, 200)
	agent := historyItem(t, detail, "agent")
	if agent["isDefault"] != false || agent["evidenceId"] != ev || agent["evidenceExpiresAt"] == nil {
		t.Fatal(agent)
	}
	trials := array(detail, "trials")
	if len(trials) != 1 {
		t.Fatal(trials)
	}
	trial := trials[0].(crObject)
	if len(array(trial, "results")) != 2 || trial["actorId"] != "manager" {
		t.Fatal(trial)
	}
	if got := f.call("manager", f.path+"/trials/"+regString(trial, "trialId"), nil, 200); crWire(got) != crWire(trial) {
		t.Fatal(got)
	}
	for _, r := range array(trial, "results") {
		v := r.(crObject)
		if v["passed"] != true || v["itemRevision"] != float64(3) || v["policyRevision"] != float64(1) {
			t.Fatal(v)
		}
	}
	path := crAdmin + "/bindings/" + regString(agent, "bindingId") + "/actions"
	for _, action := range []string{"set_default", "clear_default", "disable"} {
		f.call("reviewer", path, crObject{"action": action, "operationId": action, "reason": "private-note", "expectedRevision": 1}, 200)
		detail = f.call("manager", f.path, nil, 200)
		a := historyItem(t, detail, "agent")
		if a["isDefault"] != (action == "set_default") || (a["defaultBinding"] != nil) != (action == "set_default") {
			t.Fatal(a)
		}
	}
	var actions []string
	for _, raw := range array(detail, "history") {
		event := raw.(crObject)
		if event["itemId"] == agent["itemId"] {
			actions = append(actions, regString(event, "action"))
		}
	}
	if strings.Join(actions, ",") != "review,approve,enable,set_default,clear_default,disable" {
		t.Fatal(actions)
	}
	for _, secret := range []string{"private-note", "transcript:", "verified\"", "textHash", "\"content\":", "snapshots", "groups\""} {
		if strings.Contains(crWire(detail), secret) {
			t.Fatalf("leaked %s", secret)
		}
	}
	queue := f.call("reviewer", crAdmin+"/registrations?limit=1", nil, 200)
	if strings.Contains(crWire(queue), "history") || strings.Contains(crWire(queue), "trials") {
		t.Fatal("detail in queue")
	}
}

func TestCR31ReviewDiff(t *testing.T) {
	f := newReviewFixture(t, true)
	items, _ := f.prepare()
	f.call("reviewer", f.path+"/decisions", f.batch("activate", items), 200)
	m := crDeclaration("alpha", []any{crObject{"name": "read", "requiredSkills": []any{"erp.check"}}}, []any{crObject{"kind": "skill", "name": "erp.check", "content": "new-body"}})
	v := pa21Request(t, f.g, f.key, crReg, crWire(m), 201)
	path := crAdmin + "/registrations/" + regString(v, "registrationId")
	detail := f.call("reviewer", path, nil, 200)
	skill := historyItem(t, detail, "skill")
	if skill["previousContent"] != "check" || skill["content"] != "new-body" {
		t.Fatal(skill)
	}
	manager := f.call("manager", path, nil, 200)
	if len(array(manager, "history"))+len(array(manager, "trials")) != 0 || strings.Contains(crWire(manager), "new-body") || historyItem(t, manager, "skill")["previousContent"] != nil {
		t.Fatal("cross-registration history or body")
	}
	trial := array(f.call("reviewer", f.path, nil, 200), "trials")[0].(crObject)
	f.call("manager", path+"/trials/"+regString(trial, "trialId"), nil, 404)
	original := historyItem(t, f.call("reviewer", f.path, nil, 200), "agent")
	f.call("reviewer", crAdmin+"/bindings/"+regString(original, "bindingId")+"/actions", crObject{"operationId": "route", "action": "set_default", "reason": "route", "expectedRevision": 1}, 200)
	f.path = path
	items, _ = f.prepare()
	f.call("reviewer", path+"/decisions", f.batch("activate-next", items), 200)
	next := f.call("manager", path, nil, 200)
	agent := historyItem(t, next, "agent")
	pin, _ := agent["defaultBinding"].(crObject)
	if agent["isDefault"] != false || agent["bindingRevision"] != float64(2) || pin["bindingRevision"] != float64(1) || pin["bindingId"] != original["bindingId"] || strings.Contains(crWire(next), "set_default") {
		t.Fatal("mixed binding revisions")
	}
}

func TestCR31MixedTrialHistory(t *testing.T) {
	f := newReviewFixture(t, true)
	f.prepare()
	detail := f.call("manager", f.path, nil, 200)
	skill := historyItem(t, detail, "skill")
	agent := historyItem(t, detail, "agent")
	// A failed batch has no evidence even when an individual item passed.
	proofs := crObject{
		regString(skill, "itemId"): crObject{"passed": true, "case:member:policy": crObject{"resource": crObject{"runs": crObject{"private-case": "private-receipt"}}}},
		regString(agent, "itemId"): crObject{"passed": false, "case:member:policy": nil, "transcript:member": "private-output"},
	}
	releaseExec(t, f.g.db, `INSERT INTO gateway_registration_trials(workspace_id,project_id,access_client_id,registration_id,id,actor_id,snapshots,case_versions,result,expires_at)
 SELECT workspace_id,project_id,access_client_id,registration_id,'trial_mixed',actor_id,snapshots,case_versions,$1,expires_at
 FROM gateway_registration_trials WHERE registration_id=$2`, reviewJSON(proofs), detail["registrationId"])
	mixed := f.call("manager", f.path+"/trials/trial_mixed", nil, 200)
	if mixed["status"] != "failed" || mixed["evidenceId"] != nil || strings.Contains(crWire(mixed), "private-") || len(array(mixed, "results")) != 2 {
		t.Fatal("invalid mixed trial projection")
	}
	for _, raw := range array(mixed, "results") {
		r := raw.(crObject)
		if r["itemId"] == skill["itemId"] {
			if r["passed"] != true || r["verifiedCases"] != float64(1) {
				t.Fatal(r)
			}
		} else if r["passed"] != false || r["missingSuites"] != float64(1) {
			t.Fatal(r)
		}
	}
	detail = f.call("manager", f.path, nil, 200)
	if len(array(detail, "trials")) != 2 || historyItem(t, detail, "agent")["evidenceId"] != nil || historyItem(t, detail, "skill")["evidenceId"] != nil {
		t.Fatal("reused prior evidence")
	}
}

func TestCR31ReviewContract(t *testing.T) {
	schemas, err := registrationSchemas()
	if err != nil {
		t.Fatal(err)
	}
	ev := crObject{"trialId": "trial_demo", "actorId": "manager", "createdAt": "2026-01-01T00:00:00Z", "status": "failed"}
	if schemas["Evidence"].Validate(ev) == nil {
		t.Fatal("missing results")
	}
	result := crObject{"itemId": "item_a", "candidateId": "res_a", "candidateRevision": 1, "policyRevision": 1, "itemRevision": 2, "passed": false, "verifiedCases": 0, "missingSuites": 1}
	ev["results"] = []any{result}
	if err := schemas["Evidence"].Validate(ev); err != nil {
		t.Fatal(err)
	}
	result["transcript"] = "hidden"
	if schemas["Evidence"].Validate(ev) == nil {
		t.Fatal("accepted transcript")
	}
	review := crObject{"registrationId": "reg_demo", "accessClient": "ac_demo", "items": []any{}}
	event := crObject{"itemId": "item_a", "actorId": "manager", "createdAt": ev["createdAt"], "target": "item", "revision": 1, "action": "review"}
	review["history"] = []any{event}
	if err := schemas["Review"].Validate(review); err != nil {
		t.Fatal(err)
	}
	event["reason"] = "hidden"
	if schemas["Review"].Validate(review) == nil {
		t.Fatal("accepted reason")
	}
}
