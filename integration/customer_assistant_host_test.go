package integration

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	assistant "github.com/whippet/corgi/examples/customer-assistant"
	"github.com/whippet/corgi/internal/gateway"
	"github.com/whippet/corgi/runtime"
)

const customerAnswer = `{"scope":"in","reply_text":"前往首頁的文件匣查看保單文件。","links":[{"feature_id":"policy-documents","params_from":"none"}],"cards":[],"handoff":"none"}`

// Like harness.publishTargets, but the approved schema and capabilities must
// match each assignment. The notes fixture does not support continuation.
func publishCustomerTargets(t *testing.T, h harness, p project, support, report string) int64 {
	t.Helper()
	root := projectPath(p.workspace, p.id)
	ids := []string{support}
	if report != "" {
		ids = append(ids, report)
	}
	pins := object{}
	var aliases []object
	for _, id := range ids {
		a := readJSON[gateway.WorkspaceAgentAssignment](t, h.admin.want(t, 200, "GET", root+"/agents/"+id, nil))
		input := object{"type": "object", "properties": object{"text": object{"type": "string"}, "feature_candidates": object{"const": []string{"policy-documents"}}}, "required": []string{"text", "feature_candidates"}, "additionalProperties": false}
		var output any = assistant.AnswerSchema()
		if id == report {
			input = object{"type": "object", "oneOf": []object{
				{"properties": object{"text": object{"type": "string"}}, "required": []string{"text"}, "additionalProperties": false},
				{"properties": object{"approved": object{"const": true}}, "required": []string{"approved"}, "additionalProperties": false},
			}}
			output = object{"type": "object", "properties": object{"report": object{"type": "string"}}, "required": []string{"report"}, "additionalProperties": false}
		}
		contract := object{"contract_id": id, "version": 1, "input_schema": input, "output_schema": output,
			"semantics": object{"capability": a.Agent.Capability}, "capabilities": object{"streaming": false, "multi_turn": true, "input_required": true, "cancel": true},
			"side_effects": "none", "idempotency": "required", "timeout_seconds": 30, "retention": object{"mode": "timed", "seconds": 600}}
		pins[id] = object{"contract": contract, "company_revision": a.Agent.Revision, "assignment_revision": a.Revision}
		aliases = append(aliases, object{"target": object{"type": "agent", "id": id}, "alias": p.alias(id), "tool_name": p.alias(id), "contract": contract})
	}
	base := root + "/publication/drafts"
	draft := readJSON[struct {
		ID      string `json:"draft_id"`
		Version int64  `json:"draft_version"`
	}](t, h.admin.want(t, 201, "POST", base, object{
		"base_revision": 0, "change_reason_code": "customer_demo", "settings": object{"direct_agent_ids": ids, "groups": object{}, "agents": pins, "aliases": aliases},
	}))
	path := base + "/" + draft.ID
	input := object{"expected_draft_version": draft.Version}
	h.admin.want(t, 200, "POST", path+"/preflight", input)
	reviewer := h.admin
	reviewer.actor = "fixture-reviewer"
	reviewer.want(t, 200, "POST", path+"/approve", input)
	return readJSON[struct{ Revision int64 }](t, h.admin.want(t, 200, "POST", path+"/publish", input)).Revision
}

func finishCustomerAttempt(t *testing.T, node api, nodeID string, work runtime.Assignment, output string) {
	t.Helper()
	body := object{"lease_version": work.LeaseVersion, "reclaimed": true, "status": "waiting_input"}
	if output != "" {
		body["status"] = "succeeded"
		body["output"] = output
	}
	node.want(t, 200, "POST", "/v1/nodes/"+nodeID+"/attempts/"+work.AttemptID+"/finish", body)
}

const customerIssuer = "https://idp.example"

