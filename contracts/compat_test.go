package contracts

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// object is a JSON object of an OpenAPI document.
type object = map[string]any

// direction states who has to accept the changed schema.
type direction int

const (
	request  direction = iota // Existing callers send what the baseline allowed.
	response                  // Existing callers read what the baseline promised.
)

// comparison collects the changes that would break a v1 consumer.
type comparison struct {
	before, after object
	problems      []string
	visited       map[string]bool
}

// breaking lists every incompatible change between two OpenAPI documents.
func breaking(before, after object) []string {
	c := comparison{before: before, after: after, visited: map[string]bool{}}
	c.paths()
	slices.Sort(c.problems)
	return slices.Compact(c.problems)
}

func (c *comparison) report(at, format string, args ...any) {
	c.problems = append(c.problems, at+": "+fmt.Sprintf(format, args...))
}

func child(o object, key string) object {
	v, _ := o[key].(object)
	return v
}

func strs(v any) []string {
	out := []string{}
	switch v := v.(type) {
	case string:
		out = append(out, v)
	case []any:
		for _, item := range v {
			out = append(out, fmt.Sprint(item))
		}
	}
	return out
}

func resolve(doc, v object) object {
	for {
		ref, ok := v["$ref"].(string)
		if !ok {
			return v
		}
		v = doc
		for _, key := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
			v = child(v, key)
		}
	}
}

func (c *comparison) paths() {
	for path, item := range child(c.before, "paths") {
		for method, op := range item.(object) {
			old, ok := op.(object)
			if !ok || old["operationId"] == nil {
				continue
			}
			now := child(child(child(c.after, "paths"), path), method)
			if now == nil {
				c.report(strings.ToUpper(method)+" "+path, "operation removed")
				continue
			}
			c.operation(fmt.Sprint(old["operationId"]), old, now)
		}
	}
}

func (c *comparison) operation(at string, old, now object) {
	for _, key := range []string{"operationId", "security"} {
		if !reflect.DeepEqual(old[key], now[key]) {
			c.report(at, "%s changed", key)
		}
	}
	c.parameters(at, old, now)
	c.body(at, resolve(c.before, child(old, "requestBody")), resolve(c.after, child(now, "requestBody")))
	c.responses(at, child(old, "responses"), child(now, "responses"))
}

func parameters(doc, op object) map[string]object {
	out := map[string]object{}
	list, _ := op["parameters"].([]any)
	for _, item := range list {
		p := resolve(doc, item.(object))
		out[fmt.Sprintf("%v %v", p["in"], p["name"])] = p
	}
	return out
}

func (c *comparison) parameters(at string, old, now object) {
	before, after := parameters(c.before, old), parameters(c.after, now)
	for name, p := range before {
		next, ok := after[name]
		if !ok {
			c.report(at, "parameter %s removed", name)
			continue
		}
		if next["required"] == true && p["required"] != true {
			c.report(at, "parameter %s became required", name)
		}
		c.schema(at+" "+name, request, child(p, "schema"), child(next, "schema"))
	}
	for name, p := range after {
		if _, known := before[name]; !known && p["required"] == true {
			c.report(at, "new parameter %s is required", name)
		}
	}
}

func (c *comparison) body(at string, old, now object) {
	if now["required"] == true && old["required"] != true {
		c.report(at, "request body became required")
	}
	c.content(at+" body", request, child(old, "content"), child(now, "content"))
}

func (c *comparison) responses(at string, old, now object) {
	for status, r := range old {
		next := child(now, status)
		if next == nil {
			c.report(at, "response %s removed", status)
			continue
		}
		c.content(at+" "+status, response, child(resolve(c.before, r.(object)), "content"), child(resolve(c.after, next), "content"))
	}
	for status := range now {
		if old[status] == nil && (status[0] == '2' || status[0] == '3') {
			c.report(at, "new success response %s", status)
		}
	}
}

func (c *comparison) content(at string, d direction, old, now object) {
	for media, v := range old {
		next := child(now, media)
		if next == nil {
			c.report(at, "media type %s removed", media)
			continue
		}
		c.schema(at, d, child(v.(object), "schema"), child(next, "schema"))
	}
	if d == response && len(old) == 0 && len(now) > 0 {
		c.report(at, "gained a body")
	}
}

func (c *comparison) schema(at string, d direction, old, now object) {
	// A pair of references is compared once, which also ends recursion.
	if a, b := old["$ref"], now["$ref"]; a != nil && b != nil {
		pair := fmt.Sprint(d, a, b)
		if c.visited[pair] {
			return
		}
		c.visited[pair] = true
	}
	old, now = resolve(c.before, old), resolve(c.after, now)
	c.types(at, d, old, now)
	c.values(at, d, old, now)
	c.limits(at, d, old, now)
	c.properties(at, d, old, now)
	if a, b := child(old, "items"), child(now, "items"); a != nil && b != nil {
		c.schema(at+"[]", d, a, b)
	}
	c.combined(at, d, old, now)
}

