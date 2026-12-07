package contracts

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// node-sessions-v1 契約的 fixture 與文件檢查。契約見 node-sessions-v1.md。

var (
	sessionIdentifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)

	nodeWakeReasons     = []string{"heartbeat", "timeout", "work", "lease", "policy", "replaced"}
	providerWakeReasons = []string{"heartbeat", "timeout", "call", "policy", "replaced"}
	callTerminals       = []string{"succeeded", "failed", "unknown", "not_sent"}
	callTransitions     = map[string][]string{
		"queued":   {"offered", "not_sent"},
		"offered":  {"accepted", "queued"},
		"accepted": {"succeeded", "failed", "unknown", "not_sent"},
	}
	// 契約的錯誤碼表：error.code 與 HTTP 狀態、WebSocket 關閉碼。
	sessionErrorStatus = map[string]int{
		"session_superseded":        409,
		"session_expired":           409,
		"manager_revision_conflict": 409,
		"capacity_exhausted":        409,
		"idempotency_conflict":      409,
		"invalid_state":             409,
		"version_conflict":          409,
		"model_request_pending":     409,
		"invalid_request":           400,
		"unauthenticated":           401,
		"not_found":                 404,
		"model_provider_failed":     502,
	}
)

func loadSessionFixture(t *testing.T, name string, dest any) {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("fixtures", "node-sessions", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dest); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

func checkSessionTime(t *testing.T, label, value string) time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil || !strings.HasSuffix(value, "Z") {
		t.Errorf("%s: %q is not a UTC RFC 3339 time", label, value)
	}
	return parsed
}

func checkSessionID(t *testing.T, label, value string) {
	t.Helper()
	if !sessionIdentifier.MatchString(value) {
		t.Errorf("%s: %q is not a v1 identifier", label, value)
	}
}

func checkErrorCase(t *testing.T, label string, status int, code string) {
	t.Helper()
	want, ok := sessionErrorStatus[code]
	if !ok {
		t.Errorf("%s: unknown error code %q", label, code)
		return
	}
	if want != status {
		t.Errorf("%s: code %q uses HTTP %d, want %d", label, code, status, want)
	}
}

type sessionOpened struct {
	SessionID  string `json:"session_id"`
	Epoch      int    `json:"epoch"`
	Transports struct {
		WebSocket string `json:"websocket"`
		LongPoll  string `json:"long_poll"`
	} `json:"transports"`
	HeartbeatIntervalSeconds int `json:"heartbeat_interval_seconds"`
	LeaseTTLSeconds          int `json:"lease_ttl_seconds"`
	PollWaitMaxSeconds       int `json:"poll_wait_max_seconds"`
	ModelCallTimeoutSeconds  int `json:"model_call_timeout_seconds"`
}

func (s sessionOpened) check(t *testing.T, label, prefix string) {
	t.Helper()
	checkSessionID(t, label+".session_id", s.SessionID)
	if s.Epoch < 1 {
		t.Errorf("%s: epoch must be positive", label)
	}
	base := prefix + "/sessions/" + s.SessionID
	if s.Transports.WebSocket != base+"/stream" || s.Transports.LongPoll != base+"/poll" {
		t.Errorf("%s: transports %+v do not match %s", label, s.Transports, base)
	}
	if s.HeartbeatIntervalSeconds < 1 || s.LeaseTTLSeconds <= s.HeartbeatIntervalSeconds {
		t.Errorf("%s: invalid heartbeat/lease timing", label)
	}
	if s.PollWaitMaxSeconds > s.LeaseTTLSeconds/2-5 || s.PollWaitMaxSeconds < 1 {
		t.Errorf("%s: poll_wait_max_seconds %d violates lease_ttl/2-5", label, s.PollWaitMaxSeconds)
	}
	if s.ModelCallTimeoutSeconds < 10 || s.ModelCallTimeoutSeconds > 3600 {
		t.Errorf("%s: model_call_timeout_seconds out of range", label)
	}
}

func TestNodeSessionsEndpointsAreDocumented(t *testing.T) {
	var fixture struct {
		Contract  string `json:"contract"`
		Endpoints []struct {
			Route       string `json:"route"`
			OperationID string `json:"operation_id"`
			Owner       string `json:"owner"`
		} `json:"endpoints"`
		ReservedMigrations []struct {
			Number string `json:"number"`
			Owner  string `json:"owner"`
		} `json:"reserved_migrations"`
	}
	loadSessionFixture(t, "endpoints", &fixture)

	data, err := os.ReadFile("openapi-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths   map[string]map[string]json.RawMessage `json:"paths"`
		Planned map[string]map[string]json.RawMessage `json:"x-corgi-planned-paths"`
	}
	if err := json.Unmarshal(data, &spec); err != nil {
		t.Fatal(err)
	}
	operationID := func(item map[string]json.RawMessage, method string) (string, bool) {
		raw, ok := item[strings.ToLower(method)]
		if !ok || strings.EqualFold(method, "parameters") {
			return "", false
		}
		var op struct {
			ID string `json:"operationId"`
		}
		if err := json.Unmarshal(raw, &op); err != nil {
			t.Fatal(err)
		}
		return op.ID, true
	}

	routes := registeredV1Routes(t)
	seen := make(map[string]bool)
	for _, endpoint := range fixture.Endpoints {
		method, path, _ := strings.Cut(endpoint.Route, " ")
		if seen[endpoint.Route] {
			t.Errorf("duplicate endpoint %s", endpoint.Route)
		}
		seen[endpoint.Route] = true
		live, liveOK := operationID(spec.Paths[path], method)
		planned, plannedOK := operationID(spec.Planned[path], method)
		switch {
		case liveOK && plannedOK:
			t.Errorf("%s is in both paths and x-corgi-planned-paths", endpoint.Route)
		case !liveOK && !plannedOK:
			t.Errorf("%s is not described in OpenAPI", endpoint.Route)
		case liveOK:
			if _, registered := routes[endpoint.Route]; !registered {
				t.Errorf("%s is in paths but not registered", endpoint.Route)
			}
			if live != endpoint.OperationID {
				t.Errorf("%s operationId %q, want %q", endpoint.Route, live, endpoint.OperationID)
			}
		case plannedOK:
			if _, registered := routes[endpoint.Route]; registered {
				t.Errorf("%s is registered; move it from x-corgi-planned-paths to paths", endpoint.Route)
			}
			if planned != endpoint.OperationID {
				t.Errorf("%s planned operationId %q, want %q", endpoint.Route, planned, endpoint.OperationID)
			}
		}
	}
	// 規劃中的路徑不得多於契約列出的端點，也不得與既有 operationId 衝突。
	existing := make(map[string]bool)
	for _, item := range spec.Paths {
		for method := range item {
			if id, ok := operationID(item, method); ok {
				existing[id] = true
			}
		}
	}
	for path, item := range spec.Planned {
		for method := range item {
			if method == "parameters" {
				continue
			}
			route := strings.ToUpper(method) + " " + path
			if !seen[route] {
				t.Errorf("x-corgi-planned-paths has %s not listed in endpoints.json", route)
			}
			if id, _ := operationID(item, method); existing[id] {
				t.Errorf("planned operationId %q collides with an existing operation", id)
			}
		}
	}

	contract := readText(t, "node-sessions-v1.md")
	for _, migration := range fixture.ReservedMigrations {
		if !strings.Contains(contract, "`"+migration.Number+".sql` | "+migration.Owner) {
			t.Errorf("contract does not reserve %s.sql for %s", migration.Number, migration.Owner)
		}
	}
	if len(fixture.ReservedMigrations) != 3 {
		t.Errorf("reserved migrations = %d, want 035, 036, 037", len(fixture.ReservedMigrations))
	}
}

