// Package receiver verifies Corgi consumer events and demonstrates durable deduplication.
package receiver

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Verify checks the signature against the raw body, then checks the envelope ID.
func Verify(headers http.Header, body []byte, now time.Time, keys [][]byte) (string, bool) {
	timestamp := headers.Get("X-Gateway-Event-Timestamp")
	seconds, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil || seconds < 0 || strconv.FormatInt(seconds, 10) != timestamp {
		return "", false
	}
	skew := now.Sub(time.Unix(seconds, 0))
	if skew < -300*time.Second || skew > 300*time.Second {
		return "", false
	}
	var valid bool
	for _, key := range keys {
		if len(key) == 0 {
			continue
		}
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(timestamp + "."))
		mac.Write(body)
		expected := mac.Sum(nil)
		for _, line := range headers.Values("X-Gateway-Signature") {
			for _, value := range strings.Split(line, ",") {
				hexValue, ok := strings.CutPrefix(strings.TrimSpace(value), "v1=")
				if !ok || len(hexValue) != 64 || hexValue != strings.ToLower(hexValue) {
					continue
				}
				provided, err := hex.DecodeString(hexValue)
				if err == nil && hmac.Equal(provided, expected) {
					valid = true
				}
			}
		}
	}
	if !valid {
		return "", false
	}
	var envelope struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(body, &envelope) != nil || envelope.ID == "" || envelope.ID != headers.Get("X-Gateway-Event-ID") {
		return "", false
	}
	return envelope.ID, true
}

// Handler treats writing a durable event marker as the example's only side effect.
func Handler(stateDir string, keys [][]byte) (http.Handler, error) {
	if len(keys) == 0 {
		return nil, errors.New("configure a signing key")
	}
	for _, key := range keys {
		if len(key) == 0 {
			return nil, errors.New("empty signing key")
		}
	}
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /events", func(w http.ResponseWriter, r *http.Request) {
		const maxBodyBytes = 1 << 20
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
		if err != nil {
			http.Error(w, "could not read event", http.StatusBadRequest)
			return
		}
		id, valid := Verify(r.Header, body, time.Now(), keys)
		if !valid {
			http.Error(w, "event verification failed", http.StatusUnauthorized)
			return
		}
		if err := recordEvent(stateDir, id); err != nil {
			http.Error(w, "could not persist event", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	return mux, nil
}

func recordEvent(dir, id string) error {
	name := sha256.Sum256([]byte(id))
	file, err := os.OpenFile(filepath.Join(dir, hex.EncodeToString(name[:])), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err == nil {
		if err := file.Close(); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrExist) {
		return err
	}
	directory, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}
