package corgi

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const crRoot = "../../integration/testdata/consumer-registration/"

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
		m := valid(t, ManifestInput{Document: &ManifestDocument{ManifestVersion: "1.0", Project: "erp", Namespace: "erp", Skills: []ManifestResource{{Name: "check", Content: r.Text}}}})
		hash, ok := m.TextSHA256(m.Resources[0])
		if !ok || len(r.Text) != r.UTF8Bytes || hash != r.SHA256 {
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
		hashes[v.ID] = crHash(crEncode(t, v.Input))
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
		got, err := Validate(ManifestInput{Path: crRoot + file})
		want := cases.Manifests[file]
		if err != nil || got.Normalization != cases.Normalization || got.Canonical() != want.Canonical || got.ManifestHash != want.Hash {
			t.Errorf("%s %s %v", file, got.ManifestHash, err)
		}
		if file == "first.json" {
			var doc ManifestDocument
			crLoad(t, file, &doc)
			doc.Skills[1].Content = ""
			doc.Skills[1].File = "skills/check.md"
			for _, in := range []ManifestInput{{Path: crRoot + "first.yaml"}, {Document: &doc, ResourceRoot: crRoot}} {
				loaded, err := Validate(in)
				if err != nil || loaded.Canonical() != want.Canonical || loaded.ManifestHash != want.Hash {
					t.Errorf("first %s %v", loaded.ManifestHash, err)
				}
			}
		}
	}
}

func crValid(t *testing.T, field string, value any) bool {
	t.Helper()
	agent := crObject{"name": "check"}
	doc := crObject{"manifestVersion": "1.0", "project": "erp", "agents": []any{agent}}
	switch field {
	case "contentHash":
		return digestPattern.MatchString(value.(string))
	case "revision", "version":
		agent["requiredSkills"] = []any{crObject{"name": "erp.read", field: value}}
	case "file":
		_, err := Validate(ManifestInput{Document: &ManifestDocument{ManifestVersion: "1.0", Project: "erp", Namespace: "erp", Skills: []ManifestResource{{Name: "check", File: value.(string)}}}, ResourceRoot: crRoot})
		return err == nil
	case "content":
		doc["namespace"] = "erp"
		doc["skills"] = []any{crObject{"name": "check", field: value}}
	case "number":
		agent["inputSchema"] = crObject{"default": value}
	default:
		agent[field] = value
	}
	b, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "test.json")
	if err = os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	_, err = Validate(ManifestInput{Path: path})
	return err == nil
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
		if crValid(t, c.Field, c.Value) != c.Valid {
			t.Errorf("field %v", c)
		}
	}
	for k, n := range map[string]int{"agents": 100, "skills": 200, "harnesses": 50, "contentBytes": 32 << 10, "manifestBytes": 2 << 20, "pendingRevisions": 5, "pendingItems": 500} {
		if !slices.Equal(checks.Limits[k], []int{n, n + 1}) {
			t.Errorf("limit %s", k)
		}
	}
}
