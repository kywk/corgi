package a2aparams

import (
	"bytes"
	"encoding/json"
	"io"
	"regexp"
	"strings"
)

// ProtoJSON accepts the original protobuf field names alongside canonical JSON names.
var protoFieldNames = map[string]string{
	"message_id": "messageId", "task_id": "taskId", "context_id": "contextId",
	"reference_task_ids": "referenceTaskIds", "media_type": "mediaType",
	"accepted_output_modes": "acceptedOutputModes", "task_push_notification_config": "taskPushNotificationConfig",
	"history_length": "historyLength", "return_immediately": "returnImmediately",
	"page_size": "pageSize", "page_token": "pageToken", "status_timestamp_after": "statusTimestampAfter",
	"include_artifacts": "includeArtifacts",
}

var fieldName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)

type objectKind int

const (
	paramsObject objectKind = iota
	messageObject
	leafObject
)

// InvalidParamsError describes a rejected A2A params value.
type InvalidParamsError string

func (e InvalidParamsError) Error() string { return string(e) }

const errInvalidObject InvalidParamsError = "Expected a valid params object"

// Decode normalizes A2A field aliases and decodes params into dst.
func Decode(raw json.RawMessage, dst any) error {
	if len(raw) == 0 {
		return nil
	}
	normalized, err := normalizeFields(raw, paramsObject)
	if err != nil {
		return err
	}
	d := json.NewDecoder(bytes.NewReader(normalized))
	d.DisallowUnknownFields()
	if d.Decode(dst) != nil {
		return errInvalidObject
	}
	return nil
}

func normalizeFields(raw json.RawMessage, object objectKind) (json.RawMessage, error) {
	if object != paramsObject && string(raw) == "null" {
		return raw, nil
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return nil, errInvalidObject
	}
	fields := map[string]json.RawMessage{}
	seen := map[string]bool{}
	for d.More() {
		token, err := d.Token()
		name, ok := token.(string)
		if err != nil || !ok || !fieldName.MatchString(name) {
			return nil, errInvalidObject
		}
		if jsonName, ok := protoFieldNames[name]; ok {
			name = jsonName
		}
		// encoding/json also matches ASCII field names case-insensitively.
		key := strings.ToLower(name)
		if seen[key] {
			return nil, InvalidParamsError("Duplicate A2A field: " + name)
		}
		seen[key] = true
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return nil, errInvalidObject
		}
		// Only walk the A2A protocol objects. Data and metadata keys belong to the caller.
		switch {
		case object == paramsObject && key == "message":
			value, err = normalizeFields(value, messageObject)
		case object == paramsObject && key == "configuration":
			value, err = normalizeFields(value, leafObject)
		case object == messageObject && key == "parts":
			value, err = normalizeParts(value)
		case key == "metadata":
			err = validateMetadata(value)
		}
		if err != nil {
			return nil, err
		}
		fields[name] = value
	}
	if _, err := d.Token(); err != nil || d.Decode(new(json.RawMessage)) != io.EOF {
		return nil, errInvalidObject
	}
	return json.Marshal(fields)
}

var metadataFieldSeparators = strings.NewReplacer("_", "", "-", "")

func validateMetadata(raw json.RawMessage) error {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return InvalidParamsError("Expected a metadata object")
	}
	for name := range fields {
		switch strings.ToLower(metadataFieldSeparators.Replace(name)) {
		case "agent", "agentid", "projectid", "workspaceid", "capability", "tools", "harness", "skills", "domaininstructions",
			"model", "modelid", "modelroute", "modelrequests", "modelrequestbudget", "budget", "provider", "providermodel",
			"credential", "credentials", "apikey", "endpoint", "node", "nodeid", "poolid", "resourcepools",
			"price", "pricing", "amountminor", "currency", "execution", "executionconfig":
			return InvalidParamsError("A2A metadata cannot set execution or pricing fields")
		}
	}
	return nil
}

func normalizeParts(raw json.RawMessage) (json.RawMessage, error) {
	var parts []json.RawMessage
	if json.Unmarshal(raw, &parts) != nil {
		return nil, InvalidParamsError("Expected an array of parts")
	}
	for i, part := range parts {
		normalized, err := normalizeFields(part, leafObject)
		if err != nil {
			return nil, err
		}
		parts[i] = normalized
	}
	return json.Marshal(parts)
}
