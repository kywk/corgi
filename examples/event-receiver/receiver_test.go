package receiver

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestVerifyFrozenEventFixture(t *testing.T) {
	raw, err := os.ReadFile("../../contracts/fixtures/consumer-governance/events.json")
	if err != nil {
		t.Fatal("could not open v1 event fixture")
	}
	var fixture struct {
		Events       []json.RawMessage
		Verification struct {
			EventID    string `json:"event_id"`
			Timestamp  int64
			KeyLabels  []string `json:"signing_key_labels"`
			Signatures []string
		}
	}
	if json.Unmarshal(raw, &fixture) != nil || len(fixture.Verification.KeyLabels) != 2 {
		t.Fatal("invalid v1 event fixture")
	}
	vector := fixture.Verification
	var body bytes.Buffer
	for _, event := range fixture.Events {
		var envelope struct{ ID string }
		if json.Unmarshal(event, &envelope) == nil && envelope.ID == vector.EventID {
			if err := json.Compact(&body, event); err != nil {
				t.Fatal("invalid event JSON")
			}
			break
		}
	}
	now := time.Unix(vector.Timestamp, 0)
	headers := make(http.Header)
	headers.Set("X-Gateway-Event-ID", vector.EventID)
	headers.Set("X-Gateway-Event-Timestamp", strconv.FormatInt(vector.Timestamp, 10))
	for _, label := range vector.KeyLabels {
		key := sha256.Sum256([]byte(label))
		for _, combined := range []bool{false, true} {
			if combined {
				headers.Set("X-Gateway-Signature", strings.Join(vector.Signatures, ", "))
			} else {
				headers["X-Gateway-Signature"] = vector.Signatures
			}
			if id, valid := Verify(headers, body.Bytes(), now, [][]byte{key[:]}); !valid || id != vector.EventID {
				t.Fatal("fixture signature rejected")
			}
			if _, valid := Verify(headers, body.Bytes(), now.Add(301*time.Second), [][]byte{key[:]}); valid {
				t.Fatal("stale event timestamp accepted")
			}
		}
	}
}

func TestHandlerPersistsDeduplication(t *testing.T) {
	dir := t.TempDir()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal("could not generate fixture key")
	}
	for range 2 {
		handler, err := Handler(dir, [][]byte{key})
		if err != nil {
			t.Fatal("could not initialize receiver")
		}
		body := []byte(`{"id":"evt-fixture","type":"key.revoked"}`)
		timestamp := strconv.FormatInt(time.Now().Unix(), 10)
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(timestamp + "."))
		mac.Write(body)
		request := httptest.NewRequest(http.MethodPost, "/events", bytes.NewReader(body))
		request.Header.Set("X-Gateway-Event-ID", "evt-fixture")
		request.Header.Set("X-Gateway-Event-Timestamp", timestamp)
		request.Header.Set("X-Gateway-Signature", "v1="+hex.EncodeToString(mac.Sum(nil)))
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, request)
		if out.Code != http.StatusNoContent {
			t.Fatalf("receiver returned %d", out.Code)
		}
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Fatal("delivery did not leave exactly one persisted event marker")
	}
}
