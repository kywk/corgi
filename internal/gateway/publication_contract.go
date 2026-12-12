package gateway

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"

	"github.com/google/jsonschema-go/jsonschema"
)

// PublicationContract is both a member's reviewed offer and the public promise.
// Only the four optional interaction features can be narrowed by a Group.
type PublicationContract struct {
	ID           string                     `json:"contract_id"`
	Version      int64                      `json:"version"`
	Input        json.RawMessage            `json:"input_schema"`
	Output       json.RawMessage            `json:"output_schema"`
	Semantics    map[string]json.RawMessage `json:"semantics"`
	Capabilities publicationFeatures        `json:"capabilities"`
	SideEffects  string                     `json:"side_effects"`
	Idempotency  string                     `json:"idempotency"`
	Timeout      int32                      `json:"timeout_seconds"`
	Retention    map[string]json.RawMessage `json:"retention"`
}

type publicationFeatures map[string]bool

func (f *publicationFeatures) UnmarshalJSON(raw []byte) error {
	var flags map[string]*bool
	if err := json.Unmarshal(raw, &flags); err != nil {
		return err
	}
	*f = make(publicationFeatures, len(flags))
	for k, v := range flags {
		if v == nil {
			return invalid("Publication capabilities must be booleans")
		}
		(*f)[k] = *v
	}
	return nil
}

type publicationBinding struct {
	Target   WorkbenchTarget     `json:"target"`
	Alias    string              `json:"alias"`
	Tool     string              `json:"tool_name"`
	Contract PublicationContract `json:"contract"`
}

var publicationAlias = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,127}$`)
var publicationTool = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,128}$`)

func (b publicationBinding) id() string { return b.Target.Type + ":" + b.Target.ID }

func (c PublicationContract) capability() string {
	var name string
	_ = json.Unmarshal(c.Semantics["capability"], &name)
	return name
}

func (c PublicationContract) valid() bool {
	var mode string
	if json.Unmarshal(c.Retention["mode"], &mode) != nil {
		return false
	}
	switch mode {
	case "metadata_only", "persistent":
	case "timed":
		var seconds int64
		if json.Unmarshal(c.Retention["seconds"], &seconds) != nil || seconds <= 0 {
			return false
		}
	default:
		return false
	}
	if !validID(c.ID) || c.Version <= 0 || c.Timeout <= 0 || !validID(c.capability()) ||
		!validID(c.SideEffects) || !validID(c.Idempotency) || len(c.Capabilities) != 4 {
		return false
	}
	for _, key := range []string{"streaming", "multi_turn", "input_required", "cancel"} {
		if _, ok := c.Capabilities[key]; !ok {
			return false
		}
	}
	for _, raw := range []json.RawMessage{c.Input, c.Output} {
		var schema jsonschema.Schema
		if json.Unmarshal(raw, &schema) != nil || schema.Type != "object" {
			return false
		}
		if _, err := schema.Resolve(nil); err != nil {
			return false
		}
	}
	return true
}

// Normalize JSON object ordering without rounding schema numbers.
func (c PublicationContract) json() []byte {
	data, _ := json.Marshal(c)
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var value any
	_ = dec.Decode(&value)
	raw, _ := json.Marshal(value)
	return raw
}

func (c PublicationContract) supports(want PublicationContract) bool {
	for k, required := range want.Capabilities {
		if required && !c.Capabilities[k] {
			return false
		}
	}
	c.Capabilities = want.Capabilities
	return bytes.Equal(c.json(), want.json())
}

func (p *workbenchPublicationSettings) validateAliases() error {
	formal := len(p.Aliases) > 0
	if formal && len(p.Aliases) != len(p.DirectAgentIDs)+len(p.Groups) {
		return invalid("Each formal target requires an alias")
	}
	for _, pin := range p.Agents {
		if formal != (pin.Contract != nil) || formal && !pin.Contract.valid() {
			return invalid("Invalid member contract")
		}
		if pin.RemoteRevision > 0 && (!formal || pin.Resources.Harness != nil || len(pin.Resources.Skills) > 0) {
			return invalid("Remote agents require an alias and cannot mount local resources")
		}
	}
	targets, aliases, tools := map[WorkbenchTarget]bool{}, map[string]bool{}, map[string]bool{}
	type version struct {
		id     string
		number int64
	}
	versions := map[version][]byte{}
	for _, b := range p.Aliases {
		if len(p.members(b.Target)) == 0 || targets[b.Target] || !publicationAlias.MatchString(b.Alias) || aliases[b.Alias] || !publicationTool.MatchString(b.Tool) || tools[b.Tool] || !b.Contract.valid() {
			return invalid("Invalid or duplicate publication binding")
		}
		targets[b.Target], aliases[b.Alias], tools[b.Tool] = true, true, true
		key := version{b.Contract.ID, b.Contract.Version}
		raw := b.Contract.json()
		if prior := versions[key]; prior != nil && !bytes.Equal(prior, raw) {
			return invalid("Use one definition per contract version")
		}
		versions[key] = raw
	}
	return nil
}

func (p *workbenchPublicationSettings) binding(target WorkbenchTarget) (publicationBinding, bool) {
	i := slices.IndexFunc(p.Aliases, func(b publicationBinding) bool { return b.Target == target })
	if i < 0 {
		return publicationBinding{}, false
	}
	return p.Aliases[i], true
}