func readText(t *testing.T, path string) string {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestNodeSessionsFreezeMarkersAndDependency(t *testing.T) {
	interfaces := readText(t, "../docs/requirements/outbound-sessions/interfaces.md")
	for _, want := range []string{"已凍結", "contracts/node-sessions-v1.md", "變更流程"} {
		if !strings.Contains(interfaces, want) {
			t.Errorf("interfaces.md is missing %q", want)
		}
	}
	contract := readText(t, "node-sessions-v1.md")
	for _, want := range []string{"已凍結", "github.com/coder/websocket", "v1.8.13", "ISC", "### 變更流程", "x-corgi-planned-paths"} {
		if !strings.Contains(contract, want) {
			t.Errorf("node-sessions-v1.md is missing %q", want)
		}
	}
	if !strings.Contains(readText(t, "../go.mod"), "github.com/coder/websocket v1.8.13") {
		t.Error("go.mod does not pin github.com/coder/websocket v1.8.13")
	}
}

func TestNodeSessionsFixturesAreSafe(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("fixtures", "node-sessions", "*.json"))
	if err != nil || len(files) != 7 {
		t.Fatalf("expected 7 fixtures, got %d (%v)", len(files), err)
	}
	for _, file := range files {
		body, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var top struct {
			Contract string `json:"contract"`
		}
		if err := json.Unmarshal(body, &top); err != nil || top.Contract != "node-sessions-v1" {
			t.Errorf("%s: contract field = %q (%v)", file, top.Contract, err)
		}
		lower := strings.ToLower(string(body))
		if regexp.MustCompile(`\bsk-[a-z0-9]`).MatchString(lower) {
			t.Errorf("%s contains an API-key-like string", file)
		}
		for _, forbidden := range []string{"authorization", "bearer ", "password"} {
			if strings.Contains(lower, forbidden) {
				t.Errorf("%s contains %q", file, forbidden)
			}
		}
	}
}

func TestNodeSessionsOpen(t *testing.T) {
	type openCase struct {
		Route    string          `json:"route"`
		NodeID   string          `json:"node_id"`
		Provider string          `json:"provider_id"`
		Request  json.RawMessage `json:"request"`
		Status   int             `json:"status"`
		Response sessionOpened   `json:"response"`
	}
	var fixture struct {
		Contract string   `json:"contract"`
		Node     openCase `json:"node_open"`
		Provider openCase `json:"provider_open"`
		Close    struct {
			Route  string `json:"route"`
			Status int    `json:"status"`
		} `json:"close"`
		Errors []struct {
			Name              string          `json:"name"`
			Request           json.RawMessage `json:"request"`
			Status            int             `json:"status"`
			Code              *string         `json:"code"`
			RetryAfterSeconds int             `json:"retry_after_seconds"`
		} `json:"open_errors"`
	}
	loadSessionFixture(t, "session-open", &fixture)

	var nodeRequest struct {
		ProtocolVersion    int    `json:"protocol_version"`
		ClientName         string `json:"client_name"`
		ClientVersion      string `json:"client_version"`
		TransportFallbacks int    `json:"transport_fallbacks"`
	}
	strictDecode(t, "node request", fixture.Node.Request, &nodeRequest)
	if nodeRequest.ProtocolVersion != 1 || nodeRequest.ClientName == "" || nodeRequest.ClientVersion == "" {
		t.Errorf("invalid node open request %+v", nodeRequest)
	}
	checkSessionID(t, "node_id", fixture.Node.NodeID)
	if fixture.Node.Route != "POST /v1/nodes/"+fixture.Node.NodeID+"/sessions" || fixture.Node.Status != 200 {
		t.Errorf("unexpected node open route/status %s %d", fixture.Node.Route, fixture.Node.Status)
	}
	fixture.Node.Response.check(t, "node_open", "/v1/nodes/"+fixture.Node.NodeID)

	type providerRequest struct {
		ProtocolVersion    int      `json:"protocol_version"`
		ClientName         string   `json:"client_name"`
		ClientVersion      string   `json:"client_version"`
		TransportFallbacks int      `json:"transport_fallbacks"`
		ManagerID          string   `json:"manager_id"`
		Revision           int      `json:"revision"`
		Models             []string `json:"models"`
		MaxWorkers         int      `json:"max_workers"`
		BusyWorkers        int      `json:"busy_workers"`
	}
	var request providerRequest
	strictDecode(t, "provider request", fixture.Provider.Request, &request)
	if request.ManagerID != fixture.Provider.Provider || request.Revision < 1 || len(request.Models) == 0 ||
		request.MaxWorkers < 1 || request.BusyWorkers < 0 || request.BusyWorkers > request.MaxWorkers {
		t.Errorf("invalid provider open request %+v", request)
	}
	if fixture.Provider.Route != "POST /v1/model-providers/"+fixture.Provider.Provider+"/sessions" {
		t.Errorf("unexpected provider open route %s", fixture.Provider.Route)
	}
	fixture.Provider.Response.check(t, "provider_open", "/v1/model-providers/"+fixture.Provider.Provider)
	if fixture.Close.Status != 204 || !strings.HasPrefix(fixture.Close.Route, "DELETE /v1/nodes/") {
		t.Errorf("unexpected close case %+v", fixture.Close)
	}

	names := make(map[string]bool)
	for _, c := range fixture.Errors {
		names[c.Name] = true
		if c.Code == nil {
			if c.Status != 503 || c.RetryAfterSeconds != 5 {
				t.Errorf("%s: codeless error must be 503 with Retry-After 5", c.Name)
			}
			continue
		}
		checkErrorCase(t, c.Name, c.Status, *c.Code)
		if c.Request != nil {
			var probe providerRequest
			strictDecode(t, c.Name, c.Request, &probe)
		}
	}
	for _, want := range []string{"node_not_registered", "provider_not_outbound", "provider_revision_older", "provider_same_revision_different_models", "other_identity_token", "invalid_token", "capacity_protection"} {
		if !names[want] {
			t.Errorf("open_errors is missing %s", want)
		}
	}
}

func strictDecode(t *testing.T, label string, raw json.RawMessage, dest any) {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dest); err != nil {
		t.Errorf("%s: %v", label, err)
	}
}

type sessionInfo struct {
	SessionID  string `json:"session_id"`
	Epoch      int    `json:"epoch"`
	Transport  string `json:"transport"`
	WakeReason string `json:"wake_reason"`
}

type workerPoolStatus struct {
	PoolID   string `json:"pool_id"`
	Model    string `json:"model"`
	Capacity int    `json:"capacity"`
	Busy     int    `json:"busy"`
}

type nodeAgent struct {
	NodeID         string             `json:"node_id"`
	Name           string             `json:"name"`
	Kind           string             `json:"kind"`
	Mode           string             `json:"mode"`
	PoolID         string             `json:"pool_id"`
	Capabilities   []string           `json:"capabilities"`
	ReadyModelIDs  []string           `json:"ready_model_ids"`
	Status         string             `json:"status"`
	AvailableSlots int                `json:"available_slots"`
	LastHeartbeat  string             `json:"last_heartbeat_at"`
	ModelRoute     string             `json:"model_route"`
	WorkerPools    []workerPoolStatus `json:"worker_pools"`
}

type sessionAssignment struct {
	TaskID          string          `json:"task_id"`
	AttemptID       string          `json:"attempt_id"`
	LeaseVersion    int             `json:"lease_version"`
	ExpiresAt       string          `json:"expires_at"`
	CancelRequested bool            `json:"cancel_requested"`
	ReasonCode      string          `json:"reason_code"`
	ProjectID       string          `json:"project_id"`
	WorkspaceID     string          `json:"workspace_id"`
	UserID          string          `json:"user_id"`
	Capability      string          `json:"capability"`
	Input           json.RawMessage `json:"input"`
	Background      *string         `json:"background"`
	Tools           json.RawMessage `json:"tools"`
	PolicyVersion   int             `json:"policy_version"`
	ModelRoute      string          `json:"model_route"`
	WorkerPool      string          `json:"worker_pool"`
	WorkerSlot      *int            `json:"worker_slot"`
	WorkerModel     string          `json:"worker_model"`
}

func (a sessionAssignment) check(t *testing.T, label string) {
	t.Helper()
	checkSessionID(t, label+".task_id", a.TaskID)
	checkSessionID(t, label+".attempt_id", a.AttemptID)
	checkSessionTime(t, label+".expires_at", a.ExpiresAt)
	if a.LeaseVersion < 1 {
		t.Errorf("%s: lease_version must be positive", label)
	}
	if a.CancelRequested {
		if a.ReasonCode == "" || a.ProjectID != "" || a.Input != nil {
			t.Errorf("%s: cancelling assignment must use the compact form", label)
		}
		return
	}
	if a.ProjectID == "" || a.WorkspaceID == "" || a.Capability == "" || a.WorkerPool == "" || a.WorkerSlot == nil {
		t.Errorf("%s: work assignment misses required fields", label)
	}
}

