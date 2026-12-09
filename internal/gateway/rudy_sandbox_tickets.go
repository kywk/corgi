package gateway

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/whippet/corgi/internal/agentchat"
	"github.com/whippet/corgi/internal/rudysandbox"
)

const sandboxTicketActionTTL = 15 * time.Second

var (
	errSandboxWriteConfirmation   = &apiError{409, "sandbox_external_confirmation_required", "Explicit confirmation is required to create test tickets"}
	errSandboxCleanupConfirmation = &apiError{409, "sandbox_cleanup_confirmation_required", "Explicit confirmation is required to clean up the test ticket"}
	errSandboxTicketBusy          = &apiError{409, "sandbox_ticket_busy", "The test ticket operation is still in progress"}
	errSandboxTicketState         = &apiError{409, "sandbox_ticket_invalid_state", "The test ticket operation is not available in this state"}
	errSandboxTicketNotCalled     = &apiError{409, "sandbox_ticket_not_called", "There is no verified call for the approved test ticket tool"}
	errSandboxTicketCalled        = errors.New("verified test ticket tool call")
)

type sandboxTicketView struct {
	CaseID       string     `json:"case_id"`
	WorkID       string     `json:"work_id"`
	State        string     `json:"status"`
	TicketID     string     `json:"ticket_id,omitempty"`
	Cleanup      string     `json:"cleanup_status"`
	Busy         bool       `json:"in_progress"`
	ReconciledAt *time.Time `json:"reconciled_at,omitempty"`
}

type sandboxTicketRecord struct {
	sandboxTicketView
	action   string
	deadline time.Time
}

func (t sandboxTicketRecord) view(now time.Time) sandboxTicketView {
	v := t.sandboxTicketView
	v.Busy = t.action != "" && t.deadline.After(now)
	if v.Busy && t.action == "create" {
		v.State = "sending"
	}
	if v.Busy && t.action == "cleanup" {
		v.Cleanup = "cleaning"
	}
	return v
}

func (t sandboxTicketRecord) answer() rudysandbox.TicketAnswer {
	return rudysandbox.TicketAnswer{Status: t.State, TicketID: t.TicketID}
}

const sandboxTicketFields = `case_id,state,ticket_id,cleanup_state,action,action_deadline,reconciled_at`

func scanSandboxTicket(row scanner, runID string) (sandboxTicketRecord, error) {
	var t sandboxTicketRecord
	err := row.Scan(&t.CaseID, &t.State, &t.TicketID, &t.Cleanup, &t.action, &t.deadline, &t.ReconciledAt)
	t.WorkID = runID + "/" + t.CaseID
	asUTC(t.ReconciledAt)
	return t, err
}

func (op *operation) sandboxTicket(runID, caseID string) (sandboxTicketRecord, error) {
	return scanSandboxTicket(op.row(`SELECT `+sandboxTicketFields+` FROM gateway_rudy_sandbox_tickets
		WHERE run_id=$1 AND case_id=$2`, runID, caseID), runID)
}

func (op *operation) readRudySandboxTickets(run *rudySandboxRun) error {
	if run.TestSite == nil {
		return nil
	}
	rows, err := op.rows(`SELECT `+sandboxTicketFields+` FROM gateway_rudy_sandbox_tickets WHERE run_id=$1`, run.ID)
	if err != nil {
		return err
	}
	records, err := collect(rows, func(row scanner) (sandboxTicketRecord, error) { return scanSandboxTicket(row, run.ID) })
	if err != nil {
		return err
	}
	for i := range run.Cases {
		c := &run.Cases[i]
		if !c.CreateTicket {
			continue
		}
		view := sandboxTicketView{CaseID: c.ID, WorkID: run.ID + "/" + c.ID, State: "not_sent", Cleanup: "not_applicable"}
		if index := slices.IndexFunc(records, func(t sandboxTicketRecord) bool { return t.CaseID == c.ID }); index >= 0 {
			view = records[index].view(op.now)
		}
		run.Tickets = append(run.Tickets, view)
		if sandboxCleanupPriority(view.Cleanup) > sandboxCleanupPriority(run.Cleanup.External) {
			run.Cleanup.External = view.Cleanup
		}
		applySandboxTicketEvidence(c, view)
	}
	run.updateSandboxEvidence()
	return nil
}

func sandboxCleanupPriority(state string) int {
	return slices.Index([]string{"not_applicable", "deleted", "retained", "pending", "cleaning", "unconfirmed", "failed"}, state)
}

