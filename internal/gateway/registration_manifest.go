package gateway

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"io"
	"maps"
	"mime"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// Reject external references even in schema branches that are never compiled.
func localRefs(v any) bool {
	switch x := v.(type) {
	case crObject:
		for k, v := range x {
			s, isString := v.(string)
			switch k {
			case "$ref", "$dynamicRef", "$recursiveRef":
				if isString && !strings.HasPrefix(s, "#") {
					return false
				}
			case "$schema":
				if isString && strings.TrimSuffix(s, "#") != "https://json-schema.org/draft/2020-12/schema" {
					return false
				}
			}
			if !localRefs(v) {
				return false
			}
		}
	case []any:
		for _, v := range x {
			if !localRefs(v) {
				return false
			}
		}
	}
	return true
}

func array(m crObject, key string) []any { a, _ := m[key].([]any); return a }

// Normalize numbers before handing them to a general schema compiler. Record
// the byte delta so the compact pre-normalization limit is still enforced.
func numbers(v any) (any, int, error) {
	delta := 0
	switch x := v.(type) {
	case crObject:
		for k, item := range x {
			if k == "<<" || strings.ContainsRune(k, 0) {
				return nil, 0, errManifest
			}
			n, d, e := numbers(item)
			if e != nil {
				return nil, 0, e
			}
			x[k] = n
			delta += d
		}
	case []any:
		for i, item := range x {
			n, d, e := numbers(item)
			if e != nil {
				return nil, 0, e
			}
			x[i] = n
			delta += d
		}
	case string:
		if strings.ContainsRune(x, 0) || keyLeakSourceCredential.MatchString(x) || unsafeRegistration.MatchString(x) {
			return nil, 0, errManifest
		}
	case json.Number:
		s, e := decimal(x)
		return json.Number(s), len(x) - len(s), e
	}
	return v, delta, nil
}

type resourceKey struct{ kind, name string }

func normalizeItem(item crObject) ([]resourceKey, error) {
	for _, field := range []string{"inputSchema", "outputSchema", "parameters"} {
		if doc, ok := item[field]; ok {
			if !localRefs(doc) {
				return nil, invalid("only local schema references are allowed")
			}
			if _, e := compileOffline(doc); e != nil {
				return nil, invalid("invalid " + field)
			}
		}
	}
	seen := map[resourceKey]bool{}
	var deps []resourceKey
	for _, field := range []string{"requiredSkills", "optionalSkills", "harnesses"} {
		kind := "skill"
		if field == "harnesses" {
			kind = "harness"
		}
		refs := array(item, field)
		for i, r := range refs {
			name, _ := r.(string)
			if ref, ok := r.(crObject); ok {
				name, _ = ref["name"].(string)
				if len(ref) == 1 {
					refs[i] = name
				}
			}
			if !strings.Contains(name, ".") {
				return nil, invalid("Invalid reference")
			}
			key := resourceKey{kind, name}
			if seen[key] {
				return nil, invalid("duplicate resource reference")
			}
			seen[key] = true
			deps = append(deps, key)
		}
	}
	return deps, nil
}

func cyclic(graph map[resourceKey][]resourceKey) bool {
	state := map[resourceKey]int{}
	var visit func(resourceKey) bool
	visit = func(k resourceKey) bool {
		if state[k] != 0 {
			return state[k] == 1
		}
		state[k] = 1
		for _, next := range graph[k] {
			if visit(next) {
				return true
			}
		}
		state[k] = 2
		return false
	}
	for k := range graph {
		if visit(k) {
			return true
		}
	}
	return false
}

func pairedSurrogates(b []byte) bool {
	for i := 0; i < len(b); i++ {
		if b[i] != '\\' {
			continue
		}
		i++
		if b[i] != 'u' {
			continue
		}
		n, _ := strconv.ParseUint(string(b[i+1:i+5]), 16, 16)
		i += 4
		if n < 0xd800 || n > 0xdfff {
			continue
		}
		if n >= 0xdc00 || i+6 >= len(b) || string(b[i+1:i+3]) != "\\u" {
			return false
		}
		n, _ = strconv.ParseUint(string(b[i+3:i+7]), 16, 16)
		i += 6
		if n < 0xdc00 || n > 0xdfff {
			return false
		}
	}
	return true
}

