package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/runtime"
)

const textOfferArgs = `{"agent_resource_capabilities":{"manifest_versions":[1],"content_formats":["text/plain"],"max_resolved_text_bytes":131072,"package_hosts":["future-host"]}}`

func TestResourceCheckInWithLegacyClientOrGateway(t *testing.T) {
	for _, oldClient := range []bool{true, false} {
		name, args := "old Gateway", textOfferArgs
		if oldClient {
			name, args = "old MCP client", `{}`
		}
		t.Run(name, func(t *testing.T) {
			f := &fixture{t: t, queued: true}
			if oldClient {
				f.resources = &fixtureResources{}
			}
			c := newTestSession(t, testConfig(t, f, false))
			ready := c.call(checkInName, args).wantValue(t, "status", "ready")
			if len(ready) != 3 {
				t.Fatalf("legacy receipt changed: %v", ready)
			}
			a := c.call(claimName, `{}`).wantValue(t, "status", "assigned")["assignment"].(map[string]any)
			if _, exists := a["agent_resources"]; exists {
				t.Fatal("legacy assignment included a manifest")
			}
			if oldClient && (a["harness"] != "platform legacy" || a["domain_instructions"] != "project legacy" ||
				!reflect.DeepEqual(a["skills"], []any{"notes.format"})) {
				t.Fatalf("legacy instructions changed: %v", a)
			}
			if oldClient {
				c.call(checkInName, textOfferArgs).wantCode(t, invalidState)
			}
			c.call(resourcesLoadedName, loadedArgs(strings.Repeat("0", 64))).wantCode(t, invalidState)
			c.call(finishName, finishSuccess).wantValue(t, "status", "succeeded")
			if oldClient {
				f.mu.Lock()
				defer f.mu.Unlock()
				if f.resources.offers != 0 {
					t.Fatal("legacy check-in enabled resource capabilities")
				}
			}
		})
	}
}

