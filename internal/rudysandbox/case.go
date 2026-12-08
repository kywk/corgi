// Package rudysandbox defines the transcript protocol shared by the dedicated
// Worker and Gateway. Tool adapters are supplied by the caller.
package rudysandbox

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/whippet/corgi/internal/agentchat"
	"github.com/whippet/corgi/internal/agentresources"
)

const (
	Capability = "rudy.sandbox"
	MaxCases   = 10
	MaxRounds  = 4
)

type Fixture struct {
	agentchat.ToolDefinition
	Response json.RawMessage `json:"response"`
}

type Assertion struct {
	Kind     string `json:"kind"`
	Expected string `json:"expected"`
}

type Case struct {
	ID           string          `json:"case_id"`
	Title        string          `json:"title"`
	Input        json.RawMessage `json:"input"`
	Fixtures     []Fixture       `json:"tool_fixtures,omitempty"`
	Assertions   []Assertion     `json:"assertions"`
	CreateTicket bool            `json:"create_test_ticket,omitempty"`
}

type Draft struct {
	ID      string `json:"resource_id"`
	Kind    string `json:"kind"`
	Version int64  `json:"draft_version"`
	SHA256  string `json:"text_sha256"`
}

type Assignment struct {
	RunID    string    `json:"run_id"`
	WorkerID string    `json:"worker_id"`
	Deadline time.Time `json:"deadline"`
	Draft    Draft     `json:"draft"`
	Text     string    `json:"text_body"`
	Rounds   int64     `json:"model_requests_per_case"`
	Cases    []Case    `json:"cases"`
}

type Claim struct {
	ClaimID string `json:"claim_id"`
}

type ModelCall struct {
	Claim
	CaseID string `json:"case_id"`
	Round  int64  `json:"round"`
	SHA256 string `json:"request_sha256"`
}

type Finish struct {
	Claim
	DraftSHA256 string `json:"loaded_text_sha256,omitempty"`
}

type AssertionResult struct {
	Assertion
	Outcome string `json:"outcome"`
}

type Result struct {
	ID           string            `json:"case_id"`
	Title        string            `json:"title"`
	Outcome      string            `json:"outcome"`
	Reason       string            `json:"reason_code,omitempty"`
	Assertions   []AssertionResult `json:"assertions"`
	UsedTools    []string          `json:"used_fixture_ids,omitempty"`
	CreateTicket bool              `json:"create_test_ticket,omitempty"`
}

func (a Assignment) VerifyDraft() bool {
	return a.Draft.Version > 0 && a.Text != "" && a.Draft.SHA256 == agentresources.Digest([]byte(a.Text))
}

func (a Assignment) Chat(c Case) (agentchat.Request, error) {
	entry := agentresources.Entry{Kind: a.Draft.Kind, Trust: "project", TextBody: a.Text}
	request, err := agentchat.NewResourceRequest("", agentchat.Input{Input: c.Input}, &agentresources.Manifest{
		Entries: []agentresources.Entry{entry},
	})
	for _, fixture := range c.Fixtures {
		request.AddTool(fixture.ToolDefinition)
	}
	if c.CreateTicket {
		request.AddTool(ticketTool())
	}
	return request, err
}

func (a Assignment) Run(ctx context.Context, c Case, ticket agentchat.ToolHandler, complete agentchat.Complete) (string, []string, error) {
	request, err := a.Chat(c)
	if err != nil {
		return "", nil, err
	}
	var used []string
	tools := make(map[string]agentchat.ToolHandler, len(c.Fixtures))
	for _, fixture := range c.Fixtures {
		tools[fixture.Name] = func(ctx context.Context, _ int64, _ int, _ json.RawMessage) (string, error) {
			if !slices.Contains(used, fixture.ID) {
				used = append(used, fixture.ID)
			}
			return string(fixture.Response), ctx.Err()
		}
	}
	if c.CreateTicket {
		tools[ticketFunction] = func(ctx context.Context, round int64, index int, args json.RawMessage) (string, error) {
			var fields map[string]json.RawMessage
			if ticket == nil || json.Unmarshal(args, &fields) != nil || fields == nil || len(fields) != 0 {
				return "", errors.New("the test ticket tool only accepts an empty object")
			}
			return ticket(ctx, round, index, args)
		}
	}
	output, err := agentchat.Run(ctx, request, a.Rounds, tools, complete)
	return output, used, err
}

func RequestDigest(request agentchat.Request) (string, error) {
	raw, err := json.Marshal(request)
	return agentresources.Digest(raw), err
}

func (c Case) Pending() Result {
	out := Result{ID: c.ID, Title: c.Title, Outcome: "not_verified", Assertions: make([]AssertionResult, len(c.Assertions)), CreateTicket: c.CreateTicket}
	for i, assertion := range c.Assertions {
		out.Assertions[i] = AssertionResult{Assertion: assertion, Outcome: "not_verified"}
	}
	return out
}

func (c Case) Check(output string, used []string, err error) Result {
	out := c.Pending()
	if errors.Is(err, agentchat.ErrAllowance) {
		out.Reason = "request_allowance_exhausted"
	} else if err != nil {
		out.Reason = "case_incomplete"
	}
	if err != nil {
		return out
	}
	out.Outcome, out.UsedTools = "passed", used
	for i, assertion := range c.Assertions {
		var matched bool
		switch assertion.Kind {
		case "output_equals":
			matched = output == assertion.Expected
		case "output_contains":
			matched = strings.Contains(output, assertion.Expected)
		case "fixture_called":
			matched = slices.Contains(used, assertion.Expected)
		case "external_result":
			if out.Outcome == "passed" {
				out.Outcome = "not_verified"
			}
			out.Reason = "external_result_unverified"
			continue
		}
		out.Assertions[i].Outcome = "passed"
		if !matched {
			out.Assertions[i].Outcome, out.Outcome = "failed", "failed"
		}
	}
	return out
}
