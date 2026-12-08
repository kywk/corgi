package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"
)

const sandboxTicketTimeout = 3 * time.Second

type sandboxSiteResponse struct {
	status int
	id     string
}

// sandboxSiteRequest uses only the approved collection URL. The adapter looks
// up and removes tickets by the Gateway work ID, with a ticket ID fence on DELETE.
func (g *Gateway) sandboxSiteRequest(ctx context.Context, work sandboxTicketWork, method string) sandboxSiteResponse {
	deadline := time.Now().Add(sandboxTicketTimeout)
	if method == http.MethodPost && work.run.Deadline.Before(deadline) {
		deadline = work.run.Deadline
	}
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	destination := work.site.endpoint
	var body io.Reader
	if method == http.MethodPost {
		payload, err := json.Marshal(struct {
			WorkID string `json:"work_id"`
			Title  string `json:"title"`
		}{work.ticket.WorkID, work.title})
		if err != nil {
			return sandboxSiteResponse{}
		}
		body = bytes.NewReader(payload)
	} else {
		query := destination.Query()
		query.Set("work_id", work.ticket.WorkID)
		if method == http.MethodDelete {
			query.Set("ticket_id", work.ticket.TicketID)
		}
		destination.RawQuery = query.Encode()
	}
	r, err := http.NewRequestWithContext(ctx, method, destination.String(), body)
	if err != nil {
		return sandboxSiteResponse{}
	}
	r.Header.Set("Authorization", "Bearer "+work.site.credential)
	r.Header.Set("Accept", "application/json")
	switch method {
	case http.MethodPost:
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Idempotency-Key", work.ticket.WorkID)
		// A lost response is reconciled by lookup. Disable transport replay of a sent body.
		r.GetBody = nil
	case http.MethodDelete:
		r.Header.Set("Idempotency-Key", work.ticket.WorkID+"/cleanup")
	}
	resp, err := g.sandboxTicketHTTP.Do(r)
	if err != nil {
		return sandboxSiteResponse{}
	}
	defer resp.Body.Close()
	result := sandboxSiteResponse{status: resp.StatusCode}
	if (method == http.MethodPost && (resp.StatusCode == http.StatusCreated || resp.StatusCode == http.StatusOK)) ||
		(method == http.MethodGet && resp.StatusCode == http.StatusOK) {
		const maxReceipt = 8 << 10
		raw, err := io.ReadAll(io.LimitReader(resp.Body, maxReceipt+1))
		var receipt struct {
			WorkID   string `json:"work_id"`
			TicketID string `json:"ticket_id"`
		}
		if err == nil && len(raw) <= maxReceipt && json.Unmarshal(raw, &receipt) == nil &&
			receipt.WorkID == work.ticket.WorkID && validID(receipt.TicketID) {
			result.id = receipt.TicketID
		}
	}
	return result
}

func (g *Gateway) runSandboxTicket(ctx context.Context, work sandboxTicketWork) (reply, error) {
	// The Gateway has already committed the authorization and operation record.
	// Settle the same work even when the initiating client loses its response.
	ctx, cancel := context.WithDeadline(context.WithoutCancel(ctx), work.ticket.deadline)
	defer cancel()
	t := work.ticket
	var reconciled bool
	switch t.action {
	case "create":
		created := g.sandboxSiteRequest(ctx, work, http.MethodPost)
		switch {
		case created.id != "":
			t.TicketID = created.id
		case created.status == http.StatusUnprocessableEntity:
			t.State, t.Cleanup = "rejected", "not_applicable"
		default:
			t.TicketID = g.sandboxSiteRequest(ctx, work, http.MethodGet).id
			reconciled = true
		}
	case "reconcile":
		t.TicketID = g.sandboxSiteRequest(ctx, work, http.MethodGet).id
		reconciled = true
	case "cleanup":
		result := g.sandboxSiteRequest(ctx, work, http.MethodDelete)
		switch result.status {
		case http.StatusNoContent:
			t.Cleanup = "deleted"
		case 0:
			t.Cleanup = "unconfirmed"
		default:
			t.Cleanup = "failed"
		}
	}
	if t.action != "cleanup" && t.TicketID != "" {
		t.State, t.Cleanup = "created", "retained"
		if work.site.AllowCleanup {
			t.Cleanup = "pending"
		}
	}
	settle, done := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer done()
	err := g.evaluationTx(settle, func(op *operation) error {
		if reconciled {
			t.ReconciledAt = &op.now
		}
		result, err := op.exec(`UPDATE gateway_rudy_sandbox_tickets SET state=$4,ticket_id=$5,cleanup_state=$6,action='',reconciled_at=$7
			WHERE run_id=$1 AND case_id=$2 AND action_token=$3 AND action<>'' AND action_deadline>$8`,
			work.run.ID, t.CaseID, work.token, t.State, t.TicketID, t.Cleanup, t.ReconciledAt, op.now)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return errSandboxTicketBusy
		}
		event := work.audit
		event.At, event.Action, event.Outcome = op.now, event.Action+".result", t.State
		if t.action == "cleanup" {
			event.Outcome = t.Cleanup
		}
		return op.audit(event)
	})
	if err != nil {
		return reply{}, err
	}
	if t.action == "create" {
		return respond(http.StatusOK, t.answer()), nil
	}
	t.action = ""
	return respond(http.StatusOK, t.sandboxTicketView), nil
}