func TestResourceManifestDeliveryAndLoadReceipt(t *testing.T) {
	// Exercise the full decoded budget with an escaped control character and
	// multibyte text in each entry. Both transports carry larger JSON payloads.
	bodies := make([]string, 4)
	for i := range bodies {
		prefix := fmt.Sprintf("規則 %d\n", i)
		bodies[i] = prefix + strings.Repeat("\x01", agentresources.MaxTextBytes-len(prefix))
	}
	m := deliveryManifest(bodies...)
	resources := &fixtureResources{manifest: &m, loseReceipt: true, limit: m.ResolvedTextSizeBytes}
	f := &fixture{t: t, queued: true, resources: resources}
	c := newTestSession(t, testConfig(t, f, false))
	c.call(checkInName, strings.Replace(textOfferArgs, `"package_hosts"`, `"ready_packages"`, 1)).wantCode(t, invalidRequest)
	ready := c.call(checkInName, textOfferArgs).wantValue(t, "agent_resource_capabilities", map[string]any{
		"manifest_versions": []any{float64(1)}, "content_formats": []any{"text/plain"}, "max_resolved_text_bytes": float64(agentresources.MaxResolveBytes),
	})
	a := c.call(claimName, `{}`).wantValue(t, "status", "assigned")["assignment"].(map[string]any)
	if a["harness"] != nil || a["domain_instructions"] != nil || a["lease_version"] != nil ||
		!reflect.DeepEqual(a["skills"], []any{"notes.format"}) {
		t.Error("manifest claim did not preserve the public assignment shape")
	}
	manifest := a["agent_resources"].(map[string]any)
	wire, err := json.Marshal(manifest)
	var received agentresources.Manifest
	if err != nil || json.Unmarshal(wire, &received) != nil || !received.VerifyText() || received.ManifestSHA256 != m.ManifestSHA256 {
		t.Fatal("manifest changed during transport")
	}
	entries := manifest["entries"].([]any)
	for i, v := range entries {
		entry := v.(map[string]any)
		if entry["text_body"] != bodies[i] || entry["trust"] != m.Entries[i].Trust || entry["name"] != "規則" {
			t.Errorf("entry %d was changed during transport", i)
		}
	}
	c.call(checkInName, `{}`).wantCode(t, invalidState)
	c.call(checkInName, strings.Replace(textOfferArgs, "131072", "4096", 1)).wantCode(t, invalidState)
	if got := c.call(checkInName, textOfferArgs).wantValue(t, "status", "ready"); !reflect.DeepEqual(got, ready) {
		t.Fatal("check-in did not replay the negotiated receipt")
	}
	c.call(callToolName, callArguments).wantCode(t, invalidState)
	c.call(finishName, finishSuccess).wantCode(t, invalidState)
	args := loadedArgs(m.ManifestSHA256)
	c.call(resourcesLoadedName, strings.Replace(args, wantAssignment, "another-attempt", 1)).wantCode(t, notFound)
	c.call(resourcesLoadedName, strings.Replace(args, `"event_id":`, `"lease_version":41,"event_id":`, 1)).wantCode(t, invalidRequest)
	c.call(resourcesLoadedName, strings.Replace(args, `"loaded"`, `"failed"`, 1)).wantCode(t, invalidRequest)
	c.call(resourcesLoadedName, loadedArgs(strings.Repeat("0", 64))).wantCode(t, resourceDigestMismatch)
	c.call(resourcesLoadedName, args).wantCode(t, gatewayUnavailable)
	ack := c.call(resourcesLoadedName, args).wantValue(t, "manifest_sha256", m.ManifestSHA256)
	if got := c.call(resourcesLoadedName, args).wantValue(t, "status", "loaded"); !reflect.DeepEqual(got, ack) ||
		ack["attempt_id"] != wantAssignment || ack["event_id"] != "loaded-1" || ack["reported_at"] == nil {
		t.Fatalf("load receipt changed: %v / %v", ack, got)
	}
	c.call(resourcesLoadedName, strings.Replace(args, "loaded-1", "loaded-2", 1)).wantCode(t, invalidState)
	changed := strings.Replace(args, `"status":"loaded"`, `"status":"failed","error_code":"load_failed"`, 1)
	c.call(resourcesLoadedName, changed).wantCode(t, idempotencyConflict)
	c.call(callToolName, callArguments).wantValue(t, "output", "read welcome")
	c.call(finishName, finishSuccess).wantValue(t, "status", "succeeded")
	c.call(resourcesLoadedName, args).wantCode(t, staleLease)
	f.mu.Lock()
	defer f.mu.Unlock()
	if resources.offers != 1 || resources.calls != 5 || f.grants != 1 {
		t.Fatal("negotiation was repeated, an out-of-scope event was forwarded or a grant bypassed loading")
	}
}

func TestRejectedResourceManifestReclaimsOriginalLease(t *testing.T) {
	m := deliveryManifest("verified content")
	m.Entries[0].TextBody = "tampered content"
	resources := &fixtureResources{manifest: &m, loseReceipt: true}
	f := &fixture{t: t, queued: true, resources: resources, loseFinish: true}
	c := newTestSession(t, testConfig(t, f, false))
	c.call(checkInName, textOfferArgs).wantValue(t, "status", "ready")
	c.call(claimName, `{}`).wantCode(t, gatewayUnavailable)
	c.call(claimName, `{}`).wantCode(t, gatewayUnavailable)
	c.call(claimName, `{}`).wantCode(t, resourceDigestMismatch)
	c.call(statusName, statusArgs).wantCode(t, notFound)
	f.mu.Lock()
	defer f.mu.Unlock()
	if resources.receipt == nil || resources.receipt.Status != "failed" || resources.receipt.ErrorCode != "digest_mismatch" ||
		resources.calls != 2 || f.finishCalls != 2 || f.final != "failed" || f.grants != 0 || f.resultCalls != 0 {
		t.Fatal("failed text was used or the rejected assignment was not reported and reclaimed")
	}
}

func TestReportedLoadFailureRequiresFinish(t *testing.T) {
	m := deliveryManifest("verified content")
	f := &fixture{t: t, queued: true, resources: &fixtureResources{manifest: &m, limit: 1024}}
	c := newTestSession(t, testConfig(t, f, false))
	c.call(checkInName, textOfferArgs).wantValue(t, "agent_resource_capabilities", map[string]any{
		"manifest_versions": []any{float64(1)}, "content_formats": []any{"text/plain"}, "max_resolved_text_bytes": float64(1024),
	})
	c.call(claimName, `{}`).wantValue(t, "status", "assigned")
	args := strings.Replace(loadedArgs(m.ManifestSHA256), `"status":"loaded"`, `"status":"failed","error_code":"load_failed"`, 1)
	c.call(resourcesLoadedName, args).wantValue(t, "error_code", "load_failed")
	c.call(statusName, statusArgs).wantValue(t, "status", "running")
	c.call(callToolName, callArguments).wantCode(t, invalidState)
	c.call(finishName, `{"attempt_id":"attempt-test","status":"failed"}`).wantValue(t, "status", "failed")
}

