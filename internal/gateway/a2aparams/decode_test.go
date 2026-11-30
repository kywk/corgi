package a2aparams_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/whippet/corgi/internal/gateway/a2aparams"
)

type testParams struct {
	ContextID            string `json:"contextId"`
	HistoryLength        int32  `json:"historyLength"`
	PageSize             int    `json:"pageSize"`
	PageToken            string `json:"pageToken"`
	StatusTimestampAfter string `json:"statusTimestampAfter"`
	IncludeArtifacts     bool   `json:"includeArtifacts"`
	Message              struct {
		ID               string                     `json:"messageId"`
		TaskID           string                     `json:"taskId"`
		ContextID        string                     `json:"contextId"`
		ReferenceTaskIDs []string                   `json:"referenceTaskIds"`
		Metadata         map[string]json.RawMessage `json:"metadata"`
		Parts            []struct {
			MediaType string                     `json:"mediaType"`
			Data      json.RawMessage            `json:"data"`
			Metadata  map[string]json.RawMessage `json:"metadata"`
		} `json:"parts"`
	} `json:"message"`
	Configuration struct {
		AcceptedOutputModes []string        `json:"acceptedOutputModes"`
		TaskPushConfig      json.RawMessage `json:"taskPushNotificationConfig"`
		HistoryLength       int32           `json:"historyLength"`
		ReturnImmediately   bool            `json:"returnImmediately"`
	} `json:"configuration"`
	Metadata map[string]json.RawMessage `json:"metadata"`
}

func TestDecodeAliases(t *testing.T) {
	const canonical = `{
		"contextId":"list-context","historyLength":2,"pageSize":3,"pageToken":"next",
		"statusTimestampAfter":"2026-01-02T03:04:05Z","includeArtifacts":true,
		"message":{"messageId":"message","taskId":"task","contextId":"message-context",
			"referenceTaskIds":["reference"],"parts":[{"mediaType":"application/json","data":42}]},
		"configuration":{"acceptedOutputModes":["application/json"],"taskPushNotificationConfig":{"url":"https://example.test"},
			"historyLength":4,"returnImmediately":true}
	}`
	const protobuf = `{
		"context_id":"list-context","history_length":2,"page_size":3,"page_token":"next",
		"status_timestamp_after":"2026-01-02T03:04:05Z","include_artifacts":true,
		"MESSAGE":{"message_id":"message","task_id":"task","context_id":"message-context",
			"reference_task_ids":["reference"],"PARTS":[{"media_type":"application/json","data":42}]},
		"configuration":{"accepted_output_modes":["application/json"],"task_push_notification_config":{"url":"https://example.test"},
			"history_length":4,"return_immediately":true}
	}`
	var want testParams
	if err := json.Unmarshal([]byte(canonical), &want); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, raw string }{{"canonical", canonical}, {"protobuf", protobuf}} {
		t.Run(tc.name, func(t *testing.T) {
			var got testParams
			if err := a2aparams.Decode(json.RawMessage(tc.raw), &got); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("decoded %+v, want %+v", got, want)
			}
		})
	}
}

func TestDecodeOpaqueData(t *testing.T) {
	const data = `{"context_id":1,"contextId":2,"context_id":3,"key with spaces":true,"metadata":{"model_id":"caller-data"}}`
	const metadataValue = `{"model-route":"caller-data","context_id":1,"contextId":2}`
	const raw = `{
		"message":{"parts":[{"data":` + data + `,"metadata":{"custom":` + metadataValue + `}}, {"data":null}]},
		"metadata":{"trace id":` + metadataValue + `,"context_id":1,"contextId":2}
	}`
	var got testParams
	if err := a2aparams.Decode(json.RawMessage(raw), &got); err != nil {
		t.Fatal(err)
	}
	parts := got.Message.Parts
	if len(parts) != 2 {
		t.Fatalf("decoded %d parts, want 2", len(parts))
	}
	if string(parts[0].Data) != data || string(parts[1].Data) != "null" {
		t.Fatalf("decoded part data %s and %s", parts[0].Data, parts[1].Data)
	}
	if string(got.Metadata["trace id"]) != metadataValue || string(parts[0].Metadata["custom"]) != metadataValue ||
		string(got.Metadata["context_id"]) != "1" || string(got.Metadata["contextId"]) != "2" {
		t.Fatalf("decoded metadata %v and %v", got.Metadata, parts[0].Metadata)
	}
}