type nodeState struct {
	Agent                    nodeAgent           `json:"agent"`
	Assignments              []sessionAssignment `json:"assignments"`
	HeartbeatIntervalSeconds int                 `json:"heartbeat_interval_seconds"`
	LeaseTTLSeconds          int                 `json:"lease_ttl_seconds"`
	WorkAvailable            bool                `json:"work_available"`
	Session                  sessionInfo         `json:"session"`
}

type providerState struct {
	AvailableUntil string `json:"available_until"`
	Offers         []struct {
		CallID   string `json:"call_id"`
		Deadline string `json:"deadline"`
	} `json:"offers"`
	Session sessionInfo `json:"session"`
}

func TestNodeSessionsTransportsAndWakeReasons(t *testing.T) {
	type frame struct {
		Direction string          `json:"direction"`
		Role      string          `json:"role"`
		Message   json.RawMessage `json:"message"`
	}
	var fixture struct {
		Contract  string `json:"contract"`
		WebSocket struct {
			Upgrade struct {
				Route       string `json:"route"`
				Subprotocol string `json:"subprotocol"`
				Status      int    `json:"status"`
			} `json:"upgrade"`
			Frames                  []frame `json:"frames"`
			PingIntervalSeconds     int     `json:"ping_interval_seconds"`
			ClientIdleTimeoutSecond int     `json:"client_idle_timeout_seconds"`
			WriteTimeoutSeconds     int     `json:"write_timeout_seconds"`
			MaxMessageBytes         int     `json:"max_message_bytes"`
		} `json:"websocket"`
		LongPoll struct {
			Route           string          `json:"route"`
			Request         json.RawMessage `json:"request"`
			Status          int             `json:"status"`
			Response        nodeState       `json:"response"`
			ProviderRequest json.RawMessage `json:"provider_request"`
		} `json:"long_poll"`
		WaitCases []struct {
			WaitSeconds     int `json:"wait_seconds"`
			PollWaitMax     int `json:"poll_wait_max_seconds"`
			LeaseTTL        int `json:"lease_ttl_seconds"`
			EffectiveSecond int `json:"effective_seconds"`
		} `json:"wait_cases"`
		InvalidWait []int `json:"invalid_wait_seconds"`
		States      []struct {
			Role       string          `json:"role"`
			WakeReason string          `json:"wake_reason"`
			Transport  string          `json:"transport"`
			Note       string          `json:"note"`
			Ack        *int            `json:"ack"`
			State      json.RawMessage `json:"state"`
		} `json:"states"`
		Fallback []struct {
			Event    string `json:"event"`
			Status   int    `json:"status"`
			Count    int    `json:"count"`
			Within   int    `json:"within_seconds"`
			Interval int    `json:"interval_seconds"`
			Action   string `json:"action"`
		} `json:"fallback"`
		SessionUnchanged bool `json:"session_unchanged_on_switch"`
	}
	loadSessionFixture(t, "transports", &fixture)

	ws := fixture.WebSocket
	if ws.Upgrade.Status != 101 || ws.Upgrade.Subprotocol != "corgi.session.v1" ||
		ws.PingIntervalSeconds != 20 || ws.ClientIdleTimeoutSecond != 45 || ws.WriteTimeoutSeconds != 10 || ws.MaxMessageBytes != 1<<20 {
		t.Errorf("unexpected WebSocket parameters %+v", ws)
	}
	for i, f := range ws.Frames {
		var head struct {
			Type string `json:"type"`
			Ack  *int   `json:"ack"`
			Seq  int    `json:"seq"`
		}
		if err := json.Unmarshal(f.Message, &head); err != nil {
			t.Fatal(err)
		}
		switch f.Direction {
		case "client_to_gateway":
			if head.Type != "heartbeat" || head.Seq < 1 {
				t.Errorf("frame %d: heartbeat needs type and positive seq", i)
			}
		case "gateway_to_client":
			if head.Type != "state" {
				t.Errorf("frame %d: gateway message type %q", i, head.Type)
			}
		default:
			t.Errorf("frame %d: unknown direction %q", i, f.Direction)
		}
	}
	// 心跳 seq 與 state ack 成對。
	for i := 0; i+1 < len(ws.Frames); i += 2 {
		var hb struct {
			Seq int `json:"seq"`
		}
		var state struct {
			Ack *int `json:"ack"`
		}
		_ = json.Unmarshal(ws.Frames[i].Message, &hb)
		_ = json.Unmarshal(ws.Frames[i+1].Message, &state)
		if state.Ack == nil || *state.Ack != hb.Seq {
			t.Errorf("frames %d/%d: ack does not match seq %d", i, i+1, hb.Seq)
		}
	}

	var poll struct {
		WaitSeconds int `json:"wait_seconds"`
	}
	if err := json.Unmarshal(fixture.LongPoll.Request, &poll); err != nil || poll.WaitSeconds < 1 || poll.WaitSeconds > 60 {
		t.Errorf("long poll request wait_seconds = %d (%v)", poll.WaitSeconds, err)
	}
	if err := json.Unmarshal(fixture.LongPoll.ProviderRequest, &poll); err != nil || poll.WaitSeconds < 1 || poll.WaitSeconds > 60 {
		t.Errorf("provider long poll request wait_seconds = %d (%v)", poll.WaitSeconds, err)
	}
	if fixture.LongPoll.Status != 200 || fixture.LongPoll.Response.Session.WakeReason != "timeout" {
		t.Error("long poll example must be a 200 timeout response")
	}
	for _, c := range fixture.WaitCases {
		want := min(c.WaitSeconds, c.PollWaitMax, c.LeaseTTL/2-5)
		if c.EffectiveSecond != want {
			t.Errorf("wait case %+v: effective = %d, want %d", c, c.EffectiveSecond, want)
		}
	}
	if !slices.Equal(fixture.InvalidWait, []int{0, 61}) {
		t.Errorf("invalid_wait_seconds = %v", fixture.InvalidWait)
	}

	covered := make(map[string]bool)
	for _, entry := range fixture.States {
		label := fmt.Sprintf("%s/%s/%s", entry.Role, entry.WakeReason, entry.Transport)
		covered[entry.Role+"/"+entry.WakeReason] = true
		if entry.Transport == "long_poll" && entry.Ack != nil {
			t.Errorf("%s: long poll state must not carry ack", label)
		}
		var session sessionInfo
		switch entry.Role {
		case "node":
			var state nodeState
			strictDecode(t, label, entry.State, &state)
			session = state.Session
			if !slices.Contains(nodeWakeReasons, entry.WakeReason) {
				t.Errorf("%s: not a node wake reason", label)
			}
			checkSessionTime(t, label+".last_heartbeat_at", state.Agent.LastHeartbeat)
			for _, pool := range state.Agent.WorkerPools {
				if pool.Busy < 0 || pool.Busy > pool.Capacity {
					t.Errorf("%s: pool %s busy %d exceeds capacity %d", label, pool.PoolID, pool.Busy, pool.Capacity)
				}
			}
			cancelling := false
			for i, a := range state.Assignments {
				a.check(t, fmt.Sprintf("%s.assignments[%d]", label, i))
				cancelling = cancelling || a.CancelRequested
			}
			switch entry.WakeReason {
			case "work":
				if !state.WorkAvailable {
					t.Errorf("%s: work wake needs work_available", label)
				}
			case "lease":
				if !cancelling {
					t.Errorf("%s: lease wake needs a cancel_requested assignment", label)
				}
			case "policy":
				if state.Agent.Status != "draining" {
					t.Errorf("%s: policy example should show draining", label)
				}
			}
			if state.LeaseTTLSeconds <= state.HeartbeatIntervalSeconds {
				t.Errorf("%s: lease ttl must exceed heartbeat interval", label)
			}
		case "model_provider":
			var state providerState
			strictDecode(t, label, entry.State, &state)
			session = state.Session
			if !slices.Contains(providerWakeReasons, entry.WakeReason) {
				t.Errorf("%s: not a provider wake reason", label)
			}
			checkSessionTime(t, label+".available_until", state.AvailableUntil)
			for _, offer := range state.Offers {
				checkSessionID(t, label+".call_id", offer.CallID)
				checkSessionTime(t, label+".deadline", offer.Deadline)
			}
			if (entry.WakeReason == "call") != (len(state.Offers) > 0) {
				t.Errorf("%s: offers must be present exactly for call wakes", label)
			}
		default:
			t.Errorf("%s: unknown role", label)
		}
		if session.WakeReason != entry.WakeReason || session.Transport != entry.Transport {
			t.Errorf("%s: session %+v disagrees with entry", label, session)
		}
		checkSessionID(t, label+".session_id", session.SessionID)
	}
	for _, reason := range nodeWakeReasons {
		if !covered["node/"+reason] {
			t.Errorf("no node state fixture for wake_reason %s", reason)
		}
	}
	for _, reason := range providerWakeReasons {
		if !covered["model_provider/"+reason] {
			t.Errorf("no provider state fixture for wake_reason %s", reason)
		}
	}

	actions := make(map[string]string)
	for _, f := range fixture.Fallback {
		key := f.Event
		if f.Status != 0 {
			key = fmt.Sprintf("%s:%d", f.Event, f.Status)
		}
		actions[key] = f.Action
	}
	for key, want := range map[string]string{
		"upgrade_response:403": "use_long_poll", "upgrade_response:426": "use_long_poll", "upgrade_response:502": "use_long_poll",
		"upgrade_response:401": "stop", "upgrade_response:409": "follow_error_code",
		"ws_drops_without_state": "use_long_poll", "long_poll_retry_ws": "retry_websocket",
	} {
		if actions[key] != want {
			t.Errorf("fallback %s = %q, want %q", key, actions[key], want)
		}
	}
	if !fixture.SessionUnchanged {
		t.Error("transport switch must keep session_id, epoch and leases")
	}
}