func loadedArgs(sha string) string {
	return fmt.Sprintf(`{"attempt_id":"%s","event_id":"loaded-1","manifest_sha256":"%s","status":"loaded"}`, wantAssignment, sha)
}

func deliveryManifest(bodies ...string) agentresources.Manifest {
	m := agentresources.Manifest{ManifestVersion: 1, ResolverVersion: 1, AgentRevision: 3, AssignmentRevision: 4}
	for i, body := range bodies {
		source, trust := "platform_resource", "platform"
		if i%2 != 0 {
			source, trust = "project_resource", "project"
		}
		m.Entries = append(m.Entries, agentresources.Entry{Kind: "harness", Source: source, Trust: trust,
			Ref: &agentresources.Ref{ResourceID: fmt.Sprintf("resource-%d", i), Revision: 1}, ContentFormat: agentresources.TextFormat,
			TextBody: body, TextSizeBytes: len(body), TextSHA256: agentresources.Digest([]byte(body)), RequiredTools: []string{},
		})
		m.ResolvedTextSizeBytes += len(body)
	}
	m.ManifestSHA256 = m.Hash()
	return m
}

type fixtureResources struct {
	manifest       *agentresources.Manifest
	accepted       *agentresources.Capabilities
	receipt        *agentresources.LoadReceipt
	limit          int
	offers         int
	calls          int
	loseReceipt    bool
	attachmentBody string
	downloads      int
	rejectPackages bool
}

func (f *fixture) assignmentResponse() *http.Response {
	a := f.work()
	if a.AgentResources == nil {
		return response(200, map[string]any{"assignment": f.seated(a)})
	}
	m := deliveredManifest{Manifest: *a.AgentResources}
	for _, entry := range a.AgentResources.Entries {
		m.Entries = append(m.Entries, deliveredEntry{Entry: entry, Name: "規則"})
	}
	type assignmentFields runtime.Assignment
	return response(200, map[string]any{"assignment": f.seated(struct {
		assignmentFields
		AgentResources deliveredManifest `json:"agent_resources"`
	}{assignmentFields(a.Assignment), m})})
}

// seated adds the placement fields the Gateway returns for a claim that named a seat.
func (f *fixture) seated(a any) any {
	if f.seatPool == "" {
		return a
	}
	data, _ := json.Marshal(a)
	var out map[string]any
	_ = json.Unmarshal(data, &out)
	out["worker_pool"], out["worker_slot"] = f.seatPool, f.seatSlot
	return out
}

func (f *fixture) loaded(r *http.Request) (*http.Response, error) {
	data := f.resources
	if data == nil || !f.assigned || f.cancelReason != "" {
		f.t.Error("forwarded load report without an active resource lease")
		return backendError(409, staleLease), nil
	}
	data.calls++
	var request struct {
		Version int64 `json:"lease_version"`
		agentresources.LoadEvent
	}
	f.decode(r, &request)
	if request.Version != 41 || data.manifest == nil || request.ManifestSHA256 != data.manifest.ManifestSHA256 {
		f.t.Error("forwarded load report with a different lease or manifest")
		return backendError(409, resourceDigestMismatch), nil
	}
	if data.receipt != nil {
		if data.receipt.EventID != request.EventID {
			return backendError(409, invalidState), nil
		}
		if data.receipt.LoadEvent != request.LoadEvent {
			return backendError(409, idempotencyConflict), nil
		}
	} else {
		data.receipt = &agentresources.LoadReceipt{AttemptID: wantAssignment, LoadEvent: request.LoadEvent, ReportedAt: time.Now().UTC()}
	}
	if data.loseReceipt {
		data.loseReceipt = false
		return nil, io.ErrUnexpectedEOF
	}
	return response(200, data.receipt), nil
}
