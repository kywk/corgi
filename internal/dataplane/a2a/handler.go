// Package a2a exposes an authenticated publication through the A2A 1.0 bindings.
package a2a

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2acrypto"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
	"github.com/whippet/corgi/internal/protocol"
)

type handler struct {
	service     protocol.TargetService
	alias, base string
	signer      *a2acrypto.Signer
	extensions  map[string]bool
	evidence    Evidence
}

var _ a2asrv.RequestHandler = handler{}

func card(p protocol.Publication, url string) *a2a.AgentCard {
	return &a2a.AgentCard{
		Name: p.Alias, Version: p.Version, Description: p.Capability,
		SupportedInterfaces: []*a2a.AgentInterface{
			a2a.NewAgentInterface(url+"/http/v1", a2a.TransportProtocolHTTPJSON),
			a2a.NewAgentInterface(url+"/a2a", a2a.TransportProtocolJSONRPC),
		},
		Capabilities:      a2a.AgentCapabilities{ExtendedAgentCard: true, Extensions: []a2a.AgentExtension{{URI: ReceiptURI}, {URI: ResourcesURI}}, Streaming: p.Streaming, PushNotifications: p.Push},
		DefaultInputModes: []string{"application/json"}, DefaultOutputModes: []string{"application/json"},
		Skills:               []a2a.AgentSkill{{ID: p.Alias, Name: p.Alias, Description: p.Capability, Tags: []string{p.Capability}}},
		SecuritySchemes:      a2a.NamedSecuritySchemes{"bearer": a2a.HTTPAuthSecurityScheme{Scheme: "bearer"}},
		SecurityRequirements: a2a.SecurityRequirementsOptions{{"bearer": {}}},
	}
}

func (h handler) publication(ctx context.Context) (protocol.Publication, error) {
	pubs, err := h.service.Discover(ctx, h.alias)
	if err != nil {
		return protocol.Publication{}, apiError(err)
	}
	for _, p := range pubs {
		if p.Alias == h.alias {
			return p, nil
		}
	}
	return protocol.Publication{}, a2a.ErrTaskNotFound
}

func (h handler) GetExtendedAgentCard(ctx context.Context, _ *a2a.GetExtendedAgentCardRequest) (*a2a.AgentCard, error) {
	p, err := h.publication(ctx)
	if err != nil {
		return nil, err
	}
	c := card(p, h.base)
	raw, err := json.Marshal(c)
	if err != nil {
		return nil, a2a.ErrInternalError
	}
	sig, err := h.signer.Sign(ctx, raw)
	if err != nil {
		return nil, a2a.ErrInternalError
	}
	c.Signatures = []a2a.AgentCardSignature{*sig}
	return c, nil
}

func apiError(err error) error {
	var target *protocol.TargetError
	if errors.As(err, &target) {
		// Preserve the standard A2A status and add the Gateway reason for SDK cache invalidation.
		status := apiError(target.Err)
		return a2a.NewError(status, status.Error()).WithDetails(map[string]any{"reason": target.Reason})
	}
	switch {
	case err == nil:
		return nil
	case errors.Is(err, protocol.ErrInvalid), errors.Is(err, protocol.ErrState):
		return a2a.ErrInvalidParams
	case errors.Is(err, protocol.ErrMissing):
		return a2a.ErrTaskNotFound
	case errors.Is(err, protocol.ErrDenied):
		return a2a.ErrUnauthorized
	case errors.Is(err, protocol.ErrAuth):
		return a2a.ErrUnauthenticated
	default:
		return a2a.ErrInternalError
	}
}

func (h handler) send(ctx context.Context, r *a2a.SendMessageRequest, stream bool) (protocol.Task, protocol.Publication, error) {
	var empty protocol.Task
	if r.Message == nil {
		return empty, protocol.Publication{}, a2a.ErrInvalidParams
	}
	action := "invoke"
	if r.Message.TaskID != "" {
		action = "resume"
	}
	p, err := h.service.Resolve(ctx, protocol.Target{Alias: h.alias, Action: action, TaskID: string(r.Message.TaskID), MessageID: r.Message.ID})
	if err != nil {
		return empty, p, apiError(err)
	}
	if stream && !p.Streaming {
		return empty, p, a2a.ErrUnsupportedOperation
	}
	if c := r.Config; c != nil {
		if c.PushConfig != nil {
			if !p.Push {
				return empty, p, a2a.ErrPushNotificationNotSupported
			}
			if c.PushConfig.URL == "" || c.PushConfig.TaskID != "" && c.PushConfig.TaskID != r.Message.TaskID {
				return empty, p, a2a.ErrInvalidParams
			}
			if c.PushConfig.Auth != nil || c.PushConfig.Token != "" {
				return empty, p, a2a.ErrUnsupportedOperation
			}
		}
		if len(c.AcceptedOutputModes) > 0 && !slices.Contains(c.AcceptedOutputModes, "application/json") && !slices.Contains(c.AcceptedOutputModes, "*/*") {
			return empty, p, a2a.ErrUnsupportedContentType
		}
		if c.HistoryLength != nil && *c.HistoryLength < 0 {
			return empty, p, a2a.ErrInvalidParams
		}
	}
	msg, err := message(h.alias, r.Message)
	if err != nil {
		return empty, p, err
	}
	msg.Resolution = p.Resolution
	t, err := h.service.Send(ctx, msg)
	if err == nil && r.Config != nil && r.Config.PushConfig != nil {
		cfg := *r.Config.PushConfig
		cfg.TaskID = a2a.TaskID(t.ID)
		if _, err := h.CreateTaskPushConfig(ctx, &cfg); err != nil {
			return t, p, err
		}
	}
	return t, p, apiError(err)
}

func (h handler) SendMessage(ctx context.Context, r *a2a.SendMessageRequest) (a2a.SendMessageResult, error) {
	t, p, err := h.send(ctx, r, false)
	if err != nil {
		return nil, err
	}
	if r.Config != nil && r.Config.ReturnImmediately {
		return h.task(ctx, t)
	}
	if p.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, p.Timeout)
		defer cancel()
	}
	err = h.service.Watch(ctx, h.alias, t.ID, func(next protocol.Task) error { t = next; return nil })
	// Expiring the wait leaves the accepted task running and queryable.
	if err != nil && !(errors.Is(err, context.DeadlineExceeded) && ctx.Err() == context.DeadlineExceeded) {
		return nil, apiError(err)
	}
	return h.task(ctx, t)
}