func TestNodeSessionsSupersededAndExpired(t *testing.T) {
	type closeInfo struct {
		CloseCode int    `json:"close_code"`
		Reason    string `json:"reason"`
	}
	type httpErr struct {
		Status int `json:"status"`
		Body   struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		} `json:"body"`
	}
	var fixture struct {
		Contract   string `json:"contract"`
		Superseded struct {
			WebSocket     closeInfo         `json:"websocket"`
			LongPoll      httpErr           `json:"long_poll"`
			LaterRequests httpErr           `json:"later_requests"`
			ClientAction  string            `json:"client_action"`
			Reopen        bool              `json:"reopen"`
			Scenario      []json.RawMessage `json:"scenario"`
		} `json:"superseded"`
		Expired struct {
			WebSocket    closeInfo         `json:"websocket"`
			LongPoll     httpErr           `json:"long_poll"`
			ClientAction string            `json:"client_action"`
			Reopen       bool              `json:"reopen"`
			Scenario     []json.RawMessage `json:"scenario"`
			GoneStatus   int               `json:"closed_gone_status"`
			GoneAfter    int               `json:"closed_gone_after_seconds"`
		} `json:"expired"`
		Replaced struct {
			WebSocket    closeInfo `json:"websocket"`
			ClientAction string    `json:"client_action"`
			WakeReason   string    `json:"old_long_poll_wake_reason"`
		} `json:"transport_replaced"`
		Unauthenticated struct {
			WebSocket    closeInfo `json:"websocket"`
			HTTP         httpErr   `json:"http"`
			ClientAction string    `json:"client_action"`
		} `json:"unauthenticated"`
		Invalid struct {
			WebSocket    closeInfo `json:"websocket"`
			ClientAction string    `json:"client_action"`
		} `json:"invalid_message"`
		Capacity struct {
			HTTP struct {
				Status     int `json:"status"`
				RetryAfter int `json:"retry_after_seconds"`
			} `json:"http"`
			WebSocket    closeInfo `json:"websocket"`
			ClientAction string    `json:"client_action"`
		} `json:"capacity"`
		Shutdown struct {
			WebSocket    closeInfo `json:"websocket"`
			ClientAction string    `json:"client_action"`
		} `json:"gateway_shutdown"`
		Backoff struct {
			Initial int    `json:"initial_seconds"`
			Max     int    `json:"max_seconds"`
			Jitter  string `json:"jitter"`
			Retry   []int  `json:"retry_after_overrides"`
		} `json:"reconnect_backoff"`
	}
	loadSessionFixture(t, "session-end", &fixture)

	s := fixture.Superseded
	if s.WebSocket.CloseCode != 4009 || s.WebSocket.Reason != "session_superseded" ||
		s.LongPoll.Body.Error.Code != "session_superseded" || s.LaterRequests.Body.Error.Code != "session_superseded" ||
		s.ClientAction != "stop_and_exit" || s.Reopen {
		t.Errorf("unexpected session_superseded fixture %+v", s)
	}
	checkErrorCase(t, "superseded.long_poll", s.LongPoll.Status, s.LongPoll.Body.Error.Code)
	checkErrorCase(t, "superseded.later", s.LaterRequests.Status, s.LaterRequests.Body.Error.Code)
	epochs := []int{}
	for _, raw := range s.Scenario {
		var step struct {
			Step  string `json:"step"`
			Epoch int    `json:"epoch"`
		}
		_ = json.Unmarshal(raw, &step)
		if step.Epoch != 0 {
			epochs = append(epochs, step.Epoch)
		}
	}
	if len(epochs) != 2 || epochs[1] <= epochs[0] {
		t.Errorf("superseded scenario epochs must increase, got %v", epochs)
	}

	e := fixture.Expired
	if e.WebSocket.CloseCode != 4010 || e.WebSocket.Reason != "session_expired" || e.LongPoll.Body.Error.Code != "session_expired" ||
		e.ClientAction != "reopen_and_reconcile_leases" || !e.Reopen || e.GoneStatus != 404 || e.GoneAfter != 600 {
		t.Errorf("unexpected session_expired fixture %+v", e)
	}
	checkErrorCase(t, "expired.long_poll", e.LongPoll.Status, e.LongPoll.Body.Error.Code)
	if len(e.Scenario) != 4 {
		t.Errorf("expired scenario has %d steps, want 4", len(e.Scenario))
	}

	if fixture.Replaced.WebSocket.CloseCode != 4011 || fixture.Replaced.WebSocket.Reason != "transport_replaced" ||
		fixture.Replaced.WakeReason != "replaced" || fixture.Replaced.ClientAction != "close_without_reconnect" {
		t.Errorf("unexpected transport_replaced fixture %+v", fixture.Replaced)
	}
	if fixture.Unauthenticated.WebSocket.CloseCode != 4001 || fixture.Unauthenticated.HTTP.Body.Error.Code != "unauthenticated" ||
		fixture.Unauthenticated.ClientAction != "stop_and_report" {
		t.Errorf("unexpected unauthenticated fixture %+v", fixture.Unauthenticated)
	}
	checkErrorCase(t, "unauthenticated", fixture.Unauthenticated.HTTP.Status, "unauthenticated")
	if fixture.Invalid.WebSocket.CloseCode != 4400 || fixture.Invalid.WebSocket.Reason != "invalid_request" {
		t.Errorf("unexpected invalid_message fixture %+v", fixture.Invalid)
	}
	if fixture.Capacity.HTTP.Status != 503 || fixture.Capacity.HTTP.RetryAfter != 5 || fixture.Capacity.WebSocket.CloseCode != 1013 ||
		fixture.Shutdown.WebSocket.CloseCode != 1001 {
		t.Errorf("unexpected capacity or shutdown fixture")
	}
	// 關閉碼不得重複使用於不同語意。
	codes := map[int]string{}
	for reason, code := range map[string]int{
		"session_superseded": fixture.Superseded.WebSocket.CloseCode, "session_expired": fixture.Expired.WebSocket.CloseCode,
		"transport_replaced": fixture.Replaced.WebSocket.CloseCode, "unauthenticated": fixture.Unauthenticated.WebSocket.CloseCode,
		"invalid_request": fixture.Invalid.WebSocket.CloseCode,
	} {
		if code < 4000 || code > 4999 {
			t.Errorf("%s uses close code %d outside the application range", reason, code)
		}
		if other, dup := codes[code]; dup {
			t.Errorf("close code %d used by both %s and %s", code, other, reason)
		}
		codes[code] = reason
	}
	b := fixture.Backoff
	if b.Initial != 1 || b.Max != 30 || b.Jitter != "full" || !slices.Equal(b.Retry, []int{429, 503}) {
		t.Errorf("unexpected backoff %+v", b)
	}
}

