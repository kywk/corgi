package corgi

import (
	"encoding/json"
	"math"
)

const UsageURI = "https://corgi.internal/ext/usage/v1"

// TaskUsage is what the Agent reported for the latest attempt. The Gateway does
// not verify it, and the receipt does not cover it. A nil token count was not
// reported. EstimatedCost is a decimal string.
type TaskUsage struct {
	AttemptID, ModelProfile   string
	InputTokens, OutputTokens *int64
	EstimatedCost, Currency   string
}

// ReportedUsage reads the usage record of a Task. It returns nil when the Task
// has no readable record. Absence does not mean that the task was free.
func ReportedUsage(task Object) *TaskUsage {
	metadata, _ := task["metadata"].(map[string]any)
	record, _ := metadata[UsageURI].(map[string]any)
	cost, hasCost := record["estimatedCost"].(string)
	currency, hasCurrency := record["currency"].(string)
	input, inputOK := tokenCount(record["inputTokens"])
	output, outputOK := tokenCount(record["outputTokens"])
	if !hasCost || !hasCurrency || !inputOK || !outputOK {
		return nil
	}
	used := &TaskUsage{InputTokens: input, OutputTokens: output, EstimatedCost: cost, Currency: currency}
	used.AttemptID, _ = record["attemptId"].(string)
	used.ModelProfile, _ = record["modelProfile"].(string)
	return used
}

// tokenCount accepts a missing value, and otherwise only a whole number that the
// decoded type holds exactly.
func tokenCount(value any) (*int64, bool) {
	var count int64
	switch v := value.(type) {
	case nil:
		return nil, true
	case float64:
		if v != math.Trunc(v) || math.Abs(v) > 1<<53-1 {
			return nil, false
		}
		count = int64(v)
	case json.Number:
		n, err := v.Int64()
		if err != nil {
			return nil, false
		}
		count = n
	case int64:
		count = v
	case int:
		count = int64(v)
	default:
		return nil, false
	}
	return &count, count >= 0
}
