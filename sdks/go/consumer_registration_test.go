package corgi

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const crRoot = "../../integration/testdata/consumer-registration/"

type crObject = map[string]any

func crRead(t *testing.T, file string) []byte {
	t.Helper()
	b, err := os.ReadFile(crRoot + file)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func crLoad(t *testing.T, file string, out any) {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(string(crRead(t, file))))
	decoder.UseNumber()
	if err := decoder.Decode(out); err != nil {
		t.Fatal(err)
	}
}

func crHash(s string) string { return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(s))) }

func crQuote(s string) string {
	// JSON marshaling escapes HTML and line separators even where literal UTF-8 is shorter.
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		if r < 32 || r == '"' || r == '\\' {
			enc, _ := json.Marshal(string(r))
			b.Write(enc[1 : len(enc)-1])
		} else {
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func crCanonical(v any, key string, schema bool) (string, error) {
	schema = schema || key == "inputSchema" || key == "outputSchema" || key == "parameters"
	switch x := v.(type) {
	case crObject:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for i, k := range keys {
			value, err := crCanonical(x[k], k, schema)
			if err != nil {
				return "", err
			}
			keys[i] = crQuote(k) + ":" + value
		}
		return "{" + strings.Join(keys, ",") + "}", nil
	case []any:
		items := make([]string, len(x))
		for i, item := range x {
			value, err := crCanonical(item, "", schema)
			if err != nil {
				return "", err
			}
			items[i] = value
		}
		if !schema {
			switch key {
			case "agents", "resources", "requiredSkills", "optionalSkills", "requiredTools", "requiredCapabilities", "skills", "members":
				slices.Sort(items)
			}
		}
		return "[" + strings.Join(items, ",") + "]", nil
	case string:
		return crQuote(x), nil
	case json.Number:
		n, ok := new(big.Rat).SetString(x.String())
		if !ok || new(big.Rat).Abs(n).Cmp(big.NewRat(9007199254740991, 1)) > 0 || new(big.Int).Mod(big.NewInt(1000000), n.Denom()).Sign() != 0 {
			return "", fmt.Errorf("invalid number %s", x)
		}
		return strings.TrimSuffix(strings.TrimRight(n.FloatString(6), "0"), "."), nil
	case bool:
		return fmt.Sprint(x), nil
	case nil:
		if schema {
			return "null", nil
		}
	}
	return "", fmt.Errorf("invalid %s: %v", key, v)
}

func crEncode(t *testing.T, v any) string {
	t.Helper()
	s, err := crCanonical(v, "", false)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestConsumerRegistrationDigests(t *testing.T) {
	var texts []struct {
		Text, SHA256 string
		UTF8Bytes    int
	}
	crLoad(t, "hash.json", &texts)
	if len(texts) != 5 {
		t.Fatal("text count")
	}
	for _, r := range texts {
		if len(r.Text) != r.UTF8Bytes || crHash(r.Text) != "sha256:"+r.SHA256 {
			t.Errorf("text %q", r.Text)
		}
	}
	type vector struct {
		ID, Canonical, Hash string
		Input               any
	}
	var cases struct {
		Normalization string
		Manifests     map[string]vector
		Vectors       []vector
	}
	crLoad(t, "cases.json", &cases)
	if cases.Normalization != "cr-json-1" || len(cases.Vectors) != 14 {
		t.Fatal("vector set")
	}
	verify := func(id string, v any, want vector) {
		t.Helper()
		actual := crEncode(t, v)
		if actual != want.Canonical || crHash(actual) != want.Hash {
			t.Errorf("%s: %s %s", id, actual, crHash(actual))
		}
	}
	for _, r := range cases.Vectors {
		verify(r.ID, r.Input, r)
	}
	var competition struct {
		Submissions       []struct{ Version, Vector string }
		UniqueRevisions   int
		AmbiguousVersions []string
	}
	crLoad(t, "competition.json", &competition)
	hashes := map[string]string{}
	for _, v := range cases.Vectors {
		hashes[v.ID] = v.Hash
	}
	revisions := map[string]bool{}
	labels := map[string]string{}
	ambiguous := map[string]bool{}
	for _, item := range competition.Submissions {
		hash, ok := hashes[item.Vector]
		if !ok {
			t.Fatal(item.Vector)
		}
		revisions[hash] = true
		if old, ok := labels[item.Version]; ok && old != hash {
			ambiguous[item.Version] = true
		}
		labels[item.Version] = hash
	}
	if len(revisions) != competition.UniqueRevisions || len(ambiguous) != len(competition.AmbiguousVersions) {
		t.Fatal("revision counts")
	}
	for _, label := range competition.AmbiguousVersions {
		if !ambiguous[label] {
			t.Fatal(label)
		}
	}

	var consumer crObject
	for _, file := range []string{"first.json", "export.json", "development.json"} {
		var m crObject
		crLoad(t, file, &m)
		if file == "export.json" {
			if _, ok := m["skills"]; ok {
				t.Fatal("consumer content")
			}
			crLoad(t, file, &consumer)
		}
		if file == "development.json" {
			consumer["namespace"] = "erp"
			consumer["skills"] = []any{crObject{"name": "check", "content": string(crRead(t, "skills/check.md"))}}
			if !reflect.DeepEqual(m, consumer) {
				t.Fatal("development export")
			}
		}
		for _, item := range m["agents"].([]any) {
			a := item.(crObject)
			if _, ok := a["required"]; !ok {
				a["required"] = true
			}
		}
		resources := []any{}
		skills, _ := m["skills"].([]any)
		for _, item := range skills {
			s := item.(crObject)
			hash := crHash(crEncode(t, crObject{"content": s["content"]}))
			resources = append(resources, crObject{"kind": "skill", "name": m["namespace"].(string) + "." + s["name"].(string), "contentHash": hash})
		}
		verify(file, crObject{"manifestVersion": m["manifestVersion"], "project": m["project"], "agents": m["agents"], "resources": resources}, cases.Manifests[file])
	}
}

func crValid(field string, value any) bool {
	switch field {
	case "version":
		return regexp.MustCompile("^\\^?(0|[1-9][0-9]*)\\.(0|[1-9][0-9]*)\\.(0|[1-9][0-9]*)$").MatchString(value.(string))
	case "file":
		return regexp.MustCompile("^skills/[a-z-]+\\.md$").MatchString(value.(string))
	case "contentHash":
		return regexp.MustCompile("^sha256:[0-9a-f]{64}$").MatchString(value.(string))
	case "revision":
		n, err := value.(json.Number).Int64()
		return err == nil && n > 0 && n <= 9007199254740991
	case "number", "content", "outputSchema":
		_, err := crCanonical(value, field, false)
		return err == nil
	}
	return false
}

func TestConsumerRegistrationChecks(t *testing.T) {
	var checks struct {
		Sources []struct {
			Source            string
			AllowDiscover     bool
			Visible, Declared crObject
			Expect            any
		}
		Scope []struct {
			Client, Project, Expect string
			Exportable              []string
		}
		Fields []struct {
			Field string
			Value any
			Valid bool
		}
		Limits map[string][]int
	}
	crLoad(t, "checks.json", &checks)
	if len(checks.Sources) != 6 || len(checks.Scope) != 4 || len(checks.Fields) != 22 {
		t.Fatal("incomplete checks")
	}
	for _, c := range checks.Sources {
		result := c.Visible
		if c.Source == "manifest" {
			result = crObject{}
		}
		var actual any = result
		if c.Source != "manifest" && !c.AllowDiscover {
			actual = "forbidden"
		} else if c.Source != "discover" {
			for name, revision := range c.Declared {
				if old, ok := result[name]; ok && old != revision {
					actual = "conflict"
				}
				result[name] = revision
			}
		}
		if !reflect.DeepEqual(actual, c.Expect) {
			t.Errorf("%s: %v", c.Source, actual)
		}
	}
	var dev struct {
		AccessClient string
		Project      struct{ Slug string }
		Skills       []struct{ Name string }
	}
	crLoad(t, "development.json", &dev)
	for _, c := range checks.Scope {
		actual := "ok"
		for _, s := range dev.Skills {
			if !slices.Contains(c.Exportable, s.Name) {
				actual = "forbidden"
			}
		}
		if c.Project != dev.Project.Slug {
			actual = "forbidden"
		}
		if c.Client != dev.AccessClient {
			actual = "access_client_mismatch"
		}
		if actual != c.Expect {
			t.Errorf("scope %v: %s", c, actual)
		}
	}
	for _, c := range checks.Fields {
		if crValid(c.Field, c.Value) != c.Valid {
			t.Errorf("field %v", c)
		}
	}
	for k, n := range map[string]int{"agents": 100, "skills": 200, "harnesses": 50, "contentBytes": 32 << 10, "manifestBytes": 2 << 20, "pendingRevisions": 5, "pendingItems": 500} {
		if !slices.Equal(checks.Limits[k], []int{n, n + 1}) {
			t.Errorf("limit %s", k)
		}
	}
}