func jsonTree(d *json.Decoder, depth int) (any, error) {
	if depth > 512 {
		return nil, errManifest
	}
	t, e := d.Token()
	if e != nil {
		return nil, e
	}
	switch t {
	case json.Delim('{'):
		m := crObject{}
		for d.More() {
			k, e := d.Token()
			if e != nil {
				return nil, e
			}
			key := k.(string)
			if _, ok := m[key]; ok || key == "<<" {
				return nil, errManifest
			}
			x, e := jsonTree(d, depth+1)
			if e != nil {
				return nil, e
			}
			m[key] = x
		}
		_, e = d.Token()
		return m, e
	case json.Delim('['):
		a := []any{}
		for d.More() {
			x, e := jsonTree(d, depth+1)
			if e != nil {
				return nil, e
			}
			a = append(a, x)
		}
		_, e = d.Token()
		return a, e
	}
	return t, nil
}

const manifestBytes = 2 << 20

// Registration request schemas and public Binding, extracted from OpenAPI.
// The contract test compares the transitive definitions to prevent drift.
//
//go:embed registration_schema.json
var registrationSchema []byte

var registrationSchemas = sync.OnceValues(func() (map[string]*jsonschema.Schema, error) {
	var defs crObject
	if err := json.Unmarshal(registrationSchema, &defs); err != nil {
		return nil, err
	}
	out := map[string]*jsonschema.Schema{}
	for _, name := range []string{"Handshake", "Register", "Query", "Digest", "Retirement", "Binding", "Preview", "Trial", "Decisions", "BindingAction", "Action", "Export", "ExportResult", "State", "Queue", "Review", "Candidates", "Effect", "Evidence", "Registration"} {
		s, err := compileOffline(crObject{"$defs": defs, "$ref": "#/$defs/" + name})
		if err != nil {
			return nil, err
		}
		out[name] = s
	}
	return out, nil
})
var (
	errRegistrationSize    = &apiError{413, "payload_too_large", "Manifest exceeds registration limits"}
	errRegistrationHash    = &apiError{400, "hash_mismatch", "Declaration digest mismatch"}
	errRegistrationVersion = &apiError{400, "unsupported_version", "Expected version 1.0"}
	errRegistrationDenied  = &apiError{403, "permission_denied", "Action not granted"}
	errClientMismatch      = &apiError{403, "access_client_mismatch", "Access Client mismatch"}
)

