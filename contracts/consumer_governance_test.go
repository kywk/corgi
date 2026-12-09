package contracts

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"hash/crc32"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const governanceFixtures = "fixtures/consumer-governance/"
const governanceContract = "consumer-governance-v1"

type governanceOperation struct {
	ID        string                        `json:"operationId"`
	Contract  string                        `json:"x-corgi-contract"`
	Ticket    string                        `json:"x-corgi-ticket"`
	Action    string                        `json:"x-corgi-action"`
	Security  []map[string][]string         `json:"security"`
	Responses map[string]policyWireResponse `json:"responses"`
}

type governanceOpenAPI struct {
	policyOpenAPI
	Planned map[string]map[string]json.RawMessage `json:"x-corgi-planned-paths"`
	Changes struct {
		Paths   map[string]map[string]governanceOperation `json:"paths"`
		Schemas map[string]policyWireSchema               `json:"schemas"`
	} `json:"x-corgi-planned-changes"`
	Webhooks map[string]struct {
		Post struct {
			Parameters []struct {
				Name     string `json:"name"`
				In       string `json:"in"`
				Required bool   `json:"required"`
			}
			RequestBody struct {
				Content map[string]struct{ Schema policyWireSchema }
			}
		}
	} `json:"webhooks"`
}

func governanceOperationFromJSON(t *testing.T, raw json.RawMessage) governanceOperation {
	t.Helper()
	var op governanceOperation
	if raw != nil {
		if err := json.Unmarshal(raw, &op); err != nil {
			t.Fatal(err)
		}
	}
	return op
}

func (spec governanceOpenAPI) responseIncludes(t *testing.T, route string, status int, code string, headers map[string]string) bool {
	t.Helper()
	method, path, _ := strings.Cut(route, " ")
	method = strings.ToLower(method)
	for _, op := range []governanceOperation{
		spec.Changes.Paths[path][method],
		governanceOperationFromJSON(t, spec.Planned[path][method]),
		governanceOperationFromJSON(t, spec.Paths[path][method]),
	} {
		response, ok := op.Responses[strconv.Itoa(status)]
		if !ok {
			continue
		}
		if response.Ref != "" {
			response, ok = spec.Components.Responses[strings.TrimPrefix(response.Ref, "#/components/responses/")]
			if !ok {
				t.Fatalf("undocumented response reference for %s", route)
			}
		}
		media, ok := response.Content["application/json"]
		matches := ok && spec.permitsErrorCode(media.Schema, json.RawMessage(strconv.Quote(code)))
		for name := range headers {
			matches = matches && response.Headers[name] != nil
		}
		if matches {
			return true
		}
	}
	return false
}

