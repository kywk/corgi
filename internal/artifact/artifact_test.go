package artifact

import (
	"bytes"
	"errors"
	"net/url"
	"testing"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
)

var owner = Owner{"w", "prj_029a4321-0000-4000-a000-000000000001", "c", "u"}
var answer = Ref{"t", "answer"}
var parts = []Part{
	{"text", "text/plain", []byte("摘要")},
	{"data", "application/json", []byte(`{"summary":"ok"}`)},
	{"file", "application/octet-stream", []byte("tiny")},
	{"file", "application/octet-stream", []byte("large payload")},
}

func TestArtifactValidation(t *testing.T) {
	for _, bad := range []Part{{"text", "text/plain", []byte{0xff}}, {"data", "application/json", []byte("{")}} {
		if _, err := inspect(bad); !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
	}
	schema, err := (&jsonschema.Schema{Type: "object", Required: []string{"summary"}, Properties: map[string]*jsonschema.Schema{"summary": {Type: "string"}}}).Resolve(nil)
	if err != nil || ValidateJSON(schema, parts[1].Body) != nil || ValidateJSON(schema, []byte(`{"summary":3}`)) == nil {
		t.Fatal("schema validation")
	}
}
func TestArtifactStorage(t *testing.T) {
	ctx := t.Context()
	l, err := OpenLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	info, err := inspect(parts[3])
	if err != nil {
		t.Fatal(err)
	}
	key := info.SHA256
	if err := verifyUpload(ctx, l, key, parts[3].Body, info); err != nil {
		t.Fatal(err)
	}
	if err := l.Put(ctx, key, []byte("overwrite")); err == nil {
		t.Fatal("overwrite")
	}
	if err := l.root.WriteFile(key, bytes.Repeat([]byte("!"), int(info.Size)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readVerified(ctx, l, key, info); !errors.Is(err, ErrStorage) {
		t.Fatal("corrupt download")
	}
	for range 2 {
		if err := l.Delete(ctx, key); err != nil {
			t.Fatal(err)
		}
	}
}

func TestReadObject(t *testing.T) {
	b := testBucket(t)
	ctx := t.Context()
	body := []byte("result")
	key := digest(body)
	defer b.Delete(ctx, key)
	if err := b.Put(ctx, key, body); err != nil {
		t.Fatal(err)
	}
	out, err := ReadObject(ctx, b, key, key, "text/plain")
	if err != nil || !bytes.Equal(out.Body, body) {
		t.Fatal(err)
	}
	if _, err = ReadObject(ctx, b, key, digest(nil), "text/plain"); err != ErrStorage {
		t.Fatal("corruption accepted")
	}
}
func TestDownloadParameters(t *testing.T) {
	s, err := NewSigner("https://example.invalid/artifacts/download", bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(100, 0)
	s.now = func() time.Time { return now }
	link, err := s.Sign(owner, answer, 1, now.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	if ref, n, _, err := s.Verify(owner, u.Query()); err != nil || ref != answer || n != 1 {
		t.Fatal("valid URL rejected")
	}
	for field := range u.Query() {
		q := u.Query()
		q.Add(field, q.Get(field))
		if _, _, _, err = s.Verify(owner, q); err != ErrDenied {
			t.Fatalf("duplicate %s", field)
		}
		q.Set(field, q.Get(field)+"0")
		if _, _, _, err = s.Verify(owner, q); err != ErrDenied {
			t.Fatalf("tampered %s", field)
		}
	}
	now = now.Add(time.Second)
	if _, _, _, err = s.Verify(owner, u.Query()); err != ErrDenied {
		t.Fatal("expired link accepted")
	}
}
