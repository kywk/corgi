package runtime

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var httpFieldToken = regexp.MustCompile(`^[a-zA-Z0-9!#$%&'*+.^_\x60|~-]+$`)

type mcpHeaderBinding struct {
	path []string
	kind string
}

type mcpHeaderBindings map[string]mcpHeaderBinding

func parseMCPHeaderBindings(schema json.RawMessage) (mcpHeaderBindings, error) {
	var document map[string]any
	decoder := json.NewDecoder(bytes.NewReader(schema))
	decoder.UseNumber()
	if err := decoder.Decode(&document); err != nil {
		return nil, err
	}
	bindings := make(mcpHeaderBindings)
	err := collectMCPHeaderBindings(document, []string{}, bindings)
	return bindings, err
}

// A nil path denotes a subschema that isn't reachable through properties.
func collectMCPHeaderBindings(schema any, path []string, bindings mcpHeaderBindings) error {
	switch node := schema.(type) {
	case []any:
		for _, child := range node {
			if err := collectMCPHeaderBindings(child, nil, bindings); err != nil {
				return err
			}
		}
	case map[string]any:
		if annotation, exists := node["x-mcp-header"]; exists {
			name, _ := annotation.(string)
			kind, _ := node["type"].(string)
			if len(path) == 0 || !httpFieldToken.MatchString(name) || (kind != "string" && kind != "integer" && kind != "boolean") {
				return errors.New("invalid x-mcp-header annotation")
			}
			header := http.CanonicalHeaderKey("Mcp-Param-" + name)
			if _, exists := bindings[header]; exists {
				return errors.New("duplicate x-mcp-header annotation")
			}
			bindings[header] = mcpHeaderBinding{slices.Clone(path), kind}
		}
		for keyword, child := range node {
			switch keyword {
			case "properties", "patternProperties", "$defs", "definitions", "dependentSchemas", "dependencies":
				properties, _ := child.(map[string]any)
				for property, value := range properties {
					var next []string
					if keyword == "properties" && path != nil {
						next = append(path, property)
					}
					if err := collectMCPHeaderBindings(value, next, bindings); err != nil {
						return err
					}
				}
			case "allOf", "anyOf", "oneOf", "not", "if", "then", "else", "items", "prefixItems", "contains", "propertyNames",
				"additionalProperties", "additionalItems", "unevaluatedProperties", "unevaluatedItems", "contentSchema":
				if err := collectMCPHeaderBindings(child, nil, bindings); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (bindings mcpHeaderBindings) argumentHeaders(arguments map[string]any) (http.Header, error) {
	if len(bindings) == 0 {
		return nil, nil
	}
	headers := make(http.Header, len(bindings))
	for header, binding := range bindings {
		var value any = arguments
		for _, part := range binding.path {
			object, _ := value.(map[string]any)
			value = object[part]
		}
		if value == nil {
			continue
		}
		encoded, ok := mcpHeaderArgument(value, binding.kind)
		if !ok {
			return nil, errors.New("invalid value for MCP parameter header")
		}
		headers.Set(header, encoded)
	}
	return headers, nil
}

func mcpHeaderArgument(value any, kind string) (string, bool) {
	switch value := value.(type) {
	case string:
		return encodeMCPHeader(value), kind == "string"
	case bool:
		return strconv.FormatBool(value), kind == "boolean"
	case json.Number:
		const maxSafeInteger = 1<<53 - 1
		if kind == "integer" {
			// Decimal and exponent forms can also denote integers. Check exactly
			// before converting the header value to a base-10 integer.
			number, ok := new(big.Rat).SetString(value.String())
			if ok && number.IsInt() && number.Num().IsInt64() {
				n := number.Num().Int64()
				if n >= -maxSafeInteger && n <= maxSafeInteger {
					return strconv.FormatInt(n, 10), true
				}
			}
		}
	}
	return "", false
}

func encodeMCPHeader(value string) string {
	const prefix, suffix = "=?base64?", "?="
	if value == "" || strings.Trim(value, " \t") != value ||
		(strings.HasPrefix(value, prefix) && strings.HasSuffix(value, suffix)) ||
		strings.ContainsFunc(value, func(ch rune) bool { return ch != '\t' && (ch < ' ' || ch > '~') }) {
		return prefix + base64.StdEncoding.EncodeToString([]byte(value)) + suffix
	}
	return value
}
