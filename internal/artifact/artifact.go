// Package artifact validates and reads task outputs from object storage.
package artifact

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
)

var (
	ErrInvalid = errors.New("invalid artifact or policy")
	ErrDenied  = errors.New("artifact unavailable")
	ErrStorage = errors.New("artifact storage failure")
)

type Ref struct{ Task, Artifact string }

type Info struct {
	Kind, MediaType, SHA256 string
	Size                    int64
}

func digest(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

type Output struct {
	Info
	Body []byte
	URL  string
}

type Result struct {
	Ref
	Parts []Output
}
