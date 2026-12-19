package workermcp

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

const (
	wantAssignment = "attempt-test"
	wantTool       = "notes.read"
	callArguments  = `{"attempt_id":"attempt-test","call_id":"read-1","tool_id":"notes.read","arguments":{"n":9007199254740993,"note_id":"welcome"}}`
	finishSuccess  = `{"attempt_id":"attempt-test","status":"succeeded","output":"note summary"}`
	finishCancel   = `{"attempt_id":"attempt-test","status":"cancelled"}`
	statusArgs     = `{"attempt_id":"attempt-test"}`
)

func TestStdioOneAttemptAndLostResponses(t *testing.T) {
	f := &fixture{t: t, queued: true, loseClaim: true, loseResult: true, loseFinish: true}
	cfg := testConfig(t, f, false)
	c := newTestSession(t, cfg)
	if names := c.tools(); !reflect.DeepEqual(names, []string{checkInName, claimName, statusName, callToolName, finishName, resourcesLoadedName}) {
		t.Fatalf("tools/list = %v", names)
	}
	c.rpc("tools/call", map[string]string{"name": "not-a-tool"}).wantRPCError(t, -32602)
	c.rpc("tools/call", []int{1}).wantRPCError(t, -32602)
	c.call(claimName, `{}`).wantCode(t, invalidState)
	c.call(checkInName, `{"node_id":"override"}`).wantCode(t, invalidRequest)
	c.call(checkInName, `{}`).wantValue(t, "status", "ready")
	c.call(checkInName, `{}`).wantValue(t, "contract_version", float64(1))
	c.call(claimName, `{}`).wantCode(t, gatewayUnavailable)
	claim := c.call(claimName, `{}`).wantValue(t, "status", "assigned")
	a := claim["assignment"].(map[string]any)
	if len(a) != 11 || a["attempt_id"] != wantAssignment || a["resume_input"] != "resume" || a["input"].(map[string]any)["note_id"] != "welcome" {
		t.Fatalf("assignment = %v", a)
	}
	tools := a["tools"].([]any)
	if len(tools) != 1 || tools[0].(map[string]any)["tool_id"] != wantTool {
		t.Fatalf("unexpected tools %v", tools)
	}
	c.call(claimName, `{}`).wantValue(t, "status", "assigned")
	c.call(statusName, statusArgs).wantValue(t, "status", "running")
	c.call(statusName, `{"attempt_id":"attempt-other"}`).wantCode(t, notFound)
	c.call(statusName, `{"attempt_id":"attempt-test","attempt_id":"attempt-test"}`).wantCode(t, invalidRequest)
	c.call(finishName, `{"attempt_id":"attempt-test","status":"succeeded","output":null}`).wantCode(t, invalidRequest)
	c.call(finishName, `{"attempt_id":"attempt-test","status":"failed","output":"x"}`).wantCode(t, invalidRequest)
	c.call(callToolName, strings.Replace(callArguments, wantTool, "notes.delete", 1)).wantCode(t, policyDenied)
	c.call(callToolName, strings.Replace(callArguments, wantTool, "notes.unbound", 1)).wantCode(t, policyDenied)
	c.call(callToolName, strings.Replace(callArguments, `"call_id":`, `"user_id":"other","call_id":`, 1)).wantCode(t, invalidRequest)
	c.call(callToolName, callArguments).wantValue(t, "output", "read welcome")
	c.call(callToolName, strings.Replace(callArguments, `"n":9007199254740993,"note_id":"welcome"`, `"note_id":"welcome", "n":9007199254740993`, 1)).wantValue(t, "output", "read welcome")
	c.call(callToolName, strings.Replace(callArguments, "welcome", "different", 1)).wantCode(t, idempotencyConflict)
	c.call(finishName, finishSuccess).wantCode(t, resultStoreUnavailable)
	c.call(finishName, strings.Replace(finishSuccess, "note summary", "changed", 1)).wantCode(t, idempotencyConflict)
	c.call(finishName, finishSuccess).wantCode(t, gatewayUnavailable)
	c.call(finishName, finishSuccess).wantValue(t, "status", "succeeded")
	c.call(finishName, finishSuccess).wantValue(t, "status", "succeeded")
	c.call(finishName, finishCancel).wantCode(t, idempotencyConflict)
	c.call(statusName, statusArgs).wantValue(t, "status", "succeeded")
	c.call(claimName, `{}`).wantCode(t, invalidState)

	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.claims) != 2 || f.claims[0] != f.claims[1] || !identifier.MatchString(f.claims[0]) ||
		f.grants != 1 || f.domainCalls != 1 || f.resultCalls != 2 || f.resultWrites != 1 || f.finishCalls != 2 || f.final != "succeeded" {
		t.Fatalf("unexpected requests, claims %v, grants %d, tool calls %d, result calls/writes %d/%d, finishes %d, final %s",
			f.claims, f.grants, f.domainCalls, f.resultCalls, f.resultWrites, f.finishCalls, f.final)
	}
}

