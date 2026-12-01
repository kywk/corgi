package agentchat

import (
	"encoding/json"
	"strings"

	"github.com/whippet/corgi/internal/agentresources"
)

// NewResourceRequest consumes the effective instructions once. Platform and
// project entries stay in their respective trust levels, with order within
// each level matching the manifest.
func NewResourceRequest(harness string, input Input, manifest *agentresources.Manifest) (Request, error) {
	if manifest == nil {
		return NewRequest(harness, input)
	}
	var platform []string
	project := make([]string, 0)
	for _, entry := range manifest.Entries {
		if entry.Trust == "platform" {
			platform = append(platform, entry.TextBody)
		} else {
			project = append(project, entry.TextBody)
		}
	}
	input.DomainInstructions = ""
	if len(project) != 0 {
		content, err := json.Marshal(project)
		if err != nil {
			return Request{}, err
		}
		input.DomainInstructions = string(content)
	}
	return NewRequest(strings.Join(platform, "\n\n"), input)
}
