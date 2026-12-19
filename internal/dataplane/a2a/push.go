package a2a

import (
	"context"
	"slices"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/whippet/corgi/internal/protocol"
)

func (h handler) push(ctx context.Context, id a2a.TaskID, action string, c protocol.PushConfig) ([]protocol.PushConfig, error) {
	if id == "" || ((action == "get" || action == "delete") && c.ID == "") {
		return nil, a2a.ErrInvalidParams
	}
	p, err := h.service.Resolve(ctx, protocol.Target{Alias: h.alias, Action: "read", TaskID: string(id)})
	if err != nil {
		return nil, apiError(err)
	}
	if !p.Push {
		return nil, a2a.ErrPushNotificationNotSupported
	}
	configs, err := h.service.Push(ctx, h.alias, string(id), action, c)
	return configs, apiError(err)
}

func (h handler) oneConfig(ctx context.Context, id a2a.TaskID, action string, c protocol.PushConfig) (*a2a.PushConfig, error) {
	configs, err := h.push(ctx, id, action, c)
	if err != nil {
		return nil, err
	}
	if len(configs) != 1 {
		return nil, a2a.ErrInternalError
	}
	return &a2a.PushConfig{TaskID: id, ID: configs[0].ID, URL: configs[0].URL}, nil
}

func (h handler) CreateTaskPushConfig(ctx context.Context, r *a2a.PushConfig) (*a2a.PushConfig, error) {
	if r.URL == "" {
		return nil, a2a.ErrInvalidParams
	}
	if r.Auth != nil || r.Token != "" {
		return nil, a2a.ErrUnsupportedOperation
	}
	return h.oneConfig(ctx, r.TaskID, "create", protocol.PushConfig{ID: r.ID, URL: r.URL})
}
func (h handler) GetTaskPushConfig(ctx context.Context, r *a2a.GetTaskPushConfigRequest) (*a2a.PushConfig, error) {
	return h.oneConfig(ctx, r.TaskID, "get", protocol.PushConfig{ID: r.ID})
}
func (h handler) DeleteTaskPushConfig(ctx context.Context, r *a2a.DeleteTaskPushConfigRequest) error {
	_, err := h.push(ctx, r.TaskID, "delete", protocol.PushConfig{ID: r.ID})
	return err
}

func (h handler) ListTaskPushConfigs(ctx context.Context, r *a2a.ListTaskPushConfigRequest) (*a2a.ListTaskPushConfigResponse, error) {
	if r.PageSize < 0 || r.PageSize > 100 {
		return nil, a2a.ErrInvalidParams
	}
	configs, err := h.push(ctx, r.TaskID, "list", protocol.PushConfig{})
	if err != nil {
		return nil, err
	}
	if r.PageToken != "" {
		i := slices.IndexFunc(configs, func(c protocol.PushConfig) bool { return c.ID == r.PageToken })
		if i < 0 {
			return nil, a2a.ErrInvalidParams
		}
		configs = configs[i+1:]
	}
	out := &a2a.ListTaskPushConfigResponse{Configs: []*a2a.PushConfig{}}
	if r.PageSize > 0 && len(configs) > r.PageSize {
		configs = configs[:r.PageSize]
		out.NextPageToken = configs[len(configs)-1].ID
	}
	for _, c := range configs {
		out.Configs = append(out.Configs, &a2a.PushConfig{TaskID: r.TaskID, ID: c.ID, URL: c.URL})
	}
	return out, nil
}
