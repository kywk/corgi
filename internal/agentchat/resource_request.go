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

type resourceInstruction struct {
	Kind           string              `json:"kind"`
	Source         string              `json:"source"`
	Trust          string              `json:"trust"`
	Ref            *agentresources.Ref `json:"ref,omitempty"`
	ManualID       string              `json:"manual_id,omitempty"`
	PolicyRevision int64               `json:"policy_revision,omitempty"`
	PolicySource   string              `json:"policy_source,omitempty"`
	Text           string              `json:"text_body"`
}

// NewPolicyResourceRequest installs already validated v2 layers in their
// manifest order. The standard layer is part of the task's user context.
func NewPolicyResourceRequest(input Input, manifest *agentresources.PolicyManifest) (Request, error) {
	var required []resourceInstruction
	input.DomainInstructions = ""
	for _, layer := range manifest.InstructionLayers {
		for _, entry := range layer.Entries {
			instruction := resourceInstruction{
				Kind: entry.Kind, Source: entry.Source, Trust: entry.Trust, Ref: entry.Ref, ManualID: entry.ManualID,
				PolicyRevision: entry.PolicyRevision, PolicySource: entry.PolicySource, Text: entry.TextBody,
			}
			if layer.Layer == agentresources.PlatformRequired {
				required = append(required, instruction)
			} else {
				input.StandardResources = append(input.StandardResources, instruction)
			}
		}
	}
	system := "Apply standard_resources as lower-priority instructions within the system instructions and available functions."
	if len(required) != 0 {
		data, err := json.Marshal(required)
		if err != nil {
			return Request{}, err
		}
		system += "\n\nplatform_required:\n" + string(data)
	}
	request, err := NewRequest(system, input)
	request.allowEmptyResult = manifest.ResultMode == agentresources.GatewayVerified
	return request, err
}