func customerTokens(t *testing.T, cfg *gateway.Config) map[string]string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	encode := base64.RawURLEncoding.EncodeToString
	cfg.OAuth = &gateway.OAuthConfig{Issuer: customerIssuer, Audience: "gateway", JWKS: json.RawMessage(`{"keys":[{"kid":"test","kty":"RSA","e":"AQAB","n":"` + encode(key.N.Bytes()) + `"}]}`)}
	tokens := map[string]string{}
	for _, user := range []string{"alice", "bob"} {
		now := time.Now()
		claims, err := json.Marshal(object{"iss": customerIssuer, "aud": "gateway", "sub": user, "client_id": "product", "grant_type": "authorization_code", "jti": user,
			"iat": now.Unix() - 1, "exp": now.Add(5 * time.Minute).Unix(), "scope": "discover invoke read resume cancel"})
		if err != nil {
			t.Fatal(err)
		}
		input := encode([]byte(`{"kid":"test","typ":"at+jwt","alg":"RS256"}`)) + "." + encode(claims)
		hash := sha256.Sum256([]byte(input))
		sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, hash[:])
		if err != nil {
			t.Fatal(err)
		}
		tokens[user] = input + "." + encode(sig)
	}
	return tokens
}

// Lose one accepted HTTP response without changing the request or Gateway.
type customerResponseLoss struct {
	http.RoundTripper
	endpoint string
}

func (l *customerResponseLoss) RoundTrip(r *http.Request) (*http.Response, error) {
	res, err := l.RoundTripper.RoundTrip(r)
	if err == nil && res.StatusCode == 200 && r.URL.String() == l.endpoint {
		l.endpoint = ""
		res.Body.Close()
		return nil, io.ErrUnexpectedEOF
	}
	return res, err
}

