// Package mount is the wire form of the Skill and Harness versions that the
// Gateway hands to an Agent. It depends on no domain package.
package mount

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"slices"

	"github.com/a2aproject/a2a-go/v2/a2a"
)

// URI names both the metadata entry and the Agent Card extension.
const URI = "https://corgi.internal/ext/resource-mount/v1"

// Limits of one Agent version. They are part of the v1 contract.
const (
	MaxItems = 16
	MaxBytes = 262144
)

var (
	// ErrRevoked means the Agent version may not start new work.
	ErrRevoked = errors.New("mounted resource version is revoked")
	ErrInvalid = errors.New("invalid resource mount metadata")
)

// Ref is one immutable resource version.
type Ref struct {
	ResourceID string `json:"resourceId"`
	Revision   int64  `json:"revision"`
}

type Resource struct {
	Kind string `json:"kind"`
	Ref
	Slug          string   `json:"slug"`
	Name          string   `json:"name"`
	SHA256        string   `json:"sha256"`
	ContentFormat string   `json:"contentFormat"`
	Text          string   `json:"text"`
	RequiredTools []string `json:"requiredTools"`
}

// Loaded is what an Agent reports after reading a resource.
type Loaded struct {
	Ref
	SHA256 string `json:"sha256"`
}

type envelope struct {
	Resources []Resource `json:"resources"`
}

type report struct {
	Loaded []Loaded `json:"loaded"`
}

// Attach returns the metadata with the resources added. Without resources it
// returns the metadata unchanged.
func Attach(metadata map[string]any, resources []Resource) map[string]any {
	if len(resources) == 0 {
		return metadata
	}
	return with(metadata, envelope{resources})
}

// Loading lists what an Agent confirms after it checked the resources.
func Loading(resources []Resource) []Loaded {
	loaded := make([]Loaded, len(resources))
	for i, r := range resources {
		loaded[i] = Loaded{r.Ref, r.SHA256}
	}
	return loaded
}

// Report returns the metadata of an event that confirms the loaded resources.
func Report(metadata map[string]any, loaded []Loaded) map[string]any {
	if len(loaded) == 0 {
		return metadata
	}
	return with(metadata, report{loaded})
}

func with(metadata map[string]any, value any) map[string]any {
	out := maps.Clone(metadata)
	if out == nil {
		out = map[string]any{}
	}
	out[URI] = value
	return out
}

// Resources reads what the Gateway sent and checks every digest, so the caller
// can hand the text to a model and confirm it.
func Resources(metadata map[string]any) ([]Resource, error) {
	var in envelope
	if err := read(metadata, &in); err != nil {
		return nil, err
	}
	for _, r := range in.Resources {
		sum := sha256.Sum256([]byte(r.Text))
		if r.ResourceID == "" || r.Revision < 1 || r.SHA256 != hex.EncodeToString(sum[:]) {
			return nil, ErrInvalid
		}
	}
	return in.Resources, nil
}

// Confirmed reads the report of an Agent. A malformed report counts as none,
// because reporting is optional and never affects the task.
func Confirmed(metadata map[string]any) []Loaded {
	var in report
	if read(metadata, &in) != nil || len(in.Loaded) > MaxItems {
		return nil
	}
	return in.Loaded
}

// Hide removes the entry, because an Agent may echo the message it received and
// consumers must not see its content.
func Hide(m *a2a.Message, artifacts ...*a2a.Artifact) {
	if m != nil {
		delete(m.Metadata, URI)
	}
	for _, a := range artifacts {
		if a != nil {
			delete(a.Metadata, URI)
		}
	}
}

func read(metadata map[string]any, out any) error {
	value, ok := metadata[URI]
	if !ok {
		return nil
	}
	raw, err := json.Marshal(value)
	if err != nil || json.Unmarshal(raw, out) != nil {
		return ErrInvalid
	}
	return nil
}

// Supported reports whether an Agent Card declares the extension.
func Supported(card json.RawMessage) bool {
	var in struct {
		Capabilities struct {
			Extensions []struct{ URI string }
		}
	}
	return json.Unmarshal(card, &in) == nil && slices.ContainsFunc(in.Capabilities.Extensions, func(e struct{ URI string }) bool { return e.URI == URI })
}
