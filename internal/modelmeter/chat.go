// Package modelmeter shares the Chat Completions accounting rules between the
// Gateway and the direct-node runtime.
package modelmeter

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

const (
	MaxTokenLimit    int64 = 10_000_000
	AccountingHeader       = "X-Gateway-Model-Accounting"
	BindingHeader          = "X-Gateway-Model-Binding-SHA256"
)

type Limits struct {
	InputTokens  int64  `json:"input_token_limit"`
	OutputTokens int64  `json:"output_token_limit"`
	OutputField  string `json:"output_limit_field"`
}

func (l Limits) Valid() bool {
	return l.InputTokens > 0 && l.InputTokens <= MaxTokenLimit &&
		l.OutputTokens > 0 && l.OutputTokens <= MaxTokenLimit &&
		(l.OutputField == "max_tokens" || l.OutputField == "max_completion_tokens")
}

// RequestedOutput reads the optional logical output bound. A priced call is
// sent with only the provider-approved spelling of the bound.
func RequestedOutput(payload map[string]json.RawMessage) (int64, bool) {
	legacy, current := payload["max_tokens"], payload["max_completion_tokens"]
	if legacy != nil && current != nil {
		return 0, false
	}
	if current == nil {
		current = legacy
	}
	if current == nil {
		return 0, true
	}
	var tokens int64
	err := json.Unmarshal(current, &tokens)
	return tokens, err == nil && tokens > 0
}

func (l Limits) Apply(payload map[string]json.RawMessage) {
	delete(payload, "max_tokens")
	delete(payload, "max_completion_tokens")
	payload[l.OutputField], _ = json.Marshal(l.OutputTokens)
}

func BindingDigest(endpoint, model string) string {
	digest := sha256.Sum256([]byte(endpoint + "\n" + model))
	return hex.EncodeToString(digest[:])
}

type Usage struct {
	InputTokens  *int64 `json:"input_tokens"`
	OutputTokens *int64 `json:"output_tokens"`
	Invalid      bool   `json:"invalid,omitempty"`
}

func (u Usage) Valid() bool {
	return (u.InputTokens == nil || *u.InputTokens >= 0) &&
		(u.OutputTokens == nil || *u.OutputTokens >= 0)
}

func (u Usage) Complete() bool {
	return u.InputTokens != nil && u.OutputTokens != nil
}

// ChatUsage keeps each measured field independently. Total tokens cannot
// identify the two billing components and are deliberately unused.
func ChatUsage(body []byte) Usage {
	var response struct {
		Usage json.RawMessage `json:"usage"`
	}
	if json.Unmarshal(body, &response) != nil || response.Usage == nil {
		return Usage{}
	}
	var values map[string]json.RawMessage
	if json.Unmarshal(response.Usage, &values) != nil {
		return Usage{Invalid: true}
	}
	input, invalidInput := measuredTokens(values["prompt_tokens"])
	output, invalidOutput := measuredTokens(values["completion_tokens"])
	return Usage{InputTokens: input, OutputTokens: output, Invalid: invalidInput || invalidOutput}
}

func measuredTokens(raw json.RawMessage) (*int64, bool) {
	if raw == nil {
		return nil, false
	}
	var value *int64
	if json.Unmarshal(raw, &value) != nil || value != nil && *value < 0 {
		return nil, true
	}
	return value, false
}

// BoundedChat admits only the text Chat Completions shape the priced routes
// support. Legacy/shadow requests may still use the original wider v1 format.
func BoundedChat(payload map[string]json.RawMessage) (int64, bool) {
	for field := range payload {
		switch field {
		case "model", "messages", "tools", "tool_choice", "stream", "store", "n",
			"max_tokens", "max_completion_tokens", "temperature", "top_p", "stop",
			"presence_penalty", "frequency_penalty", "seed", "parallel_tool_calls", "response_format":
		default:
			return 0, false
		}
	}
	var messages []map[string]json.RawMessage
	if json.Unmarshal(payload["messages"], &messages) != nil || len(messages) == 0 {
		return 0, false
	}
	for _, message := range messages {
		var role string
		if json.Unmarshal(message["role"], &role) != nil {
			return 0, false
		}
		switch role {
		case "system", "developer", "user", "assistant", "tool":
		default:
			return 0, false
		}
		for field, raw := range message {
			switch field {
			case "role", "name", "tool_call_id", "content":
				var value *string
				if json.Unmarshal(raw, &value) != nil {
					return 0, false
				}
			case "tool_calls":
				if role != "assistant" {
					return 0, false
				}
			default:
				return 0, false
			}
		}
	}
	return RequestedOutput(payload)
}
