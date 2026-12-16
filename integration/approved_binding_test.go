package integration

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// Registration permission is opt-in. Keep unassigned and cross-client
// fixtures on the ordinary key path.
func (h harness) applicant(t *testing.T, name string, p project, others ...project) consumerEventKey {
	t.Helper()
	body := h.admin.keyBody(t, name, p, others...)
	for _, grant := range body["grants"].([]object) {
		grant["actions"] = append(grant["actions"].([]string), "requestAgent")
	}
	return readJSON[consumerEventKey](t, h.admin.want(t, 201, "POST", workspaceKeys(p.workspace), body))
}

func (h harness) assignedService(t *testing.T, p project, target string, tools ...string) api {
	t.Helper()
	p.consumer = h.serviceKey(h.applicant(t, "integration-fixture", p).Token)
	h.assignDefault(t, p, target, tools...)
	return p.consumer
}

// Drive the management API, including the second reviewer for tool access.
// A fresh release never inherits a default from a test helper automatically.
func (h harness) assignDefault(t *testing.T, p project, target string, tools ...string) {
	t.Helper()
	digest := func(v object) string {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("sha256:%x", sha256.Sum256(b))
	}
	kind, id, ok := strings.Cut(target, ":")
	if !ok {
		kind, id = "agent", target
	}
	alias := p.alias(id)
	agent := object{"name": alias, "required": true}
	if len(tools) > 0 {
		agent["requiredTools"] = tools
	}
	payload := object{"manifestVersion": "1.0", "project": p.id, "agents": []object{agent}, "resources": []object{}}
	payload["manifestHash"] = digest(payload)
	agent["requirementHash"] = digest(agent)
	reg := readJSON[struct {
		RegistrationID string
		Items          []struct {
			ItemID   string
			Revision int64
		}
	}](t, p.consumer.want(t, 201, "POST", "/v1/projects/"+p.id+"/registrations", payload))
	if len(reg.Items) != 1 {
		t.Fatal("missing fixture requirement")
	}
	login, closeReview := reviewDirectory(t, h.cfg, p.workspace)
	defer closeReview()
	admin := login("reviewer")
	project := projectPath(p.workspace, p.id)
	path := project + "/registrations/" + reg.RegistrationID
	batch := func(op string, s object) object { return object{"operationId": op, "items": []object{s}} }
	item := reg.Items[0]
	admin.want(t, 200, "POST", path+"/decisions", batch("review", object{"itemId": item.ItemID, "expectedRevision": item.Revision, "action": "review", "reason": "inspect requirement"}))
	s := object{"itemId": item.ItemID, "expectedRevision": item.Revision + 1}
	plan := readJSON[struct {
		PolicyRevision int64
		Candidates     []struct {
			CandidateID       string
			CandidateRevision int64
			Missing           []string
		}
	}](t, admin.want(t, 200, "POST", path+"/preview", object{"items": []object{s}}))
	for _, c := range plan.Candidates {
		if c.CandidateID == kind+":"+id && len(c.Missing) == 0 {
			s["candidateId"] = c.CandidateID
			s["candidateRevision"] = c.CandidateRevision
			break
		}
	}
	if s["candidateId"] == nil {
		t.Fatalf("no compatible publication %s: %+v", target, plan)
	}
	trial := batch("test", s)
	trial["policyRevision"] = plan.PolicyRevision
	ev := readJSON[struct{ EvidenceID string }](t, admin.want(t, 202, "POST", path+"/test", trial))
	if ev.EvidenceID == "" {
		t.Fatal("missing composition evidence")
	}
	s["expectedRevision"] = item.Revision + 2
	s["evidenceId"] = ev.EvidenceID
	s["dispatchPolicy"] = "allow-queue" // These scenarios submit before the worker registers.
	s["action"] = "approve_and_enable"
	s["reason"] = "verified test publication"
	type receipt struct {
		Items []struct {
			BindingID, Suggestion     string
			BindingRevision, Revision int64
		}
	}
	approve := func(actor api, op string) receipt {
		return readJSON[receipt](t, actor.want(t, 200, "POST", path+"/decisions", batch(op, s)))
	}
	result := approve(admin, "approve")
	if len(result.Items) == 1 && result.Items[0].Suggestion == "second_review_required" {
		s["expectedRevision"] = result.Items[0].Revision
		result = approve(login("second"), "confirm")
	}
	if len(result.Items) != 1 || result.Items[0].BindingID == "" {
		t.Fatalf("activation failed: %+v", result)
	}
	pin := result.Items[0]
	admin.want(t, 200, "POST", project+"/bindings/"+pin.BindingID+"/actions", object{"operationId": "default", "expectedRevision": pin.BindingRevision, "action": "set_default", "reason": "standard protocol fixture"})
}