func TestDecodeInvalidParams(t *testing.T) {
	const objectError = "Expected a valid params object"
	const metadataError = "A2A metadata cannot set execution or pricing fields"
	for _, tc := range []struct{ name, raw, message string }{
		{"null params", `null`, objectError},
		{"array params", `[]`, objectError},
		{"malformed", `{"pageSize":`, objectError},
		{"trailing object", `{} {}`, objectError},
		{"unknown params field", `{"unknown":1}`, objectError},
		{"unknown message field", `{"message":{"unknown":1}}`, objectError},
		{"unknown configuration field", `{"configuration":{"model_id":"override"}}`, objectError},
		{"unknown part field", `{"message":{"parts":[{"unknown":1}]}}`, objectError},
		{"wrong field type", `{"pageSize":"1"}`, objectError},
		{"invalid configuration shape", `{"configuration":[]}`, objectError},
		{"invalid parts shape", `{"message":{"parts":{}}}`, "Expected an array of parts"},
		{"invalid part shape", `{"message":{"parts":[true]}}`, objectError},
		{"repeated alias", `{"page_size":1,"page_size":2}`, "Duplicate A2A field: pageSize"},
		{"repeated field with escape", `{"pageSize":1,"page\u0053ize":2}`, "Duplicate A2A field: pageSize"},
		{"message alias collision", `{"message":{"messageId":"a","message_id":"b"}}`, "Duplicate A2A field: messageId"},
		{"configuration case collision", `{"configuration":{"return_immediately":true,"ReturnImmediately":false}}`, "Duplicate A2A field: ReturnImmediately"},
		{"part alias collision", `{"message":{"parts":[{"media_type":"application/json","mediaType":"text/plain"}]}}`, "Duplicate A2A field: mediaType"},
		{"invalid metadata shape", `{"metadata":[]}`, "Expected a metadata object"},
		{"reserved params metadata", `{"metadata":{"Work-space_ID":"override"}}`, metadataError},
		{"reserved message metadata", `{"message":{"metadata":{"PrIc-Ing":null}}}`, metadataError},
		{"reserved part metadata", `{"message":{"parts":[{"metadata":{"To_ol-s":[]}}]}}`, metadataError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var dst testParams
			if err := a2aparams.Decode(json.RawMessage(tc.raw), &dst); err == nil || err.Error() != tc.message {
				t.Fatalf("got %v, want %q", err, tc.message)
			}
		})
	}
}

func TestDecodeFieldNames(t *testing.T) {
	for _, name := range []string{"", "_leading", "has spaces", strings.Repeat("a", 129)} {
		var dst map[string]int
		raw := json.RawMessage(`{"` + name + `":1}`)
		if err := a2aparams.Decode(raw, &dst); err == nil || err.Error() != "Expected a valid params object" {
			t.Errorf("field %q produced %v, want an invalid params error", name, err)
		}
	}
	name := "a0._:-" + strings.Repeat("a", 122)
	var dst map[string]int
	if err := a2aparams.Decode(json.RawMessage(`{"`+name+`":1}`), &dst); err != nil || dst[name] != 1 {
		t.Fatalf("field %q decoded to %v, error %v", name, dst, err)
	}
}

func TestDecodeOmittedParamsAndNestedNull(t *testing.T) {
	dst := testParams{PageSize: 7}
	if err := a2aparams.Decode(nil, &dst); err != nil || dst.PageSize != 7 {
		t.Fatalf("omitted params decoded pageSize %d, error %v", dst.PageSize, err)
	}
	for _, raw := range []json.RawMessage{
		json.RawMessage(`{"message":null,"configuration":null,"metadata":null}`),
		json.RawMessage(`{"message":{"parts":null}}`),
		json.RawMessage(`{"message":{"parts":[null]}}`),
	} {
		if err := a2aparams.Decode(raw, &dst); err != nil {
			t.Errorf("Decode(%s) returned %v", raw, err)
		}
	}
}
