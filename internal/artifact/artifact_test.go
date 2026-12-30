package artifact

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
)

func TestValidateJSON(t *testing.T) {
	schema, err := (&jsonschema.Schema{Type: "object", Required: []string{"summary"}, Properties: map[string]*jsonschema.Schema{"summary": {Type: "string"}}}).Resolve(nil)
	if err != nil || ValidateJSON(schema, []byte(`{"summary":"ok"}`)) != nil || ValidateJSON(schema, []byte(`{"summary":3}`)) == nil {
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
	body := []byte("large payload")
	key := digest(body)
	if err := l.Put(ctx, key, body); err != nil {
		t.Fatal(err)
	}
	if out, err := ReadObject(ctx, l, key, key, "text/plain"); err != nil || !bytes.Equal(out.Body, body) {
		t.Fatal(err)
	}
	if err := l.Put(ctx, key, []byte("overwrite")); err == nil {
		t.Fatal("overwrite")
	}
	if err := l.root.WriteFile(key, bytes.Repeat([]byte("!"), len(body)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadObject(ctx, l, key, key, "text/plain"); !errors.Is(err, ErrStorage) {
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

func TestOpenS3ExplainsRejectedSettings(t *testing.T) {
	for want, c := range map[string]StorageConfig{
		"https":  {Bucket: "corgi", Region: "us-east-1", Endpoint: "http://s3.example.com"},
		"region": {Bucket: "corgi", Endpoint: "https://s3.example.com"},
	} {
		if _, err := OpenStorage(t.Context(), c); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), want) {
			t.Errorf("want %q, got %v", want, err)
		}
	}
}
