package gateway

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/artifact"
)

func TestArtifactPinnedOutput(t *testing.T) {
	g := &Gateway{db: &sql.DB{}}
	store, closeStore, err := g.newArtifactStore(ArtifactConfig{
		Backend: "local", LocalDir: t.TempDir(), DownloadURL: "https://example.invalid/files", SigningKey: bytes.Repeat([]byte{1}, 32),
		InlineBytes: 16, MaxBytes: 1024, TemporaryTTL: time.Minute, MaxTTL: time.Hour, LinkTTL: time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer closeStore()
	c := aliasTestContract()
	ref := artifact.Ref{Task: "task", Artifact: "answer"}
	parts := []artifact.Part{
		{Kind: "data", MediaType: "application/json", Body: []byte(`{"result":"ok"}`)},
		{Kind: "text", MediaType: "text/plain; charset=utf-8", Body: []byte("摘要")},
		{Kind: "file", MediaType: "application/octet-stream", Body: []byte("abc")},
	}
	prepare := func(ref artifact.Ref) error {
		ctx := context.WithValue(t.Context(), artifactValidationKey{}, artifactValidation{artifact.Ref{Task: "task", Artifact: "answer"}, c})
		policy, err := artifactPolicy(c)
		if err != nil {
			return err
		}
		_, err = store.Prepare(ctx, ref, parts, policy)
		return err
	}
	if !errors.Is(prepare(ref), artifact.ErrInvalid) {
		t.Fatal("unapproved attachments accepted")
	}
	c.Semantics["artifact_media_types"] = json.RawMessage(`{"text":["text/plain"],"file":["application/octet-stream"]}`)
	if err := prepare(ref); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(prepare(artifact.Ref{Task: "other", Artifact: "answer"}), artifact.ErrInvalid) {
		t.Fatal("pin reused for another task")
	}
	parts[0].Body = []byte(`{"wrong":"schema"}`)
	if !errors.Is(prepare(ref), artifact.ErrInvalid) {
		t.Fatal("invalid data accepted alongside attachments")
	}
}

func TestArtifactRetention(t *testing.T) {
	c := aliasTestContract()
	for _, test := range []struct {
		mode, seconds string
		want          artifact.Policy
		invalid       bool
	}{
		{"metadata_only", "", artifact.Policy{Retention: "metadata"}, false},
		{"timed", "60", artifact.Policy{Retention: "timed", TTL: time.Minute}, false},
		{"timed", "18446744074", artifact.Policy{}, true},
		{"persistent", "", artifact.Policy{Retention: "persistent", PersistentApproved: true}, false},
	} {
		c.Retention["mode"], _ = json.Marshal(test.mode)
		c.Retention["seconds"] = json.RawMessage(test.seconds)
		got, err := artifactPolicy(c)
		if got != test.want || (err != nil) != test.invalid {
			t.Fatalf("%s: %+v %v", test.mode, got, err)
		}
	}
}

func TestArtifactDownloadRequiresBearer(t *testing.T) {
	g := &Gateway{artifacts: &artifact.Store{}}
	for method, status := range map[string]int{http.MethodHead: 405, http.MethodGet: 404} {
		r := httptest.NewRequest(method, "/files?project=demo&task=t&artifact=a&part=0&expires=1&sig=x", nil)
		w := httptest.NewRecorder()
		g.downloadArtifact(w, r)
		if w.Code != status || w.Body.Len() != 0 || w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("%s: %v", method, w)
		}
	}
}
