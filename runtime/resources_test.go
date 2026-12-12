package runtime

import (
	"encoding/json"
	"testing"

	"github.com/whippet/corgi/internal/agentresources"
)

func TestAssignmentAcceptsOnlyV2ResourceManifest(t *testing.T) {
	for _, body := range []string{
		`{"agent_resources":{"manifest_version":1}}`,
		`{"agent_resources":{"manifest_version":3}}`,
		`{"agent_resources":{}}`,
	} {
		var a Assignment
		if err := json.Unmarshal([]byte(body), &a); err == nil {
			t.Fatalf("accepted unsupported resource manifest: %s", body)
		}
	}
	a := Assignment{PolicyResources: &agentresources.PolicyManifest{
		PolicyResolution: agentresources.PolicyResolution{ManifestVersion: agentresources.PolicyVersion},
	}}
	wire, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Assignment
	if err := json.Unmarshal(wire, &decoded); err != nil || !decoded.HasAgentResources() {
		t.Fatalf("v2 manifest failed to round trip: %+v (%v)", decoded, err)
	}
}

func TestVerifiedOutputRequiresJSONOnlyForPublications(t *testing.T) {
	a := Assignment{PolicyResources: &agentresources.PolicyManifest{
		PolicyResolution: agentresources.PolicyResolution{ResultMode: agentresources.GatewayVerified},
	}}
	text := "plain text"
	out := Outcome{Status: Succeeded, Output: &text}
	if !a.validOutcome(out) {
		t.Fatal("verified text rejected")
	}
	a.OutputRequired = true
	if a.validOutcome(out) {
		t.Fatal("publication accepted unencoded text")
	}
}
