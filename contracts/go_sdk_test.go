package contracts

import (
	"fmt"
	"go/importer"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// The SDK is a separate module. Inspect its compiled API without adding a
// replace directive or a dependency on a published copy of the SDK.
func TestGoSDKCompatibility(t *testing.T) {
	const fixture = "testdata/go-sdk-v0.1.0.txt"
	got := sdkSurface(sdkPackage(t))
	raw, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if !got[line] {
			t.Errorf("missing or changed Go SDK contract: %s", line)
		}
	}
}

func sdkPackage(t *testing.T) *types.Package {
	t.Helper()
	// Track inputs across the nested module boundary for go test caching.
	entries, err := os.ReadDir("../sdks/go")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() == "go.mod" || strings.HasSuffix(entry.Name(), ".go") {
			if _, err := os.Stat("../sdks/go/" + entry.Name()); err != nil {
				t.Fatal(err)
			}
		}
	}
	cmd := exec.CommandContext(t.Context(), "go", "list", "-deps", "-export", "-f", "{{.ImportPath}} {{.Export}}", ".")
	cmd.Dir = "../sdks/go"
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOTOOLCHAIN=local")
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, row := range strings.Split(string(out), "\n") {
		path, file, _ := strings.Cut(row, " ")
		files[path] = file
	}
	lookup := func(path string) (io.ReadCloser, error) { return os.Open(files[path]) }
	pkg, err := importer.ForCompiler(token.NewFileSet(), "gc", lookup).Import("github.com/kywk/corgi/sdks/go")
	if err != nil {
		t.Fatal(err)
	}
	return pkg
}

func sdkSurface(pkg *types.Package) map[string]bool {
	lines := map[string]bool{"package " + pkg.Name(): true}
	qualify := func(p *types.Package) string { return p.Path() }
	for _, name := range pkg.Scope().Names() {
		obj := pkg.Scope().Lookup(name)
		if !obj.Exported() {
			continue
		}
		switch v := obj.(type) {
		case *types.Const:
			lines[types.ObjectString(v, qualify)+" = "+v.Val().ExactString()] = true
		case *types.TypeName:
			sdkType(lines, v)
		case *types.Func:
			lines["func "+name+sdkSignature(v)] = true
		default:
			lines[types.ObjectString(obj, qualify)] = true
		}
	}
	return lines
}

// Parameter and result names are not part of a Go function's type.
func sdkSignature(f *types.Func) string {
	sig := f.Signature()
	if sig.TypeParams().Len() != 0 {
		return types.TypeString(sig, nil)
	}
	unnamed := func(tuple *types.Tuple) *types.Tuple {
		var vars []*types.Var
		for v := range tuple.Variables() {
			vars = append(vars, types.NewVar(token.NoPos, nil, "", v.Type()))
		}
		return types.NewTuple(vars...)
	}
	s := types.NewSignatureType(nil, nil, nil, unnamed(sig.Params()), unnamed(sig.Results()), sig.Variadic())
	return strings.TrimPrefix(types.TypeString(s, nil), "func")
}

func sdkType(lines map[string]bool, obj *types.TypeName) {
	named, ok := obj.Type().(*types.Named)
	if !ok || obj.IsAlias() || named.TypeParams().Len() != 0 {
		return // A released concrete type cannot become an alias or require type arguments.
	}
	name := named.Obj().Name()
	st, ok := named.Underlying().(*types.Struct)
	if !ok || name == "AgentResource" {
		// Consumers convert AgentResource directly to an equivalent struct.
		lines["type "+name+" "+types.TypeString(named.Underlying(), nil)] = true
	} else {
		lines["struct "+name] = true
		for i := range st.NumFields() {
			field := st.Field(i)
			if field.Exported() {
				lines[fmt.Sprintf("%s.%s %s %q embedded=%t", name, field.Name(), types.TypeString(field.Type(), nil), st.Tag(i), field.Embedded())] = true
			}
		}
	}
	if types.Comparable(named) {
		lines["comparable "+name] = true
	}
	for m := range named.Methods() {
		if m.Exported() {
			lines[fmt.Sprintf("method (%s) %s%s", m.Signature().Recv().Type(), m.Name(), sdkSignature(m))] = true
		}
	}
}