type workerPool struct {
	PoolID   string `json:"pool_id"`
	HostType string `json:"host_type"`
	Model    string `json:"model"`
	Capacity int    `json:"capacity"`
}

// validatePools 是契約「群組宣告」規則的參考實作。
func validatePools(nodeCapacity int, pools []workerPool) error {
	if len(pools) > 16 {
		return fmt.Errorf("more than 16 pools")
	}
	seen := map[string]bool{}
	total := 0
	for _, pool := range pools {
		if !sessionIdentifier.MatchString(pool.PoolID) || seen[pool.PoolID] {
			return fmt.Errorf("invalid or duplicate pool_id %q", pool.PoolID)
		}
		seen[pool.PoolID] = true
		if pool.Capacity < 1 || pool.Capacity > 64 {
			return fmt.Errorf("pool %s capacity %d out of range", pool.PoolID, pool.Capacity)
		}
		total += pool.Capacity
	}
	if total > nodeCapacity {
		return fmt.Errorf("pool capacity %d exceeds node capacity %d", total, nodeCapacity)
	}
	return nil
}

func TestNodeSessionsManagerPools(t *testing.T) {
	type adminCase struct {
		Name    string          `json:"name"`
		Request json.RawMessage `json:"request"`
		Status  int             `json:"status"`
		Code    string          `json:"code"`
	}
	var fixture struct {
		Contract  string `json:"contract"`
		AdminNode struct {
			Route   string          `json:"route"`
			Request json.RawMessage `json:"request"`
			Status  int             `json:"status"`
			Invalid []adminCase     `json:"invalid"`
		} `json:"admin_node"`
		CompanyAgent struct {
			ExternalModels []string `json:"external_models"`
			EmptyMeans     string   `json:"empty_means"`
		} `json:"company_agent"`
		NodeCapacity int `json:"node_capacity"`
		Register     struct {
			Route   string `json:"route"`
			Request struct {
				Kind         string       `json:"kind"`
				ModelRoute   string       `json:"model_route"`
				Capabilities []string     `json:"capabilities"`
				WorkerPools  []workerPool `json:"worker_pools"`
			} `json:"request"`
			Status int `json:"status"`
		} `json:"register"`
		HeartbeatPools struct {
			Before   []workerPool `json:"before"`
			After    []workerPool `json:"after"`
			Running  bool         `json:"running_attempts_continue"`
			NewClaim bool         `json:"new_claims_follow_new_capacity"`
		} `json:"heartbeat_pools"`
		PoolErrors []struct {
			Name         string       `json:"name"`
			NodeCapacity int          `json:"node_capacity"`
			WorkerPools  []workerPool `json:"worker_pools"`
			Status       int          `json:"status"`
			Code         string       `json:"code"`
		} `json:"pool_errors"`
		WorkerMode struct {
			NodeCapacity int          `json:"node_capacity"`
			WorkerPools  []workerPool `json:"worker_pools"`
		} `json:"worker_mode"`
		Claim struct {
			Route string `json:"route"`
			Cases []struct {
				Name    string `json:"name"`
				Request struct {
					RequestID  string `json:"request_id"`
					WorkerPool string `json:"worker_pool"`
					WorkerSlot *int   `json:"worker_slot"`
				} `json:"request"`
				Status   int    `json:"status"`
				Code     string `json:"code"`
				Response *struct {
					Assignment sessionAssignment `json:"assignment"`
				} `json:"response"`
			} `json:"cases"`
			Replay struct {
				Request struct {
					RequestID  string `json:"request_id"`
					WorkerPool string `json:"worker_pool"`
					WorkerSlot int    `json:"worker_slot"`
				} `json:"request"`
				Returns string `json:"returns"`
			} `json:"replay"`
		} `json:"claim"`
		Placement []struct {
			Name  string       `json:"name"`
			Pools []workerPool `json:"pools"`
			Tasks []struct {
				TaskID         string   `json:"task_id"`
				ExternalModels []string `json:"external_models"`
			} `json:"tasks"`
			Expected struct {
				Running int            `json:"running"`
				Queued  int            `json:"queued"`
				ByPool  map[string]int `json:"by_pool"`
			} `json:"expected"`
		} `json:"placement"`
		AttemptTrace struct {
			AttemptID   string `json:"attempt_id"`
			NodeID      string `json:"node_id"`
			WorkerPool  string `json:"worker_pool"`
			WorkerSlot  int    `json:"worker_slot"`
			WorkerModel string `json:"worker_model"`
		} `json:"attempt_trace"`
	}
	loadSessionFixture(t, "manager-pools", &fixture)

	var admin struct {
		ID           string   `json:"id"`
		Name         string   `json:"name"`
		Kind         string   `json:"kind"`
		Mode         string   `json:"mode"`
		ModelRoute   string   `json:"model_route"`
		PoolID       string   `json:"pool_id"`
		Capacity     int      `json:"capacity"`
		ProjectIDs   []string `json:"project_ids"`
		WorkspaceIDs []string `json:"workspace_ids"`
	}
	strictDecode(t, "admin node", fixture.AdminNode.Request, &admin)
	if admin.Kind != "manager" || admin.Mode != "self_managed" || admin.ModelRoute != "external" ||
		admin.Capacity != fixture.NodeCapacity || len(admin.ProjectIDs) != 1 || len(admin.WorkspaceIDs) == 0 || fixture.AdminNode.Status != 201 {
		t.Errorf("unexpected manager admin request %+v", admin)
	}
	for _, c := range fixture.AdminNode.Invalid {
		var req = admin
		strictDecode(t, c.Name, c.Request, &req)
		invalidCapacity := req.Kind == "worker" && req.Capacity != 1 || req.Kind == "manager" && (req.Capacity < 1 || req.Capacity > 64)
		if !invalidCapacity {
			t.Errorf("%s: capacity %d should be invalid for %s", c.Name, req.Capacity, req.Kind)
		}
		checkErrorCase(t, c.Name, c.Status, c.Code)
	}
	if len(fixture.CompanyAgent.ExternalModels) == 0 || fixture.CompanyAgent.EmptyMeans != "any_model" {
		t.Error("company agent external_models example is required")
	}

	pools := fixture.Register.Request.WorkerPools
	if fixture.Register.Request.Kind != "manager" || fixture.Register.Request.ModelRoute != "external" {
		t.Error("register example must be a manager/external node")
	}
	if err := validatePools(fixture.NodeCapacity, pools); err != nil {
		t.Errorf("register worker_pools: %v", err)
	}
	if err := validatePools(fixture.NodeCapacity, fixture.HeartbeatPools.After); err != nil {
		t.Errorf("shrunk worker_pools: %v", err)
	}
	if !slices.Equal(fixture.HeartbeatPools.Before, pools) || !fixture.HeartbeatPools.Running || !fixture.HeartbeatPools.NewClaim {
		t.Error("heartbeat_pools must start from the registered pools and keep running attempts")
	}
	if err := validatePools(fixture.WorkerMode.NodeCapacity, fixture.WorkerMode.WorkerPools); err != nil || fixture.WorkerMode.NodeCapacity != 1 {
		t.Errorf("worker mode example invalid: %v", err)
	}
	for _, c := range fixture.PoolErrors {
		if err := validatePools(c.NodeCapacity, c.WorkerPools); err == nil {
			t.Errorf("%s: expected the pool declaration to be rejected", c.Name)
		}
		checkErrorCase(t, c.Name, c.Status, c.Code)
	}

	byID := map[string]workerPool{}
	for _, pool := range pools {
		byID[pool.PoolID] = pool
	}
	seenClaims := map[string]bool{}
	for _, c := range fixture.Claim.Cases {
		seenClaims[c.Name] = true
		checkSessionID(t, c.Name+".request_id", c.Request.RequestID)
		switch c.Status {
		case 200:
			a := c.Response.Assignment
			a.check(t, c.Name)
			pool, ok := byID[a.WorkerPool]
			if !ok || a.WorkerSlot == nil || *a.WorkerSlot < 0 || *a.WorkerSlot >= pool.Capacity || a.WorkerModel != pool.Model {
				t.Errorf("%s: assignment does not match declared pool %+v", c.Name, pool)
			}
			if a.WorkerPool != c.Request.WorkerPool || *a.WorkerSlot != *c.Request.WorkerSlot {
				t.Errorf("%s: assignment pool/slot differ from the claim", c.Name)
			}
		case 204:
			if c.Code != "" || c.Response != nil {
				t.Errorf("%s: 204 has no body", c.Name)
			}
		default:
			checkErrorCase(t, c.Name, c.Status, c.Code)
			pool, known := byID[c.Request.WorkerPool]
			badRequest := c.Request.WorkerSlot == nil || !known || *c.Request.WorkerSlot < 0 || (known && *c.Request.WorkerSlot >= pool.Capacity)
			if badRequest != (c.Status == 400) {
				t.Errorf("%s: status %d inconsistent with pool/slot validity", c.Name, c.Status)
			}
		}
	}
	for _, want := range []string{"assigned", "no_matching_task", "slot_busy", "pool_full", "unknown_pool", "slot_out_of_range", "slot_without_pool"} {
		if !seenClaims[want] {
			t.Errorf("claim cases miss %s", want)
		}
	}
	if fixture.Claim.Replay.Returns != "original_assignment" || fixture.Claim.Replay.Request.RequestID != "claim-claude-0-118" {
		t.Error("claim replay must return the original assignment")
	}

	for _, scenario := range fixture.Placement {
		running := map[string]int{}
		queued := 0
		for _, task := range scenario.Tasks {
			placed := false
			for _, pool := range scenario.Pools {
				fits := len(task.ExternalModels) == 0 || slices.Contains(task.ExternalModels, pool.Model)
				if fits && running[pool.PoolID] < pool.Capacity {
					running[pool.PoolID]++
					placed = true
					break
				}
			}
			if !placed {
				queued++
			}
		}
		total := 0
		for _, pool := range scenario.Pools {
			total += running[pool.PoolID]
			if running[pool.PoolID] != scenario.Expected.ByPool[pool.PoolID] {
				t.Errorf("%s: pool %s runs %d, want %d", scenario.Name, pool.PoolID, running[pool.PoolID], scenario.Expected.ByPool[pool.PoolID])
			}
		}
		if total != scenario.Expected.Running || queued != scenario.Expected.Queued {
			t.Errorf("%s: running/queued = %d/%d, want %d/%d", scenario.Name, total, queued, scenario.Expected.Running, scenario.Expected.Queued)
		}
	}
	if len(fixture.Placement) < 2 {
		t.Error("placement scenarios must cover any-model and model-restricted tasks")
	}
	trace := fixture.AttemptTrace
	checkSessionID(t, "attempt_trace.attempt_id", trace.AttemptID)
	if trace.WorkerPool == "" || trace.WorkerModel == "" || trace.WorkerSlot < 0 {
		t.Errorf("attempt_trace misses worker fields %+v", trace)
	}
}