func applySandboxTicketEvidence(c *rudysandbox.Result, ticket sandboxTicketView) {
	for i := range c.Assertions {
		a := &c.Assertions[i]
		if a.Kind == "external_result" && a.Expected == rudysandbox.TicketToolID {
			switch ticket.State {
			case "created":
				a.Outcome = "passed"
			case "rejected":
				a.Outcome, c.Outcome = "failed", "failed"
				c.Reason = "external_ticket_rejected"
			}
		}
	}
	if c.Reason == "external_result_unverified" && !slices.ContainsFunc(c.Assertions, func(a rudysandbox.AssertionResult) bool {
		return a.Outcome == "not_verified"
	}) {
		c.Reason = ""
		if c.Outcome == "not_verified" {
			c.Outcome = "passed"
		}
	}
}

func (op *operation) replaySandboxTicket(runID string, c rudysandbox.Case) (agentchat.ToolHandler, error) {
	if !c.CreateTicket {
		return nil, nil
	}
	t, err := op.sandboxTicket(runID, c.ID)
	if errors.Is(err, sql.ErrNoRows) || err == nil && t.view(op.now).Busy {
		return func(context.Context, int64, int, json.RawMessage) (string, error) { return "", errSandboxPrior }, nil
	}
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(t.answer())
	return func(context.Context, int64, int, json.RawMessage) (string, error) { return string(body), nil }, err
}

type sandboxTicketWork struct {
	run    rudySandboxRun
	site   sandboxTestSite
	ticket sandboxTicketRecord
	token  string
	title  string
	audit  AuditEvent
}

func (g *Gateway) rudySandboxTicketRoutes() {
	g.mux.HandleFunc("POST /v1/nodes/{node_id}/rudy-sandbox/runs/{run_id}/ticket", routeHandler(g.handleSandboxTicketCreate))
	g.mux.HandleFunc("POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agent-resources/{resource_id}/sandbox/runs/{run_id}/tickets/{case_id}/reconcile",
		routeHandler(g.handleSandboxTicketAdmin("reconcile")))
	g.mux.HandleFunc("POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agent-resources/{resource_id}/sandbox/runs/{run_id}/tickets/{case_id}/cleanup",
		routeHandler(g.handleSandboxTicketAdmin("cleanup")))
}

func (g *Gateway) handleSandboxTicketCreate(r *http.Request) (reply, error) {
	var work *sandboxTicketWork
	out, err := g.execute(r, gateNode, "sandbox.ticket.create", func(op *operation) (reply, error) {
		result, next, err := op.beginSandboxTicketCreate()
		work = next
		return result, err
	})
	if err == nil && work != nil {
		return g.runSandboxTicket(r.Context(), *work)
	}
	return out, err
}

func (op *operation) beginSandboxTicketCreate() (reply, *sandboxTicketWork, error) {
	var call rudysandbox.TicketCall
	if err := decode(op.request, &call, false); err != nil {
		return reply{}, nil, err
	}
	if !validID(call.CaseID) {
		return reply{}, nil, invalid("Invalid case_id")
	}
	run, err := op.rudySandboxNodeRun(call.ClaimID)
	if err != nil {
		return reply{}, nil, err
	}
	if run.Status != "running" || !run.Deadline.After(op.now) {
		return reply{}, nil, errStale
	}
	if run.TestSite == nil {
		return reply{}, nil, errSandboxTicketNotCalled
	}
	_, reason, err := op.checkRudySandboxDispatch(run)
	if err != nil {
		return reply{}, nil, err
	}
	if reason != "" {
		op.event.ReasonCode = reason
		return reply{}, nil, errSandboxFence
	}
	a, err := op.rudySandboxAssignment(run)
	if err != nil {
		return reply{}, nil, err
	}
	i := slices.IndexFunc(a.Cases, func(c rudysandbox.Case) bool { return c.ID == call.CaseID && c.CreateTicket })
	if i < 0 {
		return reply{}, nil, errSandboxTicketNotCalled
	}
	c := a.Cases[i]
	t, err := op.sandboxTicket(run.ID, c.ID)
	if err == nil {
		if t.view(op.now).Busy {
			return reply{}, nil, errSandboxTicketBusy
		}
		op.event.Action = ""
		return respond(http.StatusOK, t.answer()), nil, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return reply{}, nil, err
	}
	history, err := op.rudySandboxRounds(run.ID, c.ID)
	if err != nil {
		return reply{}, nil, err
	}
	_, _, check := a.Run(op.ctx, c, func(context.Context, int64, int, json.RawMessage) (string, error) {
		return "", errSandboxTicketCalled
	}, op.gateway.replaySandboxModel(run.ID, c.ID, history))
	if check != errSandboxTicketCalled {
		return reply{}, nil, errSandboxTicketNotCalled
	}
	t = sandboxTicketRecord{sandboxTicketView: sandboxTicketView{
		CaseID: c.ID, WorkID: run.ID + "/" + c.ID, State: "pending_confirmation", Cleanup: "unconfirmed",
	}}
	work, err := op.prepareSandboxTicketWork(run, t, "create")
	if err != nil {
		return reply{}, nil, err
	}
	work.title = "[Sandbox] " + c.Title
	_, err = op.exec(`INSERT INTO gateway_rudy_sandbox_tickets (run_id,case_id,state,cleanup_state,action,action_token,action_deadline)
		VALUES ($1,$2,$3,$4,$5,$6,$7)`, run.ID, c.ID, t.State, t.Cleanup, work.ticket.action, work.token, work.ticket.deadline)
	return reply{}, work, err
}

