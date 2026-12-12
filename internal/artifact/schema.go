package artifact

import (
	"encoding/json"
	"unicode/utf8"

	"github.com/google/jsonschema-go/jsonschema"
)

// ValidateJSON checks a data part against a pre-resolved output schema.
// Validation diagnostics may contain the payload. Never forward them.
func ValidateJSON(schema *jsonschema.Resolved, body []byte) error {
	var value any
	if schema == nil || !utf8.Valid(body) || json.Unmarshal(body, &value) != nil || schema.Validate(value) != nil {
		return ErrInvalid
	}
	return nil
}
