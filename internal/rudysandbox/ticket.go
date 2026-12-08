package rudysandbox

import (
	"encoding/json"

	"github.com/whippet/corgi/internal/agentchat"
)

const (
	TicketCapability = "rudy.sandbox.test-site"
	TicketToolID     = "tickets.create"
	ticketFunction   = "create_test_ticket"
)

func ticketTool() agentchat.ToolDefinition {
	return agentchat.ToolDefinition{
		ID: TicketToolID, Name: ticketFunction,
		Description: "Create the single preapproved synthetic ticket for this test case. Send an empty object.",
		Parameters:  json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
	}
}

func ConflictsWithTicketTool(def agentchat.ToolDefinition) bool {
	return def.ID == TicketToolID || def.Name == ticketFunction
}

type TicketCall struct {
	Claim
	CaseID string `json:"case_id"`
}

// TicketAnswer is the complete model-visible response. It contains no site
// routing or credential data and stays stable while the transcript is in use.
type TicketAnswer struct {
	Status   string `json:"status"`
	TicketID string `json:"ticket_id,omitempty"`
}
