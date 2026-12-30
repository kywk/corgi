package outbound

import (
	"cmp"
	"encoding/json"
	"strings"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/whippet/corgi/internal/scheduler"
)

// ParseRegisterPayload validates an A2A AgentCard and extracts agent-runtime/v1 metadata.
// Accepts either a direct A2A AgentCard JSON or an envelope { agentCard, runtimeMeta?, metadata? }.
func ParseRegisterPayload(raw json.RawMessage, expectedRole string) (RegisterPayload, error) {
	if len(raw) == 0 || !json.Valid(raw) {
		return RegisterPayload{}, ErrInvalidPayload
	}
	var env RegisterPayload
	if err := json.Unmarshal(raw, &env); err != nil {
		return RegisterPayload{}, ErrInvalidPayload
	}
	cardBytes := env.AgentCard
	if len(cardBytes) == 0 {
		cardBytes = raw
	}
	var card a2a.AgentCard
	if err := json.Unmarshal(cardBytes, &card); err != nil || strings.TrimSpace(card.Name) == "" {
		return RegisterPayload{}, ErrInvalidPayload
	}
	env.AgentCard = cardBytes
	env.Card = &card

	meta, err := extractRuntimeMeta(&card, env.Metadata, env.RuntimeMeta, expectedRole)
	if err != nil {
		return RegisterPayload{}, err
	}
	env.RuntimeMeta = meta
	return env, nil
}

func extractRuntimeMeta(card *a2a.AgentCard, md map[string]any, fallback RuntimeMeta, expectedRole string) (RuntimeMeta, error) {
	var meta RuntimeMeta
	var found bool
	for _, ext := range card.Capabilities.Extensions {
		if ext.URI == AgentRuntimeExtURI {
			if err := decodeRuntimeObject(ext.Params, &meta); err != nil {
				return RuntimeMeta{}, err
			}
			found = true
			break
		}
	}
	if !found && len(md) > 0 {
		if rawExt, ok := md[AgentRuntimeExtURI]; ok && rawExt != nil {
			if err := decodeRuntimeObject(rawExt, &meta); err != nil {
				return RuntimeMeta{}, err
			}
			found = true
		}
	}
	if !found {
		meta = fallback
	}
	return normalizeRuntimeMeta(meta, expectedRole)
}

func decodeRuntimeObject(src any, dst *RuntimeMeta) error {
	if src == nil {
		return nil
	}
	b, err := json.Marshal(src)
	if err != nil {
		return ErrInvalidPayload
	}
	if err := json.Unmarshal(b, dst); err != nil {
		return ErrInvalidPayload
	}
	return nil
}

func normalizeRuntimeMeta(meta RuntimeMeta, expectedRole string) (RuntimeMeta, error) {
	meta.Role = cmp.Or(meta.Role, expectedRole, "worker")
	if meta.Role != "worker" && meta.Role != "manager" {
		return RuntimeMeta{}, ErrInvalidPayload
	}
	if expectedRole != "" && meta.Role != expectedRole {
		return RuntimeMeta{}, ErrInvalidPayload
	}
	if meta.MaxSlots == 0 && meta.AvailableSlots == 0 {
		meta.MaxSlots = 1
		meta.AvailableSlots = 1
	}
	if meta.MaxSlots < 1 || meta.AvailableSlots < 0 || meta.AvailableSlots > meta.MaxSlots {
		return RuntimeMeta{}, ErrInvalidPayload
	}
	for _, c := range meta.Crew {
		if !validCrew(c) {
			return RuntimeMeta{}, ErrInvalidPayload
		}
	}
	return meta, nil
}

func validCrew(c CrewMember) bool {
	return strings.TrimSpace(c.Name) != "" && c.MaxSlots >= 0 && c.AvailableSlots >= 0 && (c.MaxSlots == 0 || c.AvailableSlots <= c.MaxSlots)
}

// ParseHeartbeatPayload decodes heartbeat updates from top-level fields, runtimeMeta, or metadata[AgentRuntimeExtURI].
func ParseHeartbeatPayload(raw json.RawMessage) (HeartbeatPayload, error) {
	if len(raw) == 0 {
		return HeartbeatPayload{}, nil
	}
	if !json.Valid(raw) {
		return HeartbeatPayload{}, ErrInvalidPayload
	}
	var hb HeartbeatPayload
	if err := json.Unmarshal(raw, &hb); err != nil {
		return HeartbeatPayload{}, ErrInvalidPayload
	}
	if hb.RuntimeMeta != nil {
		applyRuntimeDefaults(&hb, *hb.RuntimeMeta)
	} else if rawExt, ok := hb.Metadata[AgentRuntimeExtURI]; ok && rawExt != nil {
		var meta RuntimeMeta
		if err := decodeRuntimeObject(rawExt, &meta); err != nil {
			return HeartbeatPayload{}, err
		}
		applyRuntimeDefaults(&hb, meta)
	}
	if hb.MaxSlots != nil && *hb.MaxSlots < 1 {
		return HeartbeatPayload{}, ErrInvalidPayload
	}
	if hb.AvailableSlots != nil && *hb.AvailableSlots < 0 {
		return HeartbeatPayload{}, ErrInvalidPayload
	}
	return hb, nil
}

func applyRuntimeDefaults(hb *HeartbeatPayload, meta RuntimeMeta) {
	if hb.AvailableSlots == nil && (meta.AvailableSlots > 0 || meta.MaxSlots > 0) {
		v := meta.AvailableSlots
		hb.AvailableSlots = &v
	}
	if hb.MaxSlots == nil && meta.MaxSlots > 0 {
		v := meta.MaxSlots
		hb.MaxSlots = &v
	}
	if hb.ModelProfile == "" {
		hb.ModelProfile = meta.ModelProfile
	}
	if len(hb.Skills) == 0 {
		hb.Skills = meta.Skills
	}
	if len(hb.Crew) == 0 {
		hb.Crew = meta.Crew
	}
}

// NormalizeTaskState maps A2A wire state strings (both lowercase and TASK_STATE_*) to scheduler.Status.
func NormalizeTaskState(s string) (scheduler.Status, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "submitted", "task_state_submitted":
		return scheduler.Submitted, true
	case "working", "task_state_working":
		return scheduler.Working, true
	case "input-required", "task_state_input_required":
		return scheduler.InputRequired, true
	case "completed", "task_state_completed":
		return scheduler.Completed, true
	case "failed", "task_state_failed":
		return scheduler.Failed, true
	case "canceled", "task_state_canceled":
		return scheduler.Canceled, true
	case "rejected", "task_state_rejected":
		return scheduler.Rejected, true
	default:
		return "", false
	}
}
