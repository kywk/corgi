package corgi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"unicode/utf8"
)

// validJSON returns raw unchanged when it is one UTF-8 JSON value.
func validJSON(raw []byte) (json.RawMessage, error) {
	if !utf8.Valid(raw) {
		return nil, errors.New("invalid UTF-8 in JSON")
	}
	var value json.RawMessage
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, err
	}
	return raw, nil
}

func (c *Client) read(ctx context.Context, method, path string, body any, headers map[string]string) ([]byte, error) {
	res, err := c.open(ctx, method, path, body, headers)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	return io.ReadAll(res.Body)
}

func (c *Client) a2aRaw(ctx context.Context, a Agent, method, path string, body Object) (json.RawMessage, error) {
	path, err := c.a2aPath(a, path)
	if err != nil {
		return nil, err
	}
	var input any
	if body != nil {
		input = body
	}
	raw, err := c.read(ctx, method, path, input, a2aHeaders())
	if err != nil {
		return nil, err
	}
	return validJSON(raw)
}

// SendMessageRaw is SendMessage returning the exact response bytes.
func (c *Client) SendMessageRaw(ctx context.Context, a Agent, body Object) (json.RawMessage, error) {
	return c.a2aRaw(ctx, a, "POST", "message:send", body)
}

// GetTaskRaw is GetTask returning the exact response bytes.
func (c *Client) GetTaskRaw(ctx context.Context, a Agent, id string) (json.RawMessage, error) {
	return c.a2aRaw(ctx, a, "GET", "tasks/"+segment(id), nil)
}

// CancelTaskRaw is CancelTask returning the exact response bytes.
func (c *Client) CancelTaskRaw(ctx context.Context, a Agent, id string) (json.RawMessage, error) {
	return c.a2aRaw(ctx, a, "POST", "tasks/"+segment(id)+":cancel", Object{})
}

// Exact key matching. Struct decoding would also accept "Data" for "data".
type rawObject = map[string]json.RawMessage

// OutputData returns the original bytes of every artifacts[].parts[].data value
// in a Task, a {"task": ...} response or an {"artifactUpdate": ...} event. Pass
// one to VerifyReceipt. The result is empty when there is no data.
func OutputData(raw []byte) ([]json.RawMessage, error) {
	if _, err := validJSON(raw); err != nil {
		return nil, err
	}
	var top rawObject
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil, err
	}
	if top == nil {
		return nil, errors.New("not a JSON object")
	}
	artifacts, err := rawArtifacts(top)
	if err != nil {
		return nil, err
	}
	output := []json.RawMessage{}
	for _, artifact := range artifacts {
		var parts []rawObject
		if err := unmarshalOptional(artifact["parts"], &parts); err != nil {
			return nil, err
		}
		for _, part := range parts {
			if data, found := part["data"]; found {
				output = append(output, data)
			}
		}
	}
	return output, nil
}

func rawArtifacts(top rawObject) (artifacts []rawObject, err error) {
	if update, found := top["artifactUpdate"]; found {
		var event, artifact rawObject
		if err = json.Unmarshal(update, &event); err == nil {
			err = unmarshalOptional(event["artifact"], &artifact)
		}
		return []rawObject{artifact}, err
	}
	if task, found := top["task"]; found {
		top = nil
		if err = json.Unmarshal(task, &top); err != nil {
			return nil, err
		}
	}
	err = unmarshalOptional(top["artifacts"], &artifacts)
	return artifacts, err
}

// unmarshalOptional leaves out unchanged when the field is missing.
func unmarshalOptional(raw json.RawMessage, out any) error {
	if raw == nil {
		return nil
	}
	return json.Unmarshal(raw, out)
}
