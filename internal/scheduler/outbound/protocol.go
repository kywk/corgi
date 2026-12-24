package outbound

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
)

const AgentRuntimeExtURI = "https://corgi.internal/ext/agent-runtime/v1"

const (
	FrameRegister       = "register"
	FrameHeartbeat      = "heartbeat"
	FrameA2ARequest     = "a2a.request"
	FrameA2AEvent       = "a2a.event"
	FrameA2AResponse    = "a2a.response"
	FrameDispatchRoster = "dispatch.roster"
	FrameAck            = "ack"
	FrameError          = "error"
)

var (
	ErrInvalidPayload = errors.New("outbound: invalid payload")
	ErrUnauthorized   = errors.New("outbound: unauthorized")
	ErrUnavailable    = errors.New("outbound: agent offline or no available slots")
	ErrAckTimeout     = errors.New("outbound: dispatch ack timeout")
)

type Frame struct {
	FrameType     string          `json:"frameType"`
	CorrelationID string          `json:"correlationId,omitempty"`
	Payload       json.RawMessage `json:"payload,omitempty"`
}

func ValidFrameType(ft string) bool {
	switch ft {
	case FrameClaim, FrameStop, FrameRegister, FrameHeartbeat, FrameA2ARequest, FrameA2AEvent,
		FrameA2AResponse, FrameDispatchRoster, FrameAck, FrameError:
		return true
	default:
		return false
	}
}

type CrewMember struct {
	Name           string   `json:"name"`
	Skills         []string `json:"skills,omitempty"`
	ModelProfile   string   `json:"modelProfile,omitempty"`
	MaxSlots       int      `json:"maxSlots"`
	AvailableSlots int      `json:"availableSlots"`
}

type RuntimeMeta struct {
	Role           string       `json:"role,omitempty"`
	ModelProfile   string       `json:"modelProfile,omitempty"`
	Skills         []string     `json:"skills,omitempty"`
	MaxSlots       int          `json:"maxSlots"`
	AvailableSlots int          `json:"availableSlots"`
	Crew           []CrewMember `json:"crew,omitempty"`
}

// RuntimeState is the Redis HA representation stored under runtime:agent:<ws>:<proj>:<agent>.
type RuntimeState struct {
	AvailableSlots int          `json:"availableSlots"`
	MaxSlots       int          `json:"maxSlots"`
	ModelProfile   string       `json:"modelProfile,omitempty"`
	Skills         []string     `json:"skills,omitempty"`
	Crew           []CrewMember `json:"crew,omitempty"`
	Role           string       `json:"role,omitempty"`
	UpdatedAt      time.Time    `json:"updatedAt"`
}

type RegisterPayload struct {
	AgentCard   json.RawMessage `json:"agentCard,omitempty"`
	Card        *a2a.AgentCard  `json:"-"`
	RuntimeMeta RuntimeMeta     `json:"runtimeMeta,omitempty"`
	Metadata    map[string]any  `json:"metadata,omitempty"`
}

type HeartbeatPayload struct {
	AvailableSlots *int           `json:"availableSlots,omitempty"`
	MaxSlots       *int           `json:"maxSlots,omitempty"`
	ModelProfile   string         `json:"modelProfile,omitempty"`
	Skills         []string       `json:"skills,omitempty"`
	Crew           []CrewMember   `json:"crew,omitempty"`
	RuntimeMeta    *RuntimeMeta   `json:"runtimeMeta,omitempty"`
	Metadata       map[string]any `json:"metadata,omitempty"`
}

