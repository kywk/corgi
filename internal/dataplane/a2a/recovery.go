package a2a

import (
	"context"
	"encoding/base64"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/whippet/corgi/internal/protocol"
)

const RecoveryURI = "https://corgi.internal/ext/recovery/v1"

type initialReader interface {
	LookupInitial(context.Context, string, string) (protocol.Task, bool, error)
}

func localOutbound(p Route) bool {
	if p.Remote != nil || p.RemoteMember != nil || p.RemoteTask != "" || len(p.Members) == 0 {
		return false
	}
	for _, m := range p.Members {
		if m.ConnectionMode != "outbound" {
			return false
		}
	}
	return true
}

func (s *dispatch) lookupInitial(ctx context.Context, alias, id string) (protocol.Task, bool, error) {
	repo, ok := s.repo.(initialReader)
	if !ok || !s.Key.Allows("read", alias) {
		return protocol.Task{}, false, s.recoverable(ctx, protocol.Target{Alias: alias, Action: "read"})
	}
	t, found, err := repo.LookupInitial(ctx, alias, id)
	if err != nil {
		return protocol.Task{}, false, err
	}
	if !found {
		// Unknown is an answer about this target, so it must still resolve.
		return protocol.Task{}, false, s.recoverable(ctx, protocol.Target{Alias: alias, Action: "read"})
	}
	if t.ID == "" || t.Alias != alias {
		return protocol.Task{}, false, protocol.ErrDenied
	}
	if err := s.recoverable(ctx, protocol.Target{Alias: alias, Action: "read", TaskID: t.ID}); err != nil {
		return protocol.Task{}, false, err
	}
	return t, true, nil
}

// recoverable accepts only local Outbound. With a TaskID it judges the revision
// that the task was created with, even when its members are disabled by now.
func (s *dispatch) recoverable(ctx context.Context, q protocol.Target) error {
	p, err := s.route(ctx, q)
	if err != nil {
		return err
	}
	if _, ok := s.repo.(initialReader); !ok || !localOutbound(p) && !(p.PinnedOutbound && p.RemoteTask == "") {
		return protocol.ErrDenied
	}
	return nil
}

type initialLookup func(context.Context, string, string) (protocol.Task, bool, error)

type recoveryRequest struct {
	id     string
	header http.Header
	lookup initialLookup
}

func (h *handler) configureRecovery(w http.ResponseWriter, r *http.Request, lookup initialLookup, count int) bool {
	ids := r.Header.Values("Corgi-Message-Id")
	if count == 0 && len(ids) == 0 {
		return true
	}
	if count != 1 || len(ids) != 1 {
		return false
	}
	if r.Pattern != restPath || r.Method != "GET" || r.PathValue("operation") != "v1/tasks" || r.URL.RawQuery != "pageSize=1" || lookup == nil {
		return false
	}
	id, ok := decodeMessageID(ids[0])
	if !ok {
		return false
	}
	h.recovery = &recoveryRequest{id, w.Header(), lookup}
	return true
}

func decodeMessageID(encoded string) (string, bool) {
	raw, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
	if err != nil || len(raw) == 0 || !utf8.Valid(raw) || strings.ContainsAny(encoded, "\r\n") || strings.IndexByte(string(raw), 0) >= 0 {
		return "", false
	}
	return string(raw), true
}

func (h handler) authorizedEvents(ctx context.Context, send func(a2a.Event, error) bool) func(a2a.Event, error) bool {
	if h.checkRead == nil {
		return send
	}
	return func(event a2a.Event, err error) bool {
		if err != nil {
			return send(nil, err)
		}
		if denied := h.checkRead(ctx, h.alias); denied != nil {
			send(nil, apiError(denied))
			return false
		}
		return send(event, nil)
	}
}

func (h handler) recoverTasks(ctx context.Context) (*a2a.ListTasksResponse, error) {
	r := h.recovery
	t, found, err := r.lookup(ctx, h.alias, r.id)
	if err != nil {
		return nil, apiError(err)
	}
	out := &a2a.ListTasksResponse{Tasks: []*a2a.Task{}, PageSize: 1}
	result := "unknown"
	if found {
		item, err := h.task(ctx, t)
		if err != nil {
			return nil, err
		}
		out.Tasks = append(out.Tasks, item)
		out.TotalSize = 1
		result = "found"
	}
	if h.checkRead != nil {
		if err := h.checkRead(ctx, h.alias); err != nil {
			return nil, apiError(err)
		}
	}
	r.header.Add("A2A-Extensions", RecoveryURI)
	r.header.Set("Corgi-Lookup", result)
	return out, nil
}
