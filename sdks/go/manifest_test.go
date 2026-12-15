package corgi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func ExampleValidate() {
	m, err := Validate(ManifestInput{Document: &ManifestDocument{
		ManifestVersion: "1.0", Project: "accounting", Namespace: "erp",
		Skills: []ManifestResource{{Name: "check", Content: "檢查必填欄位。"}},
	}})
	if err != nil {
		panic(err)
	}
	fmt.Println(m.ManifestHash)
	// Output: sha256:57384448fe44e50737395e3cffa13fa70d15034e121b4cfdc3ab085673b767f7
}

func manifestFile(t *testing.T, dir, name, text string) ManifestInput {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	return ManifestInput{Path: p}
}

func valid(t *testing.T, in ManifestInput) Manifest {
	t.Helper()
	m, err := Validate(in)
	if err != nil {
		t.Fatal(err)
	}
	return m
}
func invalid(t *testing.T, in ManifestInput) {
	t.Helper()
	_, err := Validate(in)
	var sdk *SDKError
	if !errors.As(err, &sdk) || sdk.Category != "ConfigurationError" || sdk.Retryable || strings.Contains(err.Error(), "private") {
		t.Fatalf("expected safe configuration error, got %v", err)
	}
}

func TestManifestSchemaParity(t *testing.T) {
	b, e := os.ReadFile("../../contracts/consumer-manifest.schema.json")
	if e != nil || !bytes.Equal(manifestSchemaData, b) {
		t.Fatal("embedded manifest schema drift", e)
	}
}

func TestManifestStrict(t *testing.T) {
	dir := t.TempDir()
	const start = `{"manifestVersion":"1.0","project":"erp",`
	for _, bad := range []string{
		`"project":"erp"`, `"pro\u006aect":"erp"`, `"Project":"erp"`, `"namespace":"system.test"`,
		`"agents":[{"name":"test","required":null}]`, `"agents":[{"name":"test","bindingId":"bind_x"}]`,
		`"agents":[{"name":"test","bindingId":"bind_x","bindingRevision":1,"preferredAgent":"a"}]`,
		`"agents":[{"name":"a"},{"name":"a","required":false}]`,
		`"agents":[{"name":"a","requiredSkills":["erp.x"],"optionalSkills":[{"name":"erp.x","revision":2}]}]`,
		`"agents":[{"name":"a","harnesses":[{"name":"erp.x","version":"^1.0.0","revision":1}]}]`,
		`"agents":[{"name":"a","inputSchema":{"type":"wat"}}]`,
		`"agents":[{"name":"a","inputSchema":{"$ref":"#/missing"}}]`,
		`"agents":[{"name":"a","outputSchema":{"$dynamicRef":"file:///private"}}]`,
		`"agents":[{"name":"a","inputSchema":{"default":1,"default":2}}]`,
		`"skills":[{"name":"a","content":"private"}]`,
		`"namespace":"erp","skills":[{"name":"a","content":"x","version":"^1.2.3"}]`,
		`"namespace":"erp","skills":[{"name":"a","content":"x","parameters":{"$ref":"https://example.invalid/private"}}]`,
		`"namespace":"erp","skills":[{"name":"a","content":"x","file":"private"}]`,
		`"namespace":"erp","skills":[{"name":"a","content":"x"},{"name":"a","content":"y"}]`,
		`"namespace":"erp","skills":[{"name":"a","content":"x","harnesses":["erp.b"]}],"harnesses":[{"name":"b","content":"y","requiredSkills":["erp.a"]}]`,
		`"namespace":"erp","skills":[{"name":"a","content":"\ud800"}]`,
		`"namespace":"erp","skills":[{"name":"a","content":"\udfff"}]`,
		`"namespace":"erp","skills":[{"name":"a","content":"` + "\xff" + `"}]`,
	} {
		t.Run(bad, func(t *testing.T) { invalid(t, manifestFile(t, dir, "private.json", start+bad+"}")) })
	}
	for _, bad := range []string{
		"project: abc", "---\nproject: abc", "agents: &a []", "agents: [*a]", "agents: !custom []", "<<: {}", "1: x",
		"agents: [{name: x, name: y}]", "agents: [{name: x, required: yes}]",
		"agents: [{name: x, inputSchema: {default: .inf}}]",
		"agents: [{name: x, inputSchema: {default: .NaN}}]",
		"agents: [{name: x, inputSchema: {default: 0x10}}]",
	} {
		invalid(t, manifestFile(t, dir, "private.yaml", "manifestVersion: \"1.0\"\nproject: erp\n"+bad))
	}
	invalid(t, manifestFile(t, dir, "private.yaml", "manifestVersion: 1.0\nproject: erp"))
	invalid(t, manifestFile(t, dir, "private.json", start+`"agents":[]} {}`))
	invalid(t, ManifestInput{})
	invalid(t, ManifestInput{Path: "private", Document: &ManifestDocument{}})
}

