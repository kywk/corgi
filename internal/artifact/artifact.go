// Package artifact validates and reads task outputs from object storage.
package artifact

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"mime"
	"strings"
	"unicode/utf8"
)

var (
	ErrInvalid = errors.New("invalid artifact or policy")
	ErrDenied  = errors.New("artifact unavailable")
	ErrStorage = errors.New("artifact storage failure")
)

type Owner struct{ Workspace, Project, Consumer, Principal string }

type Ref struct{ Task, Artifact string }

type Part struct {
	Kind, MediaType string // text, data (JSON), file
	Body            []byte
}

type Info struct {
	Kind, MediaType, SHA256 string
	Size                    int64
}

func digest(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func inspect(p Part) (Info, error) {
	media, params, err := mime.ParseMediaType(p.MediaType)
	if err != nil || !strings.Contains(media, "/") || strings.ContainsAny(p.MediaType, "\r\n\x00") {
		return Info{}, ErrInvalid
	}
	charset := params["charset"]
	switch p.Kind {
	case "text":
		if !strings.HasPrefix(media, "text/") || !utf8.Valid(p.Body) {
			return Info{}, ErrInvalid
		}
	case "data":
		if media != "application/json" || !utf8.Valid(p.Body) || !json.Valid(p.Body) {
			return Info{}, ErrInvalid
		}
	case "file":
		charset = ""
	default:
		return Info{}, ErrInvalid
	}
	if charset != "" && !strings.EqualFold(charset, "utf-8") {
		return Info{}, ErrInvalid
	}
	return Info{p.Kind, p.MediaType, digest(p.Body), int64(len(p.Body))}, nil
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