// combined compares alternatives by position. Appending one only widens a
// request, while consumers of a response ignore alternatives they do not know.
func (c *comparison) combined(at string, d direction, old, now object) {
	for _, key := range []string{"allOf", "anyOf", "oneOf"} {
		a, _ := old[key].([]any)
		b, _ := now[key].([]any)
		if len(b) < len(a) || len(b) > len(a) && (key == "allOf" || len(a) == 0) {
			c.report(at, "%s changed", key)
			continue
		}
		for i := range a {
			c.schema(fmt.Sprintf("%s %s[%d]", at, key, i), d, a[i].(object), b[i].(object))
		}
	}
}

func subset(a, b []string) bool {
	return !slices.ContainsFunc(a, func(s string) bool { return !slices.Contains(b, s) })
}

func (c *comparison) types(at string, d direction, old, now object) {
	a, b := strs(old["type"]), strs(now["type"])
	if d == response {
		a, b = b, a
	}
	// The accepting schema permits integers wherever it allows numbers.
	if slices.Contains(b, "number") {
		b = append(b, "integer")
	}
	// No type means any type.
	if len(b) > 0 && (len(a) == 0 || !subset(a, b)) {
		c.report(at, "type %v became %v", old["type"], now["type"])
	}
}

func (c *comparison) values(at string, d direction, old, now object) {
	for _, key := range []string{"const", "default"} {
		if !reflect.DeepEqual(old[key], now[key]) {
			c.report(at, "%s changed", key)
		}
	}
	a, b := strs(old["enum"]), strs(now["enum"])
	switch {
	case d == request && len(b) > 0 && (len(a) == 0 || !subset(a, b)):
		c.report(at, "accepts fewer values")
	case d == response && len(a) > 0 && len(b) == 0:
		c.report(at, "no longer lists its values")
	}
}

// limits compares keywords that restrict a value. A request may only lose
// restrictions and a response may only gain them.
func (c *comparison) limits(at string, d direction, old, now object) {
	if d == response {
		old, now = now, old
	}
	for _, key := range []string{"pattern", "format", "multipleOf"} {
		if now[key] != nil && !reflect.DeepEqual(old[key], now[key]) {
			c.report(at, "%s changed", key)
		}
	}
	if now["uniqueItems"] == true && old["uniqueItems"] != true {
		c.report(at, "uniqueItems changed")
	}
	for key, sign := range map[string]float64{
		"minLength": 1, "minimum": 1, "exclusiveMinimum": 1, "minItems": 1, "minProperties": 1,
		"maxLength": -1, "maximum": -1, "exclusiveMaximum": -1, "maxItems": -1, "maxProperties": -1,
	} {
		limit, limited := now[key].(float64)
		if previous, had := old[key].(float64); limited && (!had || limit*sign > previous*sign) {
			c.report(at, "%s changed", key)
		}
	}
}

func (c *comparison) properties(at string, d direction, old, now object) {
	before, after := child(old, "properties"), child(now, "properties")
	for name, v := range before {
		next := child(after, name)
		if next == nil {
			if d == response || now["additionalProperties"] == false {
				c.report(at, "property %s removed", name)
			}
			continue
		}
		c.schema(at+"."+name, d, v.(object), next)
	}
	required, still := strs(old["required"]), strs(now["required"])
	if d == request {
		required, still = still, required
	}
	for _, name := range required {
		if !slices.Contains(still, name) {
			c.report(at, "property %s changed whether it is required", name)
		}
	}
	if d == request && now["additionalProperties"] == false && old["additionalProperties"] != false && old["type"] == "object" {
		c.report(at, "rejects additional properties")
	}
}

func clone(o object) object {
	raw, err := json.Marshal(o)
	if err != nil {
		panic(err)
	}
	var out object
	if err = json.Unmarshal(raw, &out); err != nil {
		panic(err)
	}
	return out
}

func TestNumericTypeCompatibility(t *testing.T) {
	for _, tc := range []struct {
		dir      direction
		old, now string
		breaks   bool
	}{
		{response, "number", "number", false},
		{response, "number", "integer", false},
		{response, "integer", "number", true},
		{request, "integer", "number", false},
		{request, "number", "integer", true},
	} {
		var c comparison
		c.types("value", tc.dir, object{"type": tc.old}, object{"type": tc.now})
		if (len(c.problems) > 0) != tc.breaks {
			t.Errorf("response=%t, %s to %s: want breaking=%t, got %v", tc.dir == response, tc.old, tc.now, tc.breaks, c.problems)
		}
	}
}
