package gateway

import (
	"context"
	"encoding/json"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/whippet/corgi/internal/artifact"
	connector "github.com/whippet/corgi/internal/connector/a2a"
	"github.com/whippet/corgi/internal/registry"
)

type a2aTransport struct{}

var _ RemoteTransport = a2aTransport{}

func (a2aTransport) Exchange(ctx context.Context, r RemoteRequest) (RemoteReport, error) {
	route := registry.Interface{
		URL: r.Endpoint, ProtocolVersion: r.ProtocolVersion, Binding: r.Binding, Tenant: r.Tenant,
	}
	result, err := connector.Exchange(ctx, route, r.Client, connector.Request{
		Operation: r.Operation, DispatchID: r.DispatchID, MessageID: r.MessageID,
		TaskID: r.RemoteTaskID, ContextID: r.RemoteContextID, Input: r.Input,
	})
	if err != nil {
		return RemoteReport{Delivery: "unknown"}, err
	}
	switch v := result.(type) {
	case *a2a.Message:
		if v.ID != "" && v.Role == a2a.MessageRoleAgent {
			report := RemoteReport{Delivery: "delivered", Status: "succeeded", Started: true, RemoteTaskID: string(v.TaskID), RemoteContextID: v.ContextID}
			if !report.appendOutput(v.Parts) {
				report.invalidOutput()
			}
			return report, nil
		}
	case *a2a.Task:
		if v.ID != "" && v.ContextID != "" {
			return upstreamTask(v, r.Operation), nil
		}
	}
	return RemoteReport{Delivery: "unknown"}, nil
}

func upstreamTask(t *a2a.Task, operation string) RemoteReport {
	r := RemoteReport{Delivery: "delivered", RemoteTaskID: string(t.ID), RemoteContextID: t.ContextID, Partial: len(t.Artifacts) > 0}
	switch t.Status.State {
	case a2a.TaskStateSubmitted:
		r.Status = "running"
	case a2a.TaskStateWorking:
		r.Status = "running"
		r.Started = true
	case a2a.TaskStateInputRequired:
		r.Status = "waiting_input"
		r.Started = true
	case a2a.TaskStateAuthRequired:
		r.Status = "waiting_auth"
		r.Started = true
	case a2a.TaskStateCanceled:
		r.Status = "cancelled"
	case a2a.TaskStateRejected:
		r.Status = "rejected"
		if operation == "send" && !r.Partial {
			r.Delivery = "rejected_before_start"
		}
	case a2a.TaskStateFailed:
		r.Status = "failed"
		r.Started = true
	case a2a.TaskStateCompleted:
		r.Status = "succeeded"
		r.Started = true
		r.Partial = false
		for _, a := range t.Artifacts {
			if a == nil || !r.appendOutput(a.Parts) {
				r.invalidOutput()
				break
			}
		}
		if len(t.Artifacts) == 0 {
			r.invalidOutput()
		}
	default:
		r.Delivery = "unknown"
	}
	return r
}

func (r *RemoteReport) invalidOutput() {
	r.Parts = nil
	r.Partial = true
	r.Status = "failed"
}

func (r *RemoteReport) appendOutput(parts a2a.ContentParts) bool {
	if len(parts) == 0 {
		return false
	}
	for _, part := range parts {
		p, ok := upstreamPart(part)
		if !ok {
			return false
		}
		r.Parts = append(r.Parts, p)
	}
	return true
}

func upstreamPart(p *a2a.Part) (artifact.Part, bool) {
	if p == nil {
		return artifact.Part{}, false
	}
	out := artifact.Part{MediaType: p.MediaType}
	switch value := p.Content.(type) {
	case a2a.Text:
		out.Kind = "text"
		out.Body = []byte(value)
		if out.MediaType == "" {
			out.MediaType = "text/plain"
		}
	case a2a.Data:
		body, err := json.Marshal(value.Value)
		if err != nil {
			return artifact.Part{}, false
		}
		out.Kind = "data"
		out.Body = body
		if out.MediaType == "" {
			out.MediaType = "application/json"
		}
	case a2a.Raw:
		out.Kind = "file"
		out.Body = value
		if out.MediaType == "" {
			out.MediaType = "application/octet-stream"
		}
	default:
		// No approved download route exists. Never send the agent's credentials
		// to an artifact URL or silently deliver only the remaining parts.
		return artifact.Part{}, false
	}
	return out, true
}