func TestManifestNumbers(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"9007199254740991.000001", "1.00000000000000000001", "1e-1000000000", "1e1000000000", "1.23e-5"} {
		invalid(t, manifestFile(t, dir, "n.json", `{"manifestVersion":"1.0","project":"erp","agents":[{"name":"a","inputSchema":{"default":`+n+`}}]}`))
		invalid(t, manifestFile(t, dir, "n.yaml", "manifestVersion: \"1.0\"\nproject: erp\nagents: [{name: a, inputSchema: {default: "+n+"}}]"))
	}
	for n, want := range map[string]string{"-0.00000e90000000": "0", "10e-7": "0.000001", "-9007199254740990999999e-6": "-9007199254740990.999999", "1.2300000e2": "123"} {
		s, e := decimal(json.Number(n))
		if e != nil || s != want {
			t.Error(n, s, e)
		}
	}
	for _, n := range []any{math.NaN(), math.Inf(1), json.Number("01"), string([]byte{255}), map[int]any{1: true}} {
		invalid(t, ManifestInput{Document: &ManifestDocument{ManifestVersion: "1.0", Project: "erp", Agents: []ManifestAgent{{Name: "a", InputSchema: crObject{"default": n}}}}})
	}
}

func TestManifestSafeFile(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "skills")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	outside := manifestFile(t, dir, "private", "outside")
	inside := manifestFile(t, root, "body", " \r\n票\r\n")
	for name, target := range map[string]string{"outside": outside.Path, "inside": inside.Path, "dir": dir} {
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	path := manifestFile(t, dir, "doc.yaml", "manifestVersion: '1.0'\nproject: erp\nnamespace: erp\nskills: [{name: check, file: skills/inside}]")
	path.ResourceRoot = root
	m := valid(t, path)
	r := ManifestResource{Name: "check", Content: " \r\n票\r\n"}
	in := ManifestInput{Document: &ManifestDocument{ManifestVersion: "1.0", Project: "erp", Namespace: "erp", Skills: []ManifestResource{r}}}
	if valid(t, in).ManifestHash != m.ManifestHash {
		t.Fatal("changed file whitespace")
	}
	in.Document.Skills[0] = ManifestResource{Name: "check", File: "body"}
	invalid(t, in)
	in.ResourceRoot = root
	valid(t, in)
	manifestFile(t, root, "broken", "\xff")
	manifestFile(t, root, "empty", "")
	manifestFile(t, root, "large", strings.Repeat("x", contentBytes+1))
	for _, file := range []string{"outside", "dir/private", "../private", "./a/../body", inside.Path, "https://example.invalid/private", "C:\\private", "broken", "empty", "large", "."} {
		in.Document.Skills[0].File = file
		invalid(t, in)
	}
}

