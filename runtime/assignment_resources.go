package runtime

import (
	"encoding/json"
	"errors"

	"github.com/whippet/corgi/internal/agentresources"
)

func (a *Assignment) UnmarshalJSON(data []byte) error {
	type assignmentJSON Assignment
	var wire assignmentJSON
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	if manifest := wire.PolicyResources; manifest != nil && manifest.ManifestVersion != agentresources.PolicyVersion {
		return errors.New("unsupported Gateway resource manifest version")
	}
	*a = Assignment(wire)
	return nil
}

func (a Assignment) HasAgentResources() bool {
	return a.PolicyResources != nil
}

func (a Assignment) GatewayVerified() bool {
	return a.PolicyResources != nil && a.PolicyResources.ResultMode == agentresources.GatewayVerified
}

// AgentResourceDigests returns the wire identities used by the load receipt.
func (a Assignment) AgentResourceDigests() (manifest, policy string) {
	if m := a.PolicyResources; m != nil {
		return m.ManifestSHA256, m.PolicySnapshotDigest
	}
	return "", ""
}