func TestNodeSessionsModelProviderCalls(t *testing.T) {
	type httpCase struct {
		Name    string          `json:"name"`
		Request json.RawMessage `json:"request"`
		Status  int             `json:"status"`
		Code    string          `json:"code"`
	}
	type credential struct {
		CredentialID      string  `json:"credential_id"`
		CredentialType    string  `json:"credential_type"`
		Token             string  `json:"token"`
		CreatedAt         string  `json:"created_at"`
		ExpiresAt         *string `json:"expires_at"`
		PreviousExpiresAt string  `json:"previous_expires_at"`
	}
	var fixture struct {
		Contract       string `json:"contract"`
		ProviderConfig struct {
			Route          string          `json:"route"`
			Request        json.RawMessage `json:"request"`
			Status         int             `json:"status"`
			ResponseFields struct {
				ConnectionMode  string `json:"connection_mode"`
				ConnectionState string `json:"connection_state"`
				Transport       string `json:"transport"`
				LastSeenAt      string `json:"last_seen_at"`
				SessionEpoch    int    `json:"session_epoch"`
			} `json:"response_fields"`
			InboundDefaults struct {
				ConnectionMode  string  `json:"connection_mode"`
				ConnectionState string  `json:"connection_state"`
				Transport       *string `json:"transport"`
				LastSeenAt      *string `json:"last_seen_at"`
				SessionEpoch    *int    `json:"session_epoch"`
			} `json:"inbound_defaults"`
			Errors []httpCase `json:"errors"`
		} `json:"provider_config"`
		Credentials struct {
			Issue struct {
				Route    string          `json:"route"`
				Request  json.RawMessage `json:"request"`
				Status   int             `json:"status"`
				Response credential      `json:"response"`
			} `json:"issue"`
			Rotate struct {
				Route    string          `json:"route"`
				Request  json.RawMessage `json:"request"`
				Status   int             `json:"status"`
				Response credential      `json:"response"`
			} `json:"rotate"`
			Revoke struct {
				Route         string `json:"route"`
				Status        int    `json:"status"`
				ActiveSession struct {
					Close int `json:"websocket_close_code"`
					HTTP  int `json:"http_status"`
				} `json:"active_session"`
			} `json:"revoke"`
			Errors []httpCase `json:"errors"`
		} `json:"credentials"`
		Offer struct {
			State providerState `json:"state"`
		} `json:"offer"`
		Accept struct {
			Route    string          `json:"route"`
			Request  json.RawMessage `json:"request"`
			Status   int             `json:"status"`
			Response struct {
				CallID string `json:"call_id"`
				Method string `json:"method"`
				Params struct {
					ManagerID string          `json:"manager_id"`
					Revision  int             `json:"revision"`
					Request   json.RawMessage `json:"request"`
				} `json:"params"`
				Deadline string `json:"deadline"`
			} `json:"response"`
			Replay string     `json:"replay_same_session"`
			Errors []httpCase `json:"errors"`
		} `json:"accept"`
		Results []struct {
			Name          string          `json:"name"`
			Request       json.RawMessage `json:"request"`
			Status        int             `json:"status"`
			Response      json.RawMessage `json:"response"`
			Code          string          `json:"code"`
			Receipt       string          `json:"receipt"`
			FallbackRoute bool            `json:"fallback_route"`
			ResendUp      *bool           `json:"resend_upstream"`
			Idempotent    bool            `json:"idempotent"`
		} `json:"results"`
		Lifecycles []struct {
			Name   string   `json:"name"`
			Path   []string `json:"path"`
			Reason string   `json:"reason"`
		} `json:"lifecycles"`
		Capacity struct {
			MaxWorkers int `json:"max_workers"`
			Scenario   []struct {
				CallID         string `json:"call_id"`
				InFlightBefore int    `json:"in_flight_before"`
				Outcome        string `json:"outcome"`
			} `json:"scenario"`
		} `json:"capacity"`
		OfferLimits []struct {
			FreeSlots int `json:"free_slots"`
			MaxWorker int `json:"max_workers"`
			InFlight  int `json:"gateway_in_flight"`
			Offers    int `json:"offers"`
		} `json:"offer_limit_cases"`
		Timing struct {
			OfferAccept   int    `json:"offer_accept_seconds"`
			SlotWait      int    `json:"slot_wait_seconds"`
			AvailableFor  int    `json:"available_for_seconds"`
			Margin        int    `json:"upstream_margin_seconds"`
			RetentionDays int    `json:"retention_days"`
			CreatedAt     string `json:"call_created_at"`
			Timeout       int    `json:"call_timeout_seconds"`
			Deadline      string `json:"deadline"`
			UpstreamAt    int    `json:"upstream_timeout_seconds_at_accept"`
			AcceptedAt    string `json:"accepted_at"`
		} `json:"timing"`
		PayloadRules struct {
			OffersIncludePayload bool `json:"offers_include_payload"`
			ClearedOnTerminal    bool `json:"payload_cleared_on_terminal"`
		} `json:"payload_rules"`
	}
	loadSessionFixture(t, "provider-calls", &fixture)

	var config struct {
		Kind           string `json:"kind"`
		Name           string `json:"name"`
		Endpoint       string `json:"endpoint"`
		ConnectionMode string `json:"connection_mode"`
		Enabled        bool   `json:"enabled"`
		Expected       *int   `json:"expected_version"`
	}
	strictDecode(t, "provider config", fixture.ProviderConfig.Request, &config)
	if config.Kind != "mcp_manager" || config.ConnectionMode != "outbound" || config.Endpoint != "" {
		t.Errorf("unexpected outbound provider config %+v", config)
	}
	rf := fixture.ProviderConfig.ResponseFields
	if rf.ConnectionMode != "outbound" || rf.ConnectionState != "connected" || rf.SessionEpoch < 1 {
		t.Errorf("unexpected provider response fields %+v", rf)
	}
	checkSessionTime(t, "last_seen_at", rf.LastSeenAt)
	in := fixture.ProviderConfig.InboundDefaults
	if in.ConnectionMode != "inbound" || in.ConnectionState != "disconnected" || in.Transport != nil || in.LastSeenAt != nil || in.SessionEpoch != nil {
		t.Errorf("unexpected inbound defaults %+v", in)
	}
	for _, c := range fixture.ProviderConfig.Errors {
		checkErrorCase(t, c.Name, c.Status, c.Code)
		var probe config2
		strictDecode(t, c.Name, c.Request, &probe)
	}

	cred := fixture.Credentials
	for label, c := range map[string]credential{"issue": cred.Issue.Response, "rotate": cred.Rotate.Response} {
		checkSessionID(t, label+".credential_id", c.CredentialID)
		checkSessionTime(t, label+".created_at", c.CreatedAt)
		if c.CredentialType != "bearer" || c.Token != "<issued-once>" || c.ExpiresAt != nil {
			t.Errorf("%s: unexpected credential %+v", label, c)
		}
	}
	checkSessionTime(t, "previous_expires_at", cred.Rotate.Response.PreviousExpiresAt)
	if cred.Issue.Status != 201 || cred.Rotate.Status != 201 || cred.Revoke.Status != 204 ||
		cred.Revoke.ActiveSession.Close != 4001 || cred.Revoke.ActiveSession.HTTP != 401 ||
		cred.Issue.Response.CredentialID == cred.Rotate.Response.CredentialID {
		t.Error("unexpected credential status codes or rotation id")
	}
	for _, c := range cred.Errors {
		checkErrorCase(t, c.Name, c.Status, c.Code)
	}

	state := fixture.Offer.State
	if len(state.Offers) != 1 || state.Session.WakeReason != "call" {
		t.Fatalf("offer fixture must have one call offer, got %+v", state)
	}
	acc := fixture.Accept
	if acc.Response.CallID != state.Offers[0].CallID || acc.Response.Method != "corgi/models/chat" ||
		acc.Response.Params.Revision < 1 || acc.Status != 200 || acc.Replay != "same_response" {
		t.Errorf("unexpected accept fixture %+v", acc)
	}
	if acc.Response.Deadline != state.Offers[0].Deadline {
		t.Error("accept deadline must equal the offer deadline")
	}
	for _, c := range acc.Errors {
		checkErrorCase(t, c.Name, c.Status, c.Code)
	}
	if fixture.PayloadRules.OffersIncludePayload || !fixture.PayloadRules.ClearedOnTerminal {
		t.Error("offers must not include payload and payload must be cleared on terminal state")
	}

	receipts := map[string]string{"not_sent": "not_sent", "upstream_failed": "failed", "unknown": "unknown"}
	seenReceipts := map[string]bool{}
	for _, r := range fixture.Results {
		if r.Status != 200 {
			checkErrorCase(t, r.Name, r.Status, r.Code)
			continue
		}
		var request struct {
			SessionID string `json:"session_id"`
			Result    *struct {
				ManagerID string          `json:"manager_id"`
				Revision  int             `json:"revision"`
				Response  json.RawMessage `json:"response"`
			} `json:"result"`
			Error *struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		strictDecode(t, r.Name, r.Request, &request)
		if (request.Result == nil) == (request.Error == nil) {
			t.Errorf("%s: result and error are mutually exclusive", r.Name)
			continue
		}
		var response struct {
			CallID string `json:"call_id"`
			Status string `json:"status"`
		}
		strictDecode(t, r.Name+".response", r.Response, &response)
		want := "succeeded"
		if request.Error != nil {
			want = receipts[request.Error.Code]
		}
		if response.Status != want {
			t.Errorf("%s: status %q, want %q", r.Name, response.Status, want)
		}
		if r.Receipt != "" {
			seenReceipts[r.Receipt] = true
			if r.Receipt != want {
				t.Errorf("%s: receipt %q, want %q", r.Name, r.Receipt, want)
			}
			if r.FallbackRoute != (r.Receipt == "not_sent") {
				t.Errorf("%s: only not_sent may use the fallback route", r.Name)
			}
		}
		if r.ResendUp != nil && *r.ResendUp {
			t.Errorf("%s: unknown must never resend upstream", r.Name)
		}
	}
	for _, terminal := range callTerminals {
		if !seenReceipts[terminal] {
			t.Errorf("no result fixture produces receipt %s", terminal)
		}
	}

	endings := map[string]bool{}
	reasons := map[string]bool{}
	for _, lc := range fixture.Lifecycles {
		reasons[lc.Reason] = true
		path := lc.Path
		if len(path) == 0 || (path[0] != "queued" && !(len(path) == 1 && path[0] == "not_sent")) {
			t.Errorf("%s: invalid start %v", lc.Name, path)
			continue
		}
		for i := 0; i+1 < len(path); i++ {
			if !slices.Contains(callTransitions[path[i]], path[i+1]) {
				t.Errorf("%s: illegal transition %s -> %s", lc.Name, path[i], path[i+1])
			}
		}
		last := path[len(path)-1]
		if !slices.Contains(callTerminals, last) {
			t.Errorf("%s: ends in non-terminal %s", lc.Name, last)
		}
		endings[last] = true
		// 契約：accepted 之前的失敗一律 not_sent；accepted 之後的失敗不得是 not_sent 以外的任意推定。
		acceptedIdx := slices.Index(path, "accepted")
		if acceptedIdx < 0 && last != "not_sent" && last != "succeeded" {
			t.Errorf("%s: failure before accept must be not_sent", lc.Name)
		}
		if acceptedIdx >= 0 && lc.Reason != "" && last != "unknown" {
			t.Errorf("%s: %s after accept must end in unknown", lc.Name, lc.Reason)
		}
	}
	for _, terminal := range callTerminals {
		if !endings[terminal] {
			t.Errorf("no lifecycle ends in %s", terminal)
		}
	}
	for _, reason := range []string{"no_free_slot", "deadline", "session_superseded", "session_expired", "available_until_passed"} {
		if !reasons[reason] {
			t.Errorf("no lifecycle covers %s", reason)
		}
	}

	inFlight := 0
	for _, step := range fixture.Capacity.Scenario {
		if step.InFlightBefore != inFlight {
			t.Errorf("%s: in_flight_before = %d, want %d", step.CallID, step.InFlightBefore, inFlight)
		}
		want := "offered"
		if inFlight >= fixture.Capacity.MaxWorkers {
			want = "not_sent"
		} else {
			inFlight++
		}
		if step.Outcome != want {
			t.Errorf("%s: outcome %s, want %s", step.CallID, step.Outcome, want)
		}
	}
	for _, c := range fixture.OfferLimits {
		if want := max(0, min(c.FreeSlots, c.MaxWorker-c.InFlight)); c.Offers != want {
			t.Errorf("offer limit %+v, want %d", c, want)
		}
	}

	timing := fixture.Timing
	created := checkSessionTime(t, "call_created_at", timing.CreatedAt)
	accepted := checkSessionTime(t, "accepted_at", timing.AcceptedAt)
	deadline := checkSessionTime(t, "deadline", timing.Deadline)
	if !created.Add(time.Duration(timing.Timeout) * time.Second).Equal(deadline) {
		t.Error("deadline must equal call_created_at + call_timeout_seconds")
	}
	if got := int(deadline.Sub(accepted).Seconds()) - timing.Margin; got != timing.UpstreamAt {
		t.Errorf("upstream timeout = %d, want deadline − now − margin = %d", timing.UpstreamAt, got)
	}
	if timing.OfferAccept != 5 || timing.SlotWait != 2 || timing.AvailableFor != 60 || timing.Margin != 5 || timing.RetentionDays != 7 {
		t.Errorf("unexpected timing constants %+v", timing)
	}
}

type config2 struct {
	Kind           string `json:"kind"`
	Endpoint       string `json:"endpoint"`
	ConnectionMode string `json:"connection_mode"`
	Expected       *int   `json:"expected_version"`
	Name           string `json:"name"`
	Enabled        bool   `json:"enabled"`
}

func TestNodeSessionsLongModelCall(t *testing.T) {
	type exchange struct {
		Step     int               `json:"step"`
		Headers  map[string]string `json:"request_headers"`
		Request  json.RawMessage   `json:"request"`
		Status   int               `json:"status"`
		Response json.RawMessage   `json:"response"`
		Upstream int               `json:"upstream_calls"`
	}
	var fixture struct {
		Contract string `json:"contract"`
		Route    string `json:"route"`
		Config   struct {
			Env       string   `json:"env"`
			Default   int      `json:"default_seconds"`
			Min       int      `json:"min_seconds"`
			Max       int      `json:"max_seconds"`
			Invalid   []int    `json:"invalid_values"`
			AppliesTo []string `json:"applies_to"`
		} `json:"config"`
		Advertised struct {
			Register string `json:"register_response_field"`
			Session  string `json:"session_response_field"`
			Example  int    `json:"example"`
		} `json:"advertised"`
		Wait struct {
			Header        string   `json:"header"`
			Value         string   `json:"value"`
			MaxHold       int      `json:"max_hold_seconds"`
			RetryAfter    int      `json:"retry_after_seconds"`
			InvalidValues []string `json:"invalid_header_values"`
			InvalidStatus int      `json:"invalid_status"`
		} `json:"wait"`
		Exchanges []exchange `json:"exchanges"`
		Cross     struct {
			Other    bool   `json:"retry_hits_other_instance"`
			Delivery string `json:"result_delivery"`
		} `json:"cross_instance"`
		Legacy struct {
			Headers map[string]string `json:"request_headers"`
			Formula string            `json:"wait_limit_formula"`
			Cases   []struct {
				Timeout int `json:"timeout_seconds"`
				Limit   int `json:"wait_limit_seconds"`
			} `json:"cases"`
			InFlight struct {
				Status int    `json:"status"`
				Code   string `json:"code"`
			} `json:"in_flight_retry"`
		} `json:"legacy"`
		Proxy struct {
			ReadTimeout int `json:"proxy_read_timeout_seconds"`
			Inference   int `json:"inference_seconds"`
			CallTimeout int `json:"model_call_timeout_seconds"`
			MaxRequest  int `json:"max_request_seconds"`
			Upstream    int `json:"upstream_calls"`
			Final       int `json:"final_status"`
		} `json:"proxy_scenario"`
		Exceeded struct {
			Status   int    `json:"status"`
			Code     string `json:"code"`
			Receipt  string `json:"receipt"`
			Upstream int    `json:"upstream_calls"`
		} `json:"timeout_exceeded"`
	}
	loadSessionFixture(t, "model-long-call", &fixture)

	c := fixture.Config
	if c.Env != "GATEWAY_MODEL_CALL_TIMEOUT" || c.Default != 300 || c.Min != 10 || c.Max != 3600 {
		t.Errorf("unexpected model call timeout config %+v", c)
	}
	for _, v := range c.Invalid {
		if v >= c.Min && v <= c.Max {
			t.Errorf("invalid value %d is inside the allowed range", v)
		}
	}
	for _, kind := range []string{"openai_compatible", "inbound", "outbound"} {
		if !slices.Contains(c.AppliesTo, kind) {
			t.Errorf("timeout must apply to %s", kind)
		}
	}
	if fixture.Advertised.Register != "model_call_timeout_seconds" || fixture.Advertised.Session != "model_call_timeout_seconds" || fixture.Advertised.Example != c.Default {
		t.Errorf("unexpected advertised timeout %+v", fixture.Advertised)
	}
	w := fixture.Wait
	if w.Header != "X-Gateway-Model-Wait" || w.Value != "1" || w.MaxHold != 25 || w.RetryAfter != 1 || w.InvalidStatus != 400 || slices.Contains(w.InvalidValues, "1") {
		t.Errorf("unexpected wait contract %+v", w)
	}

	if len(fixture.Exchanges) < 3 {
		t.Fatal("need at least two pending replies followed by a result")
	}
	var requestID string
	for i, ex := range fixture.Exchanges {
		var req struct {
			LeaseVersion int             `json:"lease_version"`
			RequestID    string          `json:"request_id"`
			Model        string          `json:"model"`
			Messages     json.RawMessage `json:"messages"`
		}
		strictDecode(t, fmt.Sprintf("exchange %d", ex.Step), ex.Request, &req)
		if i == 0 {
			requestID = req.RequestID
		} else if !bytes.Equal(ex.Request, fixture.Exchanges[0].Request) || req.RequestID != requestID {
			t.Errorf("exchange %d must resend the identical request", ex.Step)
		}
		if ex.Headers[w.Header] != w.Value || ex.Upstream != 1 {
			t.Errorf("exchange %d: header %q, upstream calls %d", ex.Step, ex.Headers[w.Header], ex.Upstream)
		}
		last := i == len(fixture.Exchanges)-1
		switch {
		case !last && ex.Status != 202:
			t.Errorf("exchange %d: status %d, want 202", ex.Step, ex.Status)
		case last && ex.Status != 200:
			t.Errorf("last exchange: status %d, want 200", ex.Status)
		}
		if ex.Status == 202 {
			var pending struct {
				RequestID  string `json:"request_id"`
				Status     string `json:"status"`
				RetryAfter int    `json:"retry_after_seconds"`
			}
			strictDecode(t, "pending", ex.Response, &pending)
			if pending.RequestID != requestID || pending.Status != "pending" || pending.RetryAfter != w.RetryAfter {
				t.Errorf("exchange %d: unexpected pending body %+v", ex.Step, pending)
			}
		}
	}
	if !fixture.Cross.Other || fixture.Cross.Delivery != "NOTIFY" {
		t.Error("cross-instance retry must be delivered through NOTIFY")
	}

	if len(fixture.Legacy.Headers) != 0 || fixture.Legacy.Formula != "min(GATEWAY_MODEL_CALL_TIMEOUT, 60)" {
		t.Errorf("unexpected legacy contract %+v", fixture.Legacy)
	}
	for _, lc := range fixture.Legacy.Cases {
		if want := min(lc.Timeout, 60); lc.Limit != want {
			t.Errorf("legacy timeout %d: limit %d, want %d", lc.Timeout, lc.Limit, want)
		}
	}
	checkErrorCase(t, "legacy in-flight retry", fixture.Legacy.InFlight.Status, fixture.Legacy.InFlight.Code)

	p := fixture.Proxy
	if p.MaxRequest > w.MaxHold || p.MaxRequest >= p.ReadTimeout || p.Inference <= p.ReadTimeout ||
		p.Inference >= p.CallTimeout || p.Upstream != 1 || p.Final != 200 {
		t.Errorf("proxy scenario must outlast the proxy timeout with one upstream call: %+v", p)
	}
	if fixture.Exceeded.Status != 502 || fixture.Exceeded.Code != "model_provider_failed" || fixture.Exceeded.Receipt != "unknown" || fixture.Exceeded.Upstream != 1 {
		t.Errorf("unexpected timeout_exceeded %+v", fixture.Exceeded)
	}
	checkErrorCase(t, "timeout_exceeded", fixture.Exceeded.Status, fixture.Exceeded.Code)
}