func (g *Gateway) handleSandboxTicketAdmin(action string) func(*http.Request) (reply, error) {
	return func(r *http.Request) (reply, error) {
		var work *sandboxTicketWork
		out, err := g.executeAgentResource(r, agentResourceManagerGate, "sandbox.ticket."+action, func(op *operation, projectID string) (reply, error) {
			result, next, err := op.beginSandboxTicketAdmin(projectID, action)
			work = next
			return result, err
		})
		if err == nil && work != nil {
			return g.runSandboxTicket(r.Context(), *work)
		}
		return out, err
	}
}

func (op *operation) beginSandboxTicketAdmin(projectID, action string) (reply, *sandboxTicketWork, error) {
	if !op.namedReleaseActor() {
		return reply{}, nil, errForbidden
	}
	scope := Scope{WorkspaceID: op.request.PathValue("workspace_id"), ProjectID: projectID}
	resource, err := op.requestedRudyResource(scope, false)
	if err != nil {
		return reply{}, nil, err
	}
	run, err := op.rudySandboxResourceRun(resource)
	if err != nil {
		return reply{}, nil, err
	}
	if err := op.authorize(workbenchAgentWrite, run.Scope); err != nil {
		return reply{}, nil, err
	}
	caseID := op.request.PathValue("case_id")
	if !validID(caseID) {
		return reply{}, nil, invalid("Invalid case_id")
	}
	t, err := op.sandboxTicket(run.ID, caseID)
	if err != nil {
		return reply{}, nil, missing(err)
	}
	if run.FinishedAt == nil || run.TestSite == nil {
		return reply{}, nil, errSandboxTicketState
	}
	if action == "cleanup" {
		var body struct {
			Confirm bool `json:"confirm_cleanup"`
		}
		if err := decode(op.request, &body, true); err != nil {
			return reply{}, nil, err
		}
		if !body.Confirm {
			return reply{}, nil, errSandboxCleanupConfirmation
		}
		if !run.TestSite.AllowCleanup || t.State != "created" {
			return reply{}, nil, errSandboxTicketState
		}
	} else if err := decode(op.request, &struct{}{}, true); err != nil {
		return reply{}, nil, err
	}
	view := t.view(op.now)
	if view.Busy {
		return reply{}, nil, errSandboxTicketBusy
	}
	if action == "cleanup" && t.Cleanup == "deleted" || action == "reconcile" && t.State != "pending_confirmation" {
		op.event.Action = ""
		return respond(http.StatusOK, view), nil, nil
	}
	work, err := op.prepareSandboxTicketWork(run, t, action)
	if err != nil {
		return reply{}, nil, err
	}
	if action == "cleanup" {
		work.ticket.Cleanup = "unconfirmed"
	}
	_, err = op.exec(`UPDATE gateway_rudy_sandbox_tickets SET action=$3,action_token=$4,action_deadline=$5,cleanup_state=$6
		WHERE run_id=$1 AND case_id=$2`, run.ID, caseID, action, work.token, work.ticket.deadline, work.ticket.Cleanup)
	return reply{}, work, err
}

func (op *operation) prepareSandboxTicketWork(run rudySandboxRun, t sandboxTicketRecord, action string) (*sandboxTicketWork, error) {
	site, err := op.gateway.sandboxRunTestSite(run)
	if err != nil {
		return nil, err
	}
	token, err := randomID("ticket-")
	if err != nil {
		return nil, err
	}
	t.action, t.deadline = action, op.now.Add(sandboxTicketActionTTL)
	op.rudySandboxAudit(run)
	op.event.ToolID, op.event.Reason, op.event.Outcome = rudysandbox.TicketToolID, t.CaseID, "accepted"
	return &sandboxTicketWork{run: run, site: site, ticket: t, token: token, audit: op.event}, nil
}