func TestManifestWire(t *testing.T) {
	schema := crObject{"$defs": crObject{"x": crObject{"type": "integer"}}, "$ref": "#/$defs/x", "default": nil, "examples": []any{2, 1}}
	doc := &ManifestDocument{ManifestVersion: "1.0", Project: "erp", AccessClient: "ac_demo", Namespace: "erp",
		Agents:    []ManifestAgent{{Name: "z", RequiredSkills: []any{ManifestReference{Name: "erp.y"}}, InputSchema: schema}, {Name: "a", OptionalSkills: []any{"other.unknown"}}},
		Skills:    []ManifestResource{{Name: "y", Content: "private", Version: "1.2.3", RequiredTools: []string{"b", "a"}, RequiredSkills: []any{ManifestReference{Name: "other.x", Version: "^0.2.3"}}}},
		Harnesses: []ManifestResource{{Name: "y", Content: "other body"}}}
	in := ManifestInput{Document: doc}
	m := valid(t, in)
	doc.Agents[0].RequiredSkills[0] = "erp.y"
	doc.Skills[0].RequiredTools = []string{"a", "b"}
	doc.Skills[0].Version = "2.3.4"
	doc.AccessClient = "ac_other"
	if valid(t, in).ManifestHash != m.ManifestHash {
		t.Fatal("label, identity, set order or reference form affected hash")
	}
	doc.Agents[0].RequiredTools = []string{}
	if valid(t, in).ManifestHash == m.ManifestHash {
		t.Fatal("lost explicit empty list")
	}
	doc.Agents[0].RequiredTools = nil
	doc.Skills[0].Content += " "
	changed := valid(t, in)
	if changed.ManifestHash == m.ManifestHash || changed.Agents[0] != m.Agents[0] {
		t.Fatal("resource and demand hashes")
	}
	doc.Skills[0].Content = "private"
	schema["examples"] = []any{1, 2}
	if valid(t, in).Agents[0] == m.Agents[0] {
		t.Fatal("schema order")
	}
	hand, e := m.HandshakeProject("hybrid")
	if e != nil || bytes.Contains(hand, []byte("private")) || bytes.Contains(hand, []byte("version")) {
		t.Fatal("handshake", e)
	}
	var p crObject
	if json.Unmarshal(hand, &p) != nil || p["ref"] != "erp" || p["source"] != "hybrid" || p["accessClient"] != "ac_demo" || p["project"] != nil {
		t.Fatal("project request")
	}
	a := array(p, "agents")[0].(crObject)
	if a["name"] != "z" || a["required"] != true || a["requirementHash"] != m.Agents[0].RequirementHash || array(a, "requiredSkills")[0] != "erp.y" {
		t.Fatal(a)
	}
	reg, e := m.Registration(m.Resources[:1])
	if e != nil {
		t.Fatal(e)
	}
	var q crObject
	if json.Unmarshal(reg, &q) != nil || q["project"] != "erp" || q["manifestHash"] != m.ManifestHash || len(array(q, "resources")) != 2 {
		t.Fatal("register")
	}
	r := array(q, "resources")[0].(crObject)
	if r["name"] != "erp.y" || r["content"] != "private" || r["version"] != "1.2.3" || len(array(r, "requiredTools")) != 2 || len(array(q, "resources")[1].(crObject)) != 3 {
		t.Fatal("missing-only projection")
	}
	if _, e = m.Registration(changed.Resources); e == nil {
		t.Fatal("wrong hash")
	}
	if _, e = m.Registration([]ResourceIndex{m.Resources[0], m.Resources[0]}); e == nil {
		t.Fatal("duplicate")
	}
}

func TestManifestLimits(t *testing.T) {
	dir := t.TempDir()
	yes := true
	doc := &ManifestDocument{ManifestVersion: "1.0", Project: "erp", Namespace: "erp"}
	in := ManifestInput{Document: doc}
	for i := 0; i < 201; i++ {
		name := fmt.Sprintf("item-%03d", i)
		if i < 101 {
			doc.Agents = append(doc.Agents, ManifestAgent{Name: name, Required: &yes})
		}
		r := ManifestResource{Name: name, Content: "a"}
		doc.Skills = append(doc.Skills, r)
		if i < 51 {
			doc.Harnesses = append(doc.Harnesses, r)
		}
	}
	doc.Agents = doc.Agents[:100]
	doc.Skills = doc.Skills[:200]
	doc.Harnesses = doc.Harnesses[:50]
	doc.Agents = doc.Agents[:101]
	invalid(t, in)
	doc.Agents = doc.Agents[:100]
	doc.Skills = doc.Skills[:201]
	invalid(t, in)
	doc.Skills = doc.Skills[:200]
	doc.Harnesses = doc.Harnesses[:51]
	invalid(t, in)
	doc.Harnesses = doc.Harnesses[:50]
	doc.Skills[0].Content = strings.Repeat("票", 10922) + "ab"
	valid(t, in)
	doc.Skills[0].Content += "a"
	invalid(t, in)
	doc.Skills[0].Content = "a"
	b, _ := json.Marshal(doc)
	remaining := manifestBytes - len(b)
	for i := range doc.Skills {
		n := min(contentBytes-1, remaining)
		doc.Skills[i].Content += strings.Repeat("a", n)
		remaining -= n
	}
	b, _ = json.Marshal(doc)
	if len(b) != manifestBytes {
		t.Fatal(len(b))
	}
	valid(t, manifestFile(t, dir, "max.json", string(b)))
	invalid(t, manifestFile(t, dir, "max.json", string(b)+" "))
	doc.Skills[199].Content += "a"
	invalid(t, in)
	doc.Skills[199].Content = "a"
	doc.Agents[0].Required = nil
	doc.Skills[199].Content += "a"
	invalid(t, in)
	doc.Skills[199] = ManifestResource{Name: "item-199", File: "body"}
	manifestFile(t, dir, "body", strings.Repeat("a", 50))
	in.ResourceRoot = dir
	invalid(t, in)
}
