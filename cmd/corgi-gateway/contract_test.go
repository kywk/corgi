package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

const contractURL = "urn:corgi:v1"

// wireContract is the published OpenAPI document, indexed by route.
type wireContract struct {
	mux      *http.ServeMux
	compiler *jsonschema.Compiler
	mu       sync.Mutex
	schemas  map[string]*jsonschema.Schema
	ops      map[string]wireOperation
	answered map[string]bool
}

type wireOperation struct {
	id, pointer string
	responses   map[string]struct {
		Ref     string `json:"$ref"`
		Content map[string]any
	}
}

var wire = sync.OnceValues(loadWireContract)

func loadWireContract() (*wireContract, error) {
	raw, err := os.ReadFile("../../contracts/openapi-v1.json")
	if err != nil {
		return nil, err
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	var api struct {
		Paths map[string]map[string]json.RawMessage
	}
	if err = json.Unmarshal(raw, &api); err != nil {
		return nil, err
	}
	c := &wireContract{mux: http.NewServeMux(), compiler: jsonschema.NewCompiler(), schemas: map[string]*jsonschema.Schema{}, ops: map[string]wireOperation{}, answered: map[string]bool{}}
	c.compiler.AssertFormat()
	c.compiler.UseRegexpEngine(compilePattern)
	if err = c.compiler.AddResource(contractURL, doc); err != nil {
		return nil, err
	}
	for path, methods := range api.Paths {
		for method, body := range methods {
			op := wireOperation{pointer: "/paths/" + strings.ReplaceAll(path, "/", "~1") + "/" + method}
			var spec struct {
				OperationID string
				Responses   json.RawMessage
			}
			if json.Unmarshal(body, &spec) != nil || spec.OperationID == "" {
				continue
			}
			if err = json.Unmarshal(spec.Responses, &op.responses); err != nil {
				return nil, err
			}
			op.id = spec.OperationID
			pattern := strings.ToUpper(method) + " " + path
			c.ops[pattern] = op
			c.mux.Handle(pattern, http.NotFoundHandler())
		}
	}
	return c, nil
}

var unicodeEscape = regexp.MustCompile(`\\u([0-9A-Fa-f]{4})`)

// compilePattern accepts the ECMAScript escapes that Go spells differently.
func compilePattern(pattern string) (jsonschema.Regexp, error) {
	return regexp.Compile(unicodeEscape.ReplaceAllString(pattern, `\x{$1}`))
}

// check compares one answer with the documented schema for its status.
func (c *wireContract) check(op wireOperation, status int, media string, body []byte) error {
	key := strconv.Itoa(status)
	documented, ok := op.responses[key]
	if !ok {
		key = key[:1] + "XX"
		if documented, ok = op.responses[key]; !ok {
			return fmt.Errorf("status %d is not documented", status)
		}
	}
	pointer := op.pointer + "/responses/" + key
	if documented.Ref != "" {
		pointer, documented.Content = strings.TrimPrefix(documented.Ref, "#"), map[string]any{"application/problem+json": nil}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if status < 300 {
		c.answered[op.id] = true
	}
	if len(documented.Content) == 0 {
		if len(body) > 0 {
			return fmt.Errorf("status %d has an undocumented body", status)
		}
		return nil
	}
	media, _, _ = strings.Cut(media, ";")
	if _, ok = documented.Content[media]; !ok {
		return fmt.Errorf("media type %q is not documented for status %d", media, status)
	}
	pointer = contractURL + "#" + pointer + "/content/" + strings.ReplaceAll(media, "/", "~1") + "/schema"
	schema, err := c.schemas[pointer], error(nil)
	if schema == nil {
		if schema, err = c.compiler.Compile(pointer); err != nil {
			return err
		}
		c.schemas[pointer] = schema
	}
	value, err := jsonschema.UnmarshalJSON(bytes.NewReader(body))
	if err != nil {
		return err
	}
	return schema.Validate(value)
}

type recordedAnswer struct {
	http.ResponseWriter
	status int
	body   bytes.Buffer
}

func (r *recordedAnswer) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *recordedAnswer) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	r.body.Write(b)
	return r.ResponseWriter.Write(b)
}

func (r *recordedAnswer) plain() ([]byte, error) {
	if r.Header().Get("Content-Encoding") != "gzip" {
		return r.body.Bytes(), nil
	}
	z, err := gzip.NewReader(&r.body)
	if err != nil {
		return nil, err
	}
	return io.ReadAll(z)
}

func (r *recordedAnswer) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// checked fails the test when an answer departs from the published contract.
func checked(t *testing.T, h http.Handler) http.Handler {
	t.Helper()
	c, err := wire()
	if err != nil {
		t.Fatal(err)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, pattern := c.mux.Handler(r)
		op, ok := c.ops[pattern]
		if !ok || r.Method == http.MethodHead {
			h.ServeHTTP(w, r)
			return
		}
		if r.Header.Get("Upgrade") != "" {
			c.mu.Lock()
			c.answered[op.id] = true
			c.mu.Unlock()
			h.ServeHTTP(w, r)
			return
		}
		answer := &recordedAnswer{ResponseWriter: w}
		h.ServeHTTP(answer, r)
		if r.Context().Err() != nil {
			return
		}
		body, err := answer.plain()
		if err == nil {
			err = c.check(op, max(answer.status, http.StatusOK), w.Header().Get("Content-Type"), body)
		}
		if err != nil {
			t.Errorf("%s breaks the contract: %v", op.id, err)
		}
	})
}

// TestMain also requires that the package exercised every operation once, so
// that a response cannot drift from the contract unnoticed.
func TestMain(m *testing.M) {
	code := m.Run()
	partial := func(name string) bool { return flag.Lookup(name).Value.String() != "" }
	database := os.Getenv("GATEWAY_TEST_DATABASE_URL") != "" // Most tests are skipped without it.
	if code == 0 && database && !slices.ContainsFunc([]string{"test.run", "test.skip", "test.list"}, partial) {
		code = missingOperations()
	}
	os.Exit(code)
}

func missingOperations() int {
	c, err := wire()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	missing := []string{}
	for _, op := range c.ops {
		if !c.answered[op.id] {
			missing = append(missing, op.id)
		}
	}
	if len(missing) == 0 {
		return 0
	}
	slices.Sort(missing)
	fmt.Fprintf(os.Stderr, "no test received a successful answer from: %s\n", strings.Join(missing, ", "))
	return 1
}