type A2ARequestPayload struct {
	WorkspaceID    string                 `json:"workspaceId,omitempty"`
	ProjectID      string                 `json:"projectId,omitempty"`
	AgentID        string                 `json:"agentId,omitempty"`
	Operation      string                 `json:"operation,omitempty"`
	TaskID         string                 `json:"taskId,omitempty"`
	ContextID      string                 `json:"contextId,omitempty"`
	ParentTaskID   string                 `json:"parentTaskId,omitempty"`
	AttemptID      string                 `json:"attemptId,omitempty"`
	Version        int64                  `json:"version,omitempty"`
	Alias          string                 `json:"alias,omitempty"`
	Message        *a2a.Message           `json:"message,omitempty"`
	Input          json.RawMessage        `json:"input,omitempty"`
	Config         *a2a.SendMessageConfig `json:"config,omitempty"`
	Metadata       map[string]any         `json:"metadata,omitempty"`
	LeaseExpiresAt *time.Time             `json:"leaseExpiresAt,omitempty"`
}

type EventStatus struct {
	State     string       `json:"state"`
	Message   *a2a.Message `json:"message,omitempty"`
	Timestamp *time.Time   `json:"timestamp,omitempty"`
}

type A2AEventPayload struct {
	TaskID    string          `json:"taskId"`
	ContextID string          `json:"contextId,omitempty"`
	AttemptID string          `json:"attemptId,omitempty"`
	Version   int64           `json:"version,omitempty"`
	Kind      string          `json:"kind,omitempty"`
	Status    *EventStatus    `json:"status,omitempty"`
	Artifact  *a2a.Artifact   `json:"artifact,omitempty"`
	Artifacts []*a2a.Artifact `json:"artifacts,omitempty"`
	Output    json.RawMessage `json:"output,omitempty"`
	Append    bool            `json:"append,omitempty"`
	LastChunk bool            `json:"lastChunk,omitempty"`
	Final     bool            `json:"final,omitempty"`
	Metadata  map[string]any  `json:"metadata,omitempty"`
}

type RosterQueryPayload struct {
	ParentTaskID   string   `json:"parentTaskId,omitempty"`
	RequiredSkills []string `json:"requiredSkills,omitempty"`
	PreferredModel string   `json:"preferredModel,omitempty"`
	IncludeOffline bool     `json:"includeOffline,omitempty"`
}

type RosterWorker struct {
	AgentID        string       `json:"agentId"`
	Alias          string       `json:"alias"`
	Name           string       `json:"name,omitempty"`
	Role           string       `json:"role"`
	Online         bool         `json:"online"`
	ModelProfile   string       `json:"modelProfile,omitempty"`
	Skills         []string     `json:"skills,omitempty"`
	MaxSlots       int          `json:"maxSlots"`
	AvailableSlots int          `json:"availableSlots"`
	Crew           []CrewMember `json:"crew,omitempty"`
	LastSeenAt     *time.Time   `json:"lastSeenAt,omitempty"`
}

type RosterResponsePayload struct {
	Workers []RosterWorker `json:"workers"`
}

type AckPayload struct {
	StoppedAtMs         int64          `json:"stoppedAtMs,omitempty"`
	ReleasedAtMs        int64          `json:"releasedAtMs,omitempty"`
	Cancellations       []ExecutionRef `json:"cancellations,omitempty"`
	SessionID           string         `json:"sessionId,omitempty"`
	InstanceID          string         `json:"instanceId,omitempty"`
	HeartbeatIntervalMs int64          `json:"heartbeatIntervalMs,omitempty"`
	AttemptID           string         `json:"attemptId,omitempty"`
	TaskID              string         `json:"taskId,omitempty"`
	Status              string         `json:"status,omitempty"`
}

type ErrorPayload struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type TaskEvent struct {
	TaskID    string         `json:"taskId"`
	ContextID string         `json:"contextId,omitempty"`
	AttemptID string         `json:"attemptId,omitempty"`
	Status    string         `json:"status,omitempty"`
	Artifact  *a2a.Artifact  `json:"artifact,omitempty"`
	Append    bool           `json:"append,omitempty"`
	LastChunk bool           `json:"lastChunk,omitempty"`
	Final     bool           `json:"final,omitempty"`
	Metadata  map[string]any `json:"metadata,omitempty"`
	Timestamp time.Time      `json:"timestamp"`
}