func TestConsumerGovernanceHTTPFixtures(t *testing.T) {
	var spec governanceOpenAPI
	readPW01JSON(t, "openapi-v1.json", &spec)
	var fixture struct {
		Contract  string
		Endpoints []struct {
			Route         string
			OperationID   string `json:"operation_id"`
			Ticket        string
			Action        string
			SuccessStatus int `json:"success_status"`
			Security      []map[string][]string
		}
		Errors []struct {
			Case, Route string
			Status      int
			Error       struct{ Code, Message string }
			Headers     map[string]string
		}
		Keys            []json.RawMessage
		KeyRequests     []json.RawMessage `json:"key_requests"`
		ProjectStatuses []json.RawMessage `json:"project_statuses"`
		LeakReports     []json.RawMessage `json:"leak_reports"`
		CostEntries     []json.RawMessage `json:"cost_entries"`
		QueueReason     string            `json:"queue_reason"`
		Settings        map[string]json.RawMessage
	}
	readPW01JSON(t, governanceFixtures+"http.json", &fixture)
	if fixture.Contract != governanceContract || len(fixture.Endpoints) == 0 {
		t.Fatal("missing HTTP contract fixture")
	}

	seen := make(map[string]bool)
	for _, endpoint := range fixture.Endpoints {
		method, path, ok := strings.Cut(endpoint.Route, " ")
		if !ok || seen[endpoint.Route] {
			t.Fatalf("invalid or duplicate fixture route %s", endpoint.Route)
		}
		seen[endpoint.Route] = true
		method = strings.ToLower(method)
		op := governanceOperationFromJSON(t, spec.Planned[path][method])
		if op.ID == "" {
			op = governanceOperationFromJSON(t, spec.Paths[path][method])
		}
		if op.ID != endpoint.OperationID || op.Ticket != endpoint.Ticket || op.Action != endpoint.Action || op.Contract != fixture.Contract {
			t.Errorf("%s differs from its OpenAPI operation", endpoint.Route)
		}
		if _, ok := op.Responses[strconv.Itoa(endpoint.SuccessStatus)]; !ok {
			t.Errorf("%s omits success status %d", endpoint.Route, endpoint.SuccessStatus)
		}
		if endpoint.Security != nil && !reflect.DeepEqual(op.Security, endpoint.Security) {
			t.Errorf("%s differs from its fixture authentication methods", endpoint.Route)
		}
	}
	for path, item := range spec.Planned {
		for method, raw := range item {
			if method == "parameters" {
				continue
			}
			op := governanceOperationFromJSON(t, raw)
			route := strings.ToUpper(method) + " " + path
			if op.Contract == governanceContract && !seen[route] {
				t.Errorf("%s is missing from the HTTP fixture", route)
			}
		}
	}
	for path, item := range spec.Changes.Paths {
		for method := range item {
			if spec.Paths[path][method] == nil {
				t.Errorf("planned change refers to an unpublished operation: %s %s", method, path)
			}
		}
	}

	seenCodes := make(map[string]bool)
	for _, example := range fixture.Errors {
		t.Run(example.Case, func(t *testing.T) {
			if example.Error.Message == "" || !spec.responseIncludes(t, example.Route, example.Status, example.Error.Code, example.Headers) {
				t.Errorf("%s does not describe HTTP %d %s with the expected headers", example.Route, example.Status, example.Error.Code)
			}
			if example.Status == 429 {
				delay, err := strconv.Atoi(example.Headers["Retry-After"])
				if err != nil || delay < 0 {
					t.Error("429 fixture must include a valid Retry-After")
				}
			}
			seenCodes[strconv.Quote(example.Error.Code)] = true
		})
	}
	for _, code := range spec.Components.Schemas["ConsumerGovernanceErrorCode"].Enum {
		if !seenCodes[string(code)] {
			t.Errorf("missing fixture for governance error code %s", code)
		}
	}

	checkGovernanceStates(t, spec, spec.Components.Schemas["GovernedProjectKey"], fixture.Keys)
	checkGovernanceStates(t, spec, spec.Components.Schemas["GovernanceKeyRequest"], fixture.KeyRequests)
	checkGovernanceStates(t, spec, objProjection(spec.Components.Schemas["GovernedProject"], "status", "status_reason", "status_changed_at"), fixture.ProjectStatuses)
	for _, entry := range fixture.CostEntries {
		spec.schemaFields(t, objProjection(spec.Changes.Schemas["AdminCostEntry"], "key_id", "key_lineage_id"), entry)
	}
	if len(fixture.LeakReports) != 2 {
		t.Fatal("expected matched and unmatched leak report results")
	}
	for i, result := range fixture.LeakReports {
		spec.schemaFields(t, spec.Components.Schemas["GovernanceLeakResult"].OneOf[i], result)
		var value struct{ Matched bool }
		if err := json.Unmarshal(result, &value); err != nil || value.Matched != (i == 1) {
			t.Error("leak report result differs from its expected outcome")
		}
	}
	reason := json.RawMessage(strconv.Quote(fixture.QueueReason))
	if !slices.ContainsFunc(spec.Components.Schemas["TaskReason"].Enum, func(value json.RawMessage) bool { return bytes.Equal(reason, value) }) {
		t.Error("missing OpenAPI queue reason")
	}
	settings := spec.Components.Schemas["GovernanceSettings"]
	for _, name := range settings.Required {
		if !bytes.Equal(fixture.Settings[name], settings.Properties[name].Default) {
			t.Errorf("governance setting %s has a different default", name)
		}
	}
}

func objProjection(schema policyWireSchema, fields ...string) policyWireSchema {
	projected := policyWireSchema{Required: fields, Properties: make(map[string]policyWireSchema), AdditionalProperties: json.RawMessage("false")}
	for _, field := range fields {
		if property, exists := schema.Properties[field]; exists {
			projected.Properties[field] = property
		}
	}
	return projected
}

func checkGovernanceStates(t *testing.T, spec governanceOpenAPI, schema policyWireSchema, examples []json.RawMessage) {
	t.Helper()
	statuses := schema.Properties["status"].Enum
	seen := make(map[string]bool)
	for _, example := range examples {
		spec.schemaFields(t, schema, example)
		var state struct{ Status string }
		if err := json.Unmarshal(example, &state); err != nil {
			t.Fatal(err)
		}
		seen[strconv.Quote(state.Status)] = true
	}
	for _, status := range statuses {
		if !seen[string(status)] {
			t.Errorf("missing fixture for status %s", status)
		}
	}
	if len(statuses) == 0 || len(seen) != len(statuses) {
		t.Error("fixture states differ from the schema enum")
	}
}