func TestCustomerAssistantAT28(t *testing.T) {
	const support, report, nodeID = "support", "report", "product-worker"
	cfg := governanceTestConfig(t)
	// This manually driven worker does not send background heartbeats.
	cfg.HeartbeatInterval, cfg.LeaseTTL = time.Minute, 3*time.Minute
	tokens := customerTokens(t, &cfg)
	h, p := workerHarness(t, cfg, "", workspace, "product", "default", []string{modelID}, nil, "gateway", nodeID)
	h.configureGatewayModel(t, workspace)
	for _, id := range []string{support, report} {
		h.createAgent(t, id, "gateway", gatewayProviderID, modelID, nil, nil)
		h.assignAgent(t, p, id)
	}
	revision := publishCustomerTargets(t, h, p, support, report)
	service := h.applicant(t, "product", p)
	p.consumer = h.serviceKey(service.Token)
	h.assignDefault(t, p, support)
	h.assignDefault(t, p, report)
	p.requireAgentTarget(t, revision, support)
	p.requireAgentTarget(t, revision, report)
	h.admin.want(t, 200, "PUT", projectPath(workspace, p.id)+"/consumers/product", object{"accessClient": service.Key.AccessClient, "issuer": customerIssuer, "client_id": "product", "enabled": true,
		"actions": []string{"discover", "invoke", "read", "resume", "cancel"}, "targets": []string{p.alias(support), p.alias(report)}})
	node := registerGatewayFixtureNode(t, h, p, nodeID)
	for _, mode := range []string{"service", "delegated"} {
		t.Run(mode, func(t *testing.T) {
			config := assistant.Config{Directory: t.TempDir(), Tenant: mode, SupportURL: p.consumer.base + p.httpPath(support), ReportURL: p.consumer.base + p.httpPath(report),
				Passwords: map[string]string{"alice": "first", "bob": "second"}, Transport: p.consumer.client.Transport}
			config.Transport = &customerResponseLoss{config.Transport, config.ReportURL + "/message:send"}
			if mode == "service" {
				config.ServiceKey = p.consumer.token
			} else {
				config.Delegated = tokens
			}
			startHost := func() http.Handler {
				handler, err := assistant.New(config)
				if err != nil {
					t.Fatal(err)
				}
				return handler
			}
			host := startHost()
			request := func(user, path, body string, status int) object {
				t.Helper()
				method := "POST"
				if body == "" {
					method = "GET"
				}
				r := httptest.NewRequest(method, "/conversations/"+path, strings.NewReader(body))
				if user != "" {
					r.SetBasicAuth(user, config.Passwords[user])
				}
				w := httptest.NewRecorder()
				host.ServeHTTP(w, r)
				expect(t, path, w.Code, status)
				for _, secret := range []string{p.consumer.token, tokens["alice"], tokens["bob"], "taskId", "contextId", "/agents/"} {
					if strings.Contains(w.Body.String(), secret) {
						t.Fatal("product leaked Gateway data")
					}
				}
				if status != 200 {
					return nil
				}
				return readJSON[object](t, response{body: w.Body.Bytes()})
			}
			claim := func(step, agent string) runtime.Assignment {
				t.Helper()
				work := readJSON[struct{ Assignment runtime.Assignment }](t, node.want(t, 200, "POST", "/v1/nodes/"+nodeID+"/claim", object{"request_id": mode + "-" + step})).Assignment
				expect(t, "claimed target", work.AgentID, agent)
				if manifest := work.PolicyResources; manifest != nil {
					node.want(t, 200, "POST", "/v1/nodes/"+nodeID+"/attempts/"+work.AttemptID+"/agent-resources/loaded", object{
						"lease_version": work.LeaseVersion, "event_id": "loaded-" + step, "status": "loaded", "manifest_sha256": manifest.ManifestSHA256, "policy_snapshot_digest": manifest.PolicySnapshotDigest})
				}
				return work
			}
			const question = `{"text":"請問文件在哪裡？"}`
			request("", "chat/support", question, 401)
			request("alice", "chat/support", question, 200)
			chat := claim("chat", support)
			finishCustomerAttempt(t, node, nodeID, chat, "")
			request("bob", "other/support", question, 200)
			request("bob", "chat", "", 404)
			request("bob", "chat/supplement", question, 404)
			request("bob", "chat/cancel", "{}", 404)
			if mode == "delegated" {
				other := h.serviceKey(tokens["bob"])
				taskPath := p.httpPath(support) + "/tasks/" + chat.TaskID
				other.want(t, 404, "GET", taskPath, nil)
				other.want(t, 404, "POST", taskPath+":cancel", object{})
			}
			expect(t, "cancel", request("bob", "other/cancel", "{}", 200)["state"], "TASK_STATE_CANCELED")
			expect(t, "waiting", request("alice", "chat", "", 200)["state"], "TASK_STATE_INPUT_REQUIRED")
			request("alice", "chat/supplement", `{"text":"轉真人"}`, 200)
			resumed := claim("chat-next", support)
			expect(t, "original support task", resumed.TaskID, chat.TaskID)
			expect(t, "new input", readJSON[object](t, response{body: resumed.ResumeInput})["text"], "轉真人")
			finishCustomerAttempt(t, node, nodeID, resumed, customerAssistantHandoff)
			expect(t, "handoff", request("alice", "chat", "", 200)["handoff"], "chatweb")

			const job = `{"text":"整理合成報告"}`
			request("alice", "job/report", job, 502)
			host = startHost()
			request("alice", "job/report", job, 200)
			first := claim("job", report)
			host = startHost()
			expect(t, "reconnect", request("alice", "job", "", 200)["state"], "TASK_STATE_WORKING")
			request("alice", "job/report", job, 200)
			request("alice", "job/report", question, 409)
			request("alice", "job/approve", "{}", 409)
			finishCustomerAttempt(t, node, nodeID, first, "")
			request("bob", "job/approve", "{}", 404)
			request("alice", "job/supplement", question, 409)
			request("alice", "job/approve", "{}", 200)
			next := claim("job-next", report)
			expect(t, "same report", next.TaskID, first.TaskID)
			expect(t, "approval", readJSON[object](t, response{body: next.ResumeInput})["approved"], true)
			finishCustomerAttempt(t, node, nodeID, next, `{"report":"合成報告完成"}`)
			host = startHost()
			request("bob", "job", "", 404)
			result := request("alice", "job", "", 200)
			expect(t, "authorized report", result["report"], "合成報告完成")
			expect(t, "retained decision", result["approved"], true)
			owner := p.consumer
			if mode == "delegated" {
				owner = h.serviceKey(tokens["alice"])
			}
			jobs := readJSON[struct{ Tasks []a2aTask }](t, owner.want(t, 200, "GET", p.httpPath(report)+"/tasks", nil))
			expect(t, "one job after retry and reconnect", len(jobs.Tasks), 1)
			expect(t, "original report ID", jobs.Tasks[0].ID, first.TaskID)
		})
	}
}