func registrationInput(r *http.Request, kind string) (crObject, error) {
	typ, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if typ != "application/json" || r.URL.RawQuery != "" || r.Body == nil {
		return nil, invalid("Expected JSON request")
	}
	b, e := io.ReadAll(io.LimitReader(r.Body, 4<<20+1))
	if len(b) > 4<<20 {
		return nil, errRegistrationSize
	}
	if e != nil || !utf8.Valid(b) || !json.Valid(b) || !pairedSurrogates(b) {
		return nil, invalid("Invalid JSON")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	v, e := jsonTree(d, 0)
	m, ok := v.(crObject)
	if e != nil || !ok {
		return nil, invalid("Invalid request object")
	}
	_, delta, e := numbers(m)
	if e != nil {
		return nil, invalid("Invalid or prohibited value")
	}
	if ver, ok := m["protocolVersion"]; ok && ver != "1.0" {
		return nil, errRegistrationVersion
	}
	projects := array(m, "projects")
	if kind == "Register" {
		projects = []any{m}
	}
	for _, raw := range projects {
		p, _ := raw.(crObject)
		if ver, ok := p["manifestVersion"]; ok && ver != "1.0" {
			return nil, errRegistrationVersion
		}
		counts := map[string]int{}
		for _, v := range array(p, "resources") {
			x, _ := v.(crObject)
			k, _ := x["kind"].(string)
			counts[k]++
			if body, _ := x["content"].(string); len(body) > 32768 {
				return nil, errRegistrationSize
			}
		}
		if len(array(p, "agents")) > 100 || counts["skill"] > 200 || counts["harness"] > 50 {
			return nil, errRegistrationSize
		}
	}
	schemas, e := registrationSchemas()
	if e != nil {
		return nil, e
	}
	if schemas[kind].Validate(m) != nil {
		return nil, invalid("Invalid " + kind + " fields")
	}
	if kind == "Register" {
		if err := checkDeclarationSize(m, delta); err != nil {
			return nil, err
		}
	}
	return m, nil
}

// Reconstruct the local document without the wire-only index keys. Measure
// both submitted and normalized forms, including hydrated resource bodies.
func checkDeclarationSize(m crObject, delta int) error {
	project := m["project"]
	if project == nil {
		project = m["ref"]
	}
	doc := crObject{"manifestVersion": "1.0", "project": project}
	if id, ok := m["accessClient"]; ok {
		doc["accessClient"] = id
	}
	for _, v := range array(m, "agents") {
		doc["agents"] = append(array(doc, "agents"), without(v.(crObject), "requirementHash"))
	}
	for _, v := range array(m, "resources") {
		r := v.(crObject)
		name := regString(r, "name")
		ns := namespaceOf(name)
		doc["namespace"] = ns
		def := without(r, "kind", "contentHash")
		def["name"] = name[len(ns)+1:]
		field := "skills"
		if r["kind"] == "harness" {
			field = "harnesses"
		}
		doc[field] = append(array(doc, field), def)
	}
	s, err := encodeManifest(doc, "", false, false)
	if err != nil {
		return invalid("Invalid declaration")
	}
	if len(s)+delta > manifestBytes {
		return errRegistrationSize
	}
	return nil
}

var unsafeRegistration = regexp.MustCompile(`(?im)(^\s*#!|<script\b|-----BEGIN [A-Z ]*PRIVATE KEY-----|\b(?:password|api[_-]?key|secret|access[_-]?token)\s*[:=]\s*\S+|\bBearer\s+[A-Za-z0-9_.-]{10,}|https?://(?:localhost|127\.|10\.|192\.168\.|172\.(?:1[6-9]|2[0-9]|3[01])\.|\[::1\])|^\s*(?:import (?:os|subprocess)\b|from subprocess |function\s+\w+\s*\(|package main\b))`)

func regString(m crObject, key string) string { s, _ := m[key].(string); return s }
func regDigest(v any) string {
	s, err := crCanonical(v, "", false)
	if err != nil {
		return ""
	}
	return crHash(s)
}
func without(m crObject, keys ...string) crObject {
	out := maps.Clone(m)
	for _, k := range keys {
		delete(out, k)
	}
	return out
}
func regIndex(r crObject) crObject {
	return crObject{"name": r["name"], "kind": r["kind"], "contentHash": r["contentHash"]}
}
func namespaceOf(name string) string { return name[:strings.LastIndexByte(name, '.')] }

// Validate both the transport index and the expanded declaration. Hydrated
// resources are checked a second time after resolving authorized references.
func checkRegistration(m crObject) error {
	project := m["project"]
	if project == nil {
		project = m["ref"]
	}
	agents, indices := []any{}, []any{}
	graph := map[resourceKey][]resourceKey{}
	var namespace string
	for _, raw := range array(m, "agents") {
		a := raw.(crObject)
		key := resourceKey{"agent", regString(a, "name")}
		if _, ok := graph[key]; ok {
			return invalid("Duplicate agent")
		}
		if _, ok := a["required"]; !ok {
			a["required"] = true
		}
		deps, e := normalizeItem(a)
		if e != nil {
			return e
		}
		graph[key] = deps
		demand := without(a, "requirementHash")
		if regDigest(demand) != a["requirementHash"] {
			return errRegistrationHash
		}
		agents = append(agents, demand)
	}
	for _, raw := range array(m, "resources") {
		r := raw.(crObject)
		k := resourceKey{regString(r, "kind"), regString(r, "name")}
		ns := namespaceOf(k.name)
		if namespace != "" && namespace != ns {
			return invalid("Expected one local namespace")
		}
		switch strings.SplitN(ns, ".", 2)[0] {
		case "corgi", "platform", "system":
			return invalid("Reserved namespace")
		}
		namespace = ns
		if _, ok := graph[k]; ok {
			return invalid("Duplicate resource")
		}
		deps, e := normalizeItem(r)
		if e != nil {
			return e
		}
		graph[k] = deps
		if content, ok := r["content"].(string); ok {
			if len(content) > 32768 {
				return errRegistrationSize
			}
			if unsafeRegistration.MatchString(content) {
				return invalid("Prohibited resource content")
			}
			if regDigest(without(r, "name", "version", "kind", "contentHash")) != r["contentHash"] {
				return errRegistrationHash
			}
		}
		indices = append(indices, regIndex(r))
	}
	if cyclic(graph) {
		return invalid("Cyclic dependencies")
	}
	if regDigest(crObject{"manifestVersion": "1.0", "project": project, "agents": agents, "resources": indices}) != m["manifestHash"] {
		return errRegistrationHash
	}
	return checkDeclarationSize(m, 0)
}

func compileOffline(doc any) (*jsonschema.Schema, error) {
	const loc = "https://manifest.invalid/document"
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.UseLoader(jsonschema.SchemeURLLoader{})
	if err := c.AddResource(loc, doc); err != nil {
		return nil, err
	}
	return c.Compile(loc)
}
