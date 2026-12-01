package runtime

import (
	"bytes"
	"encoding/json"
	"errors"

	"github.com/whippet/corgi/internal/agentresources"
)

type assignmentJSON Assignment

func (a Assignment) MarshalJSON() ([]byte, error) {
	if a.PolicyResources == nil {
		return json.Marshal(assignmentJSON(a))
	}
	return json.Marshal(struct {
		assignmentJSON
		Resources *agentresources.PolicyManifest `json:"agent_resources"`
	}{assignmentJSON(a), a.PolicyResources})
}

func (a *Assignment) UnmarshalJSON(data []byte) error {
	var wire struct {
		assignmentJSON
		Resources json.RawMessage `json:"agent_resources"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	if len(wire.Resources) != 0 && !bytes.Equal(wire.Resources, []byte("null")) {
		var version struct {
			ManifestVersion int `json:"manifest_version"`
		}
		if json.Unmarshal(wire.Resources, &version) != nil {
			return errors.New("invalid Gateway resource manifest")
		}
		var err error
		switch version.ManifestVersion {
		case agentresources.Version:
			err = json.Unmarshal(wire.Resources, &wire.AgentResources)
		case agentresources.PolicyVersion:
			err = json.Unmarshal(wire.Resources, &wire.PolicyResources)
		default:
			return errors.New("unsupported Gateway resource manifest version")
		}
		if err != nil {
			return errors.New("invalid Gateway resource manifest")
		}
	}
	*a = Assignment(wire.assignmentJSON)
	return nil
}

func (a Assignment) HasAgentResources() bool {
	return a.AgentResources != nil || a.PolicyResources != nil
}

func (a Assignment) GatewayVerified() bool {
	return a.PolicyResources != nil && a.PolicyResources.ResultMode == agentresources.GatewayVerified
}

// AgentResourceDigests returns the wire identities used by the load receipt.
// Legacy manifests have only a manifest digest.
func (a Assignment) AgentResourceDigests() (manifest, policy string) {
	if m := a.PolicyResources; m != nil {
		return m.ManifestSHA256, m.PolicySnapshotDigest
	}
	if m := a.AgentResources; m != nil {
		return m.ManifestSHA256, ""
	}
	return "", ""
}