func TestPublicationOutputReplay(t *testing.T) {
	f := &fixture{t: t, queued: true, outputRequired: true, loseFinish: true}
	c := newTestSession(t, testConfig(t, f, false))
	c.call(checkInName, `{}`).wantValue(t, "status", "ready")
	claim := c.call(claimName, `{}`).wantValue(t, "status", "assigned")
	if claim["assignment"].(map[string]any)["output_required"] != true {
		t.Fatal("missing output requirement")
	}
	c.call(finishName, finishSuccess).wantCode(t, invalidRequest)
	const success = `{"attempt_id":"attempt-test","status":"succeeded","output":"{\"count\":2}"}`
	c.call(finishName, success).wantCode(t, gatewayUnavailable)
	c.call(finishName, success).wantValue(t, "status", "succeeded")
	f.mu.Lock()
	defer f.mu.Unlock()
	var fields map[string]any
	if json.Unmarshal([]byte(f.finishBody), &fields) != nil || fields["output"] != `{"count":2}` || fields["result_ref"] != nil || f.resultCalls != 0 || f.finishCalls != 2 {
		t.Fatalf("unexpected delivery %s, callback calls %d", f.finishBody, f.resultCalls)
	}
}

func TestEmptyEndsSessionAndWrongIdentityFails(t *testing.T) {
	f := &fixture{t: t, wrongIdentity: true}
	c := newTestSession(t, testConfig(t, f, false))
	c.call(checkInName, `{}`).wantCode(t, invalidState)
	f.change(func() { f.wrongIdentity = false })
	c.call(checkInName, `{}`).wantValue(t, "status", "ready")
	c.call(claimName, `{}`).wantValue(t, "status", "empty")
	f.change(func() { f.queued = true })
	c.call(checkInName, `{}`).wantValue(t, "status", "ready")
	c.call(claimName, `{}`).wantValue(t, "status", "empty")
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.claims) != 1 {
		t.Fatalf("repeat claim polled after empty: %v", f.claims)
	}
}

func TestCancellationAndLateOutput(t *testing.T) {
	f := &fixture{t: t, queued: true}
	c := newTestSession(t, testConfig(t, f, false))
	c.checkInAndClaim()
	f.change(func() { f.cancelReason = "policy_revoked" })
	status := c.call(statusName, statusArgs).wantValue(t, "status", "cancelling")
	if status["reason_code"] != "policy_revoked" || status["expires_at"] == nil {
		t.Fatalf("status omitted safe cancellation information: %v", status)
	}
	c.call(callToolName, callArguments).wantCode(t, staleLease)
	c.call(finishName, finishSuccess).wantCode(t, staleLease)
	c.call(finishName, finishCancel).wantValue(t, "status", "cancelled")
	c.call(finishName, finishCancel).wantValue(t, "status", "cancelled")
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.finishCalls != 1 || f.resultCalls != 0 || f.grants != 0 {
		t.Fatal("late work reached Gateway grants or result storage")
	}
}

func TestExpiryCancelsToolAndKeepsSeatAcrossRestart(t *testing.T) {
	f := &fixture{t: t, queued: true, ttl: 900 * time.Millisecond, freezeExpiry: true, toolStarted: make(chan struct{})}
	cfg := testConfig(t, f, false)
	c := newTestSession(t, cfg)
	c.checkInAndClaim()
	callID := c.send("tools/call", map[string]any{"name": callToolName, "arguments": json.RawMessage(callArguments)})
	select {
	case <-f.toolStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("tool never started")
	}
	f.change(func() { f.offline = true })
	c.receive(callID).wantCode(t, toolOutcomeUnknown)
	status := c.call(statusName, statusArgs).wantValue(t, "status", "cancelling")
	if status["reason_code"] != "lease_expired" {
		t.Fatalf("status = %v", status)
	}
	c.call(finishName, finishSuccess).wantCode(t, staleLease)
	f.change(func() { f.offline = false })
	c.call(finishName, finishCancel).wantCode(t, reclaimPending)
	c.close()
	newTestSession(t, cfg).call(checkInName, `{}`).wantCode(t, reclaimPending)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.finishCalls != 0 || f.resultCalls != 0 || len(f.claims) != 1 || !f.assigned {
		t.Fatal("expired in-flight tool caused premature reclamation or a second claim")
	}
}