func TestConsumerEventFixtures(t *testing.T) {
	var spec governanceOpenAPI
	readPW01JSON(t, "openapi-v1.json", &spec)
	var fixture struct {
		Contract     string
		Events       []json.RawMessage
		Verification struct {
			EventID    string `json:"event_id"`
			Timestamp  int64
			KeyLabels  []string `json:"signing_key_labels"`
			Signatures []string
		}
	}
	readPW01JSON(t, governanceFixtures+"events.json", &fixture)
	if fixture.Contract != "consumer-events-v1" {
		t.Fatal("missing event contract fixture")
	}

	webhook := spec.Webhooks["consumerGovernanceEvent"].Post
	var headers []string
	for _, parameter := range webhook.Parameters {
		if parameter.Required && parameter.In == "header" {
			headers = append(headers, parameter.Name)
		}
	}
	if !slices.Equal(headers, []string{"X-Gateway-Event-ID", "X-Gateway-Event-Timestamp", "X-Gateway-Signature"}) ||
		webhook.RequestBody.Content["application/json"].Schema.Ref != "#/components/schemas/ConsumerEvent" {
		t.Error("event webhook must describe the signature headers and event envelope")
	}

	schema := spec.Components.Schemas["ConsumerEvent"]
	types := spec.Components.Schemas["ConsumerEventType"].Enum
	seen := make(map[string]bool)
	var signed json.RawMessage
	for _, raw := range fixture.Events {
		var event struct {
			ID, Type string
			Version  int
			Subject  json.RawMessage
			Data     json.RawMessage
		}
		if err := json.Unmarshal(raw, &event); err != nil {
			t.Fatal(err)
		}
		typeCode := strconv.Quote(event.Type)
		if event.Version != 1 || seen[typeCode] {
			t.Errorf("invalid version or duplicate event type %s", event.Type)
		}
		seen[typeCode] = true
		spec.schemaFields(t, schema, raw)
		spec.schemaFields(t, schema.Properties["subject"], event.Subject)

		variant := slices.IndexFunc(schema.OneOf, func(schema policyWireSchema) bool {
			return slices.ContainsFunc(schema.Properties["type"].Enum, func(value json.RawMessage) bool {
				return string(value) == typeCode
			})
		})
		if variant < 0 {
			t.Errorf("missing OpenAPI data schema for event %s", event.Type)
		} else {
			spec.schemaFields(t, schema.OneOf[variant].Properties["data"], event.Data)
		}
		if event.ID == fixture.Verification.EventID {
			signed = raw
		}
	}
	for _, eventType := range types {
		if !seen[string(eventType)] {
			t.Errorf("missing fixture for event %s", eventType)
		}
	}
	if len(types) != len(seen) {
		t.Error("fixture event types differ from the schema enum")
	}

	verification := fixture.Verification
	var compact bytes.Buffer
	if err := json.Compact(&compact, signed); err != nil || verification.Timestamp <= 0 ||
		len(verification.KeyLabels) != 2 || len(verification.Signatures) != 2 {
		t.Fatal("missing event or dual-signature vector")
	}
	timestamp := strconv.FormatInt(verification.Timestamp, 10)
	for i, label := range verification.KeyLabels {
		key := sha256.Sum256([]byte(label))
		sign := func(body []byte) string {
			mac := hmac.New(sha256.New, key[:])
			mac.Write([]byte(timestamp + "."))
			mac.Write(body)
			return "v1=" + hex.EncodeToString(mac.Sum(nil))
		}
		if want := verification.Signatures[i]; !hmac.Equal([]byte(sign(compact.Bytes())), []byte(want)) ||
			hmac.Equal([]byte(sign(signed)), []byte(want)) {
			t.Errorf("signature vector %d must match the exact signed body bytes", i)
		}
	}
}

func TestConsumerKeyFormatFixture(t *testing.T) {
	var spec governanceOpenAPI
	readPW01JSON(t, "openapi-v1.json", &spec)
	var fixture struct {
		Contract, Prefix, Pattern, Alphabet string
		Vectors                             []struct {
			BodyHex  string `json:"body_hex"`
			Checksum string
		}
	}
	readPW01JSON(t, governanceFixtures+"key-format.json", &fixture)
	pattern := spec.Components.Schemas["ProjectKeyV2Format"].Pattern
	if fixture.Contract != governanceContract || pattern != fixture.Pattern || len(fixture.Alphabet) != 62 || len(fixture.Vectors) < 2 {
		t.Fatal("missing v2 format rules or vectors")
	}
	format := regexp.MustCompile(pattern)
	for i, vector := range fixture.Vectors {
		decoded, err := hex.DecodeString(vector.BodyHex)
		if err != nil || len(decoded) != 32 {
			t.Fatalf("format vector %d must contain 32 bytes", i)
		}
		body := base64.RawURLEncoding.EncodeToString(decoded)
		value := crc32.ChecksumIEEE([]byte(body))
		var checksum [6]byte
		for j := len(checksum) - 1; j >= 0; j-- {
			checksum[j] = fixture.Alphabet[value%62]
			value /= 62
		}
		candidate := fixture.Prefix + body + "_" + vector.Checksum
		if vector.Checksum != string(checksum[:]) || len(candidate) != 61 || !format.MatchString(candidate) ||
			format.MatchString(candidate[:len(candidate)-1]) {
			t.Errorf("format vector %d disagrees with the v2 checksum or shape", i)
		}
	}
}
