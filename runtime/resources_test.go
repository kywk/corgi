package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/agentchat"
	"github.com/whippet/corgi/internal/agentresources"
)

func TestManagerNegotiatesAndLoadsResourceManifest(t *testing.T) {
	for _, tt := range []struct {
		name, code string
		change     func(*agentresources.Manifest)
	}{
		{name: "valid"},
		{name: "signed size", code: "digest_mismatch", change: func(m *agentresources.Manifest) { m.ResolvedTextSizeBytes++ }},
		{name: "digest", code: "digest_mismatch", change: func(m *agentresources.Manifest) {
			m.Entries[0].TextBody = strings.Replace(m.Entries[0].TextBody, "平", "專", 1)
		}},
		{name: "package", code: "package_not_ready", change: func(m *agentresources.Manifest) {
			m.Entries[1].Kind = "skill"
			m.Entries[1].Source = "project_resource"
			m.Entries[1].Ref = &agentresources.Ref{ResourceID: "resource-1", Revision: 1}
			m.Entries[1].Package = &agentresources.Package{HostType: "future-host", SHA256: agentresources.Digest([]byte("package"))}
			m.ManifestSHA256 = m.Hash()
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			checkRuntimeResourceDelivery(t, tt.code, tt.change)
		})
	}
}

func checkRuntimeResourceDelivery(t *testing.T, failure string, change func(*agentresources.Manifest)) {
	t.Helper()
	const platform, project = "平台規則", "使用專案詞彙"
	m := agentresources.Manifest{ManifestVersion: 1, ResolverVersion: 1, AgentRevision: 5, AssignmentRevision: 2}
	for i, body := range []string{platform, project} {
		source, trust := "catalog_harness", "platform"
		if i != 0 {
			source, trust = "assignment_domain_instructions", "project"
		}
		m.Entries = append(m.Entries, agentresources.Entry{Kind: "harness", Source: source, Trust: trust,
			ContentFormat: agentresources.TextFormat, TextBody: body, TextSizeBytes: len(body), TextSHA256: agentresources.Digest([]byte(body)),
			RequiredTools: []string{},
		})
		m.ResolvedTextSizeBytes += len(body)
	}
	m.ManifestSHA256 = m.Hash()
	if change != nil {
		change(&m)
	}
	a := Assignment{Lease: Lease{AttemptID: "attempt-1", LeaseVersion: 9}, TaskID: "task-1", ProjectID: "project-1",
		ModelID: "test-model", ModelRequests: 1, Harness: platform, DomainInstructions: project, Skills: []string{"notes.format"},
		Input: json.RawMessage(`{"note":"test"}`), Background: "project background", AgentResources: &m,
	}
	loadStatus, finishStatus := "loaded", Succeeded
	if failure != "" {
		loadStatus, finishStatus = "failed", Failed
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var mu sync.Mutex
	var accepted *agentresources.Capabilities
	var live, issued, loadAcknowledged bool
	var loadEvent agentresources.LoadEvent
	var loads, requests int
	finished := make(chan struct{}, 1)
	node := testNode(t, func(req *http.Request) (*http.Response, error) {
		mu.Lock()
		defer mu.Unlock()
		if req.Header.Get("Authorization") != "Bearer node-test-token" {
			t.Error("request lost the original node credential")
		}
		switch path := strings.TrimPrefix(req.URL.Path, "/v1/nodes/node-1"); path {
		case "/register", "/heartbeat":
			var report struct {
				Resources *agentresources.Capabilities `json:"agent_resource_capabilities"`
			}
			if json.NewDecoder(req.Body).Decode(&report) != nil {
				t.Error("invalid node readiness request")
			}
			if path == "/register" && report.Resources != nil {
				t.Error("registered with capabilities before seeing the header")
			}
			if report.Resources != nil {
				if !reflect.DeepEqual(report.Resources, textResourceCapabilities()) {
					t.Error("wrong text capability advertised")
				}
				accepted = report.Resources
			}
			h := heartbeat{Agent: nodeHeartbeatAgent{AgentResourceCapabilities: accepted}, HeartbeatIntervalSeconds: 1}
			if live {
				h.Assignments = []leaseStatus{{Lease: a.Lease, ExpiresAt: a.ExpiresAt}}
			}
			res, err := respond(200, h)
			res.Header = http.Header{}
			res.Header.Set(agentresources.ProtocolHeader, "1")
			return res, err
		case "/claim":
			if accepted == nil || issued {
				return respond(204, nil)
			}
			issued, live = true, true
			a.ExpiresAt = time.Now().Add(10 * time.Second)
			return respond(200, map[string]Assignment{"assignment": a})
		case "/attempts/attempt-1/agent-resources/loaded":
			var event struct {
				LeaseVersion int64 `json:"lease_version"`
				agentresources.LoadEvent
			}
			if json.NewDecoder(req.Body).Decode(&event) != nil || event.LeaseVersion != a.LeaseVersion ||
				!identifier.MatchString(event.EventID) || event.ManifestSHA256 != m.ManifestSHA256 ||
				event.Status != loadStatus || event.ErrorCode != failure || !live {
				t.Errorf("invalid resource load report: %+v", event)
			}
			loads++
			if loads == 1 {
				loadEvent = event.LoadEvent
				return nil, io.ErrUnexpectedEOF
			}
			if loadEvent != event.LoadEvent {
				t.Error("receipt retry changed the load event")
			}
			loadAcknowledged = true
			return respond(200, agentresources.LoadReceipt{AttemptID: a.AttemptID, LoadEvent: loadEvent, ReportedAt: time.Now()})
		case "/attempts/attempt-1/model":
			requests++
			if !loadAcknowledged || failure != "" {
				t.Error("model started without a successful load receipt")
			}
			var body struct {
				Request chatRequest `json:"request"`
			}
			if json.NewDecoder(req.Body).Decode(&body) != nil {
				t.Error("invalid model request")
			}
			checkResourcePrompt(t, body.Request, platform, project)
			return respond(200, json.RawMessage(`{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"done"}}]}`))
		case "/attempts/attempt-1/finish":
			var finish struct {
				LeaseVersion int64  `json:"lease_version"`
				Status       Status `json:"status"`
				Reclaimed    bool   `json:"reclaimed"`
			}
			if json.NewDecoder(req.Body).Decode(&finish) != nil || !loadAcknowledged || finish.LeaseVersion != a.LeaseVersion ||
				finish.Status != finishStatus || !finish.Reclaimed {
				t.Errorf("invalid resource attempt completion: %+v", finish)
			}
			live = false
			finished <- struct{}{}
			return respond(200, nil)
		default:
			return nil, fmt.Errorf("unexpected endpoint %s", path)
		}
	})
	worker, err := NewChatWorker(node, nil, nil, func(context.Context, Assignment, string) (string, error) { return "result/1", nil })
	if err != nil {
		t.Fatal(err)
	}
	manager, err := NewManager(node, worker, ManagerConfig{Capacity: 1, PollInterval: 10 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- manager.Run(ctx) }()
	awaitSignal(t, finished, "resource attempt did not finish")
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if loads != 2 || failure == "" && requests != 1 || failure != "" && requests != 0 {
		t.Fatalf("load reports %d, model calls %d", loads, requests)
	}
}

func checkResourcePrompt(t *testing.T, request chatRequest, platform, project string) {
	t.Helper()
	var system, user strings.Builder
	var input agentchat.Input
	for _, message := range request.Messages {
		if message.Content == nil {
			continue
		}
		switch message.Role {
		case "system":
			system.WriteString(*message.Content)
		case "user":
			user.WriteString(*message.Content)
			var task agentchat.Input
			if json.Unmarshal([]byte(*message.Content), &task) == nil && task.Input != nil {
				input = task
			}
		}
	}
	if strings.Count(system.String(), platform) != 1 || strings.Count(user.String(), project) != 1 ||
		strings.Contains(system.String(), project) || strings.Contains(user.String(), platform) ||
		!reflect.DeepEqual(input.Skills, []string{"notes.format"}) || input.Background != "project background" {
		t.Error("model prompt duplicated resource text or lost a trust level, legacy Skill ID or background")
	}
}