func TestResultUnknownCannotDispatchAgain(t *testing.T) {
	f := &fixture{t: t, queued: true, loseTool: true}
	c := newTestSession(t, testConfig(t, f, false))
	c.checkInAndClaim()
	c.call(callToolName, callArguments).wantCode(t, toolOutcomeUnknown)
	c.call(callToolName, callArguments).wantCode(t, toolOutcomeUnknown)
	c.call(callToolName, strings.Replace(callArguments, "read-1", "read-2", 1)).wantCode(t, toolOutcomeUnknown)
	c.call(finishName, finishCancel).wantCode(t, reclaimPending)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.grants != 1 || f.domainCalls != 1 || f.finishCalls != 0 {
		t.Fatal("unknown operation was retried or reclaimed")
	}
}

func TestRestartReplaysOnlyUndeliveredClaimOrRecordedFinish(t *testing.T) {
	t.Run("undelivered claim", func(t *testing.T) {
		f := &fixture{t: t, queued: true, loseClaim: true}
		cfg := testConfig(t, f, false)
		c := newTestSession(t, cfg)
		c.call(checkInName, `{}`).wantValue(t, "status", "ready")
		c.call(claimName, `{}`).wantCode(t, gatewayUnavailable)
		c.close()
		c = newTestSession(t, cfg)
		c.call(checkInName, `{}`).wantValue(t, "status", "ready")
		c.call(statusName, statusArgs).wantCode(t, notFound)
		c.call(claimName, `{}`).wantValue(t, "status", "empty")

		f.mu.Lock()
		defer f.mu.Unlock()
		if len(f.claims) != 3 || f.claims[0] != f.claims[1] || f.claims[1] == f.claims[2] ||
			f.finishCalls != 1 || f.final != "cancelled" || f.activeClaimsWhileDraining != 0 {
			t.Fatal("undelivered claim was rerun or failed to reconcile while draining")
		}
	})
	t.Run("acknowledgement lost", func(t *testing.T) {
		f := &fixture{t: t, queued: true, loseFinish: true}
		cfg := testConfig(t, f, false)
		c := newTestSession(t, cfg)
		c.checkInAndClaim()
		c.call(finishName, finishSuccess).wantCode(t, gatewayUnavailable)
		c.close()
		c = newTestSession(t, cfg)
		c.call(checkInName, `{}`).wantValue(t, "status", "ready")
		c.call(statusName, statusArgs).wantCode(t, notFound)

		f.mu.Lock()
		defer f.mu.Unlock()
		if f.finishCalls != 2 || f.resultCalls != 1 || f.resultWrites != 1 || f.final != "succeeded" {
			t.Fatal("recovery did not replay only the original finish")
		}
	})
	t.Run("assignment exposed", func(t *testing.T) {
		f := &fixture{t: t, queued: true}
		cfg := testConfig(t, f, false)
		c := newTestSession(t, cfg)
		c.checkInAndClaim()
		c.close()
		newTestSession(t, cfg).call(checkInName, `{}`).wantCode(t, reclaimPending)

		f.mu.Lock()
		defer f.mu.Unlock()
		if f.finishCalls != 0 || !f.assigned {
			t.Fatal("disconnect reclaimed work without Agent acknowledgement")
		}
	})
}

func TestDomainMCPConsumesGrantAndUsesBoundName(t *testing.T) {
	f := &fixture{t: t, queued: true}
	c := newTestSession(t, testConfig(t, f, true))
	c.checkInAndClaim()
	result := c.call(callToolName, callArguments).body(t)
	content, _ := result["output"].(map[string]any)
	if !reflect.DeepEqual(content["structuredContent"], map[string]any{"text": "read welcome"}) {
		t.Fatalf("MCP result = %v", result)
	}
	c.call(callToolName, callArguments).wantValue(t, "output", content)
	c.call(finishName, finishSuccess).wantValue(t, "status", "succeeded")
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.grants != 1 || f.consumes != 1 || f.domainCalls != 1 {
		t.Fatal("MCP executed without exactly one grant consumption")
	}
}
