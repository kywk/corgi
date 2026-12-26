// Package monitoring computes statistics over deduplicated, already authorized
// facts. Callers select one scope (including any version filters) before use.
package monitoring

import "time"

// Window includes Start and excludes End.
type Window struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

type TaskKey struct {
	WorkspaceID string `json:"workspaceId"`
	ProjectID   string `json:"projectId"`
	TaskID      string `json:"taskId"`
}

type AgentKey struct {
	WorkspaceID     string `json:"workspaceId"`
	SourceProjectID string `json:"sourceProjectId"`
	AgentID         string `json:"agentId"`
}

type Outcome string

const (
	Success           Outcome = "success"
	Failure           Outcome = "failure"
	ExecutionTimeout  Outcome = "execution_timeout"
	AttributedOffline Outcome = "attributed_offline"
	Cancelled         Outcome = "cancelled"
	GatewayError      Outcome = "gateway_error"
	AwaitingInput     Outcome = "awaiting_input"
	QueueTimeout      Outcome = "queue_timeout"
	Unknown           Outcome = "unknown"
)

type TaskFact struct {
	TaskKey
	Inactive        bool      `json:"-"` // Status rules out live work even when completion time is unknown.
	ParentTaskID    string    `json:"parentTaskId,omitempty"`
	SourceProjectID string    `json:"sourceProjectId"`
	Target          string    `json:"target"`
	Revision        string    `json:"revision"`
	GroupID         string    `json:"groupId,omitempty"`
	AcceptedAt      time.Time `json:"acceptedAt"`
	CompletedAt     time.Time `json:"completedAt"`
	Outcome         Outcome   `json:"outcome"`
	QueueMS         *int64    `json:"queueMs"`  // cumulative, excluding waits for input
	QueuedAt        time.Time `json:"queuedAt"` // current queue entry only
	Deadline        time.Time `json:"deadline"`
}

type Versions struct {
	Agent   string `json:"agent"`
	Skill   string `json:"skill"`
	Harness string `json:"harness"`
}

// AttemptFact flags must reflect dispatch history before applying filters.
// Reason must be a safe reason code, never raw diagnostic text.
type AttemptFact struct {
	TaskKey
	AttemptID    string    `json:"attemptId"`
	Agent        AgentKey  `json:"agent"`
	Versions     Versions  `json:"versions"`
	DispatchedAt time.Time `json:"dispatchedAt"`
	StartedAt    time.Time `json:"startedAt"`
	EndedAt      time.Time `json:"endedAt"`
	Outcome      Outcome   `json:"outcome"`
	Reason       string    `json:"reason,omitempty"`
	First        bool      `json:"first"`
	Retry        bool      `json:"retry"`
	Reassigned   bool      `json:"reassigned"`
}

type CapacityInterval struct {
	Window
	Agent    AgentKey `json:"agent"`
	Online   bool     `json:"online"`
	Slots    int      `json:"slots"`
	Occupied int      `json:"occupied"`
	Complete bool     `json:"complete"`
}

type Facts struct {
	Tasks         []TaskFact           `json:"tasks"`
	Attempts      []AttemptFact        `json:"attempts"`
	Capacity      []CapacityInterval   `json:"capacity"`
	CompleteSince map[string]time.Time `json:"completeSince,omitempty"`
	UpdatedAt     time.Time            `json:"updatedAt"`
}

// Rate.Value is a fraction, nil for an empty denominator.
type Rate struct {
	Numerator   int      `json:"numerator"`
	Denominator int      `json:"denominator"`
	Value       *float64 `json:"value"`
}

type Distribution struct {
	Coverage  Rate     `json:"coverage"`
	TotalMS   float64  `json:"totalMs"`
	AverageMS *float64 `json:"averageMs"`
	P50MS     *float64 `json:"p50Ms"`
	P95MS     *float64 `json:"p95Ms"`
	P99MS     *float64 `json:"p99Ms"`
}

type Results struct {
	Success  Rate            `json:"success"`
	Failure  Rate            `json:"failure"`
	Coverage Rate            `json:"coverage"`
	Outcomes map[Outcome]int `json:"outcomes"`
}

type Capacity struct {
	Observations           int      `json:"observations"`
	MissingReason          string   `json:"missingReason,omitempty"`
	SlotSeconds            float64  `json:"slotSeconds"`
	OccupiedSlotSeconds    float64  `json:"occupiedSlotSeconds"`
	BusyRate               *float64 `json:"busyRate"`
	PeakConcurrency        int      `json:"peakConcurrency"`
	AverageIdleSeconds     *float64 `json:"averageIdleSeconds"`
	SaturatedSeconds       float64  `json:"saturatedSeconds"`
	SaturationPeriods      int      `json:"saturationPeriods"`
	LongestHighLoadSeconds float64  `json:"longestHighLoadSeconds"`
}

type Summary struct {
	TimeZone            string               `json:"timeZone"`
	Window              Window               `json:"window"`
	ExternalCalls       int                  `json:"externalCalls"`
	Delegations         int                  `json:"delegations"`
	Attempts            int                  `json:"attempts"`
	Completed           int                  `json:"completed"`
	CompletedPerHour    float64              `json:"completedPerHour"`
	Service             Results              `json:"service"` // external tasks only
	Target              Results              `json:"target"`  // all tasks
	Agent               Results              `json:"agent"`
	RetryRate           Rate                 `json:"retryRate"`
	ReassignmentRate    Rate                 `json:"reassignmentRate"`
	FirstSuccessRate    Rate                 `json:"firstSuccessRate"`
	Response            Distribution         `json:"response"`
	Queue               Distribution         `json:"queue"`
	AttemptDuration     Distribution         `json:"attemptDuration"`
	FailureReasons      map[string]int       `json:"failureReasons"`
	ConsecutiveFailures int                  `json:"consecutiveFailures"`
	Capacity            Capacity             `json:"capacity"`
	CompleteSince       map[string]time.Time `json:"completeSince,omitempty"`
	UpdatedAt           time.Time            `json:"updatedAt"`
}

type Comparison struct {
	Current  Summary `json:"current"`
	Previous Summary `json:"previous"`
}

type Snapshot struct {
	Agent        AgentKey `json:"agent"`
	Connected    bool     `json:"connected"`
	Dispatchable bool     `json:"dispatchable"`
	Slots        int      `json:"slots"`
	Occupied     int      `json:"occupied"`
	Utilization  *float64 `json:"utilization"`
}

type Live struct {
	At                 time.Time     `json:"at"`
	Agents             []Snapshot    `json:"agents"`
	Queued             int           `json:"queued"`
	LongestWaitSeconds float64       `json:"longestWaitSeconds"`
	TimeoutRisk        []TaskKey     `json:"timeoutRisk"`
	Dispatched         []AttemptFact `json:"dispatched"`
	Running            []AttemptFact `json:"running"`
	ActiveTasks        []TaskFact    `json:"activeTasks"`
	Recent             []Summary     `json:"recent"`
}

type Insight struct {
	Code      string    `json:"code"`
	Severity  string    `json:"severity"`
	Metric    string    `json:"metric"`
	Window    Window    `json:"window"`
	Samples   int       `json:"samples"`
	Value     float64   `json:"value"`
	Threshold float64   `json:"threshold"`
	Baseline  *Window   `json:"baseline,omitempty"`
	Tasks     []TaskKey `json:"tasks"`
}

// HeatCell pools local hours across dates. Weekday is nil for the daily
// profile. Missing evidence in any constituent bucket suppresses utilization.
type HeatCell struct {
	Weekday   *time.Weekday `json:"weekday,omitempty"`
	Hour      int           `json:"hour"`
	Completed int           `json:"completed"`
	Hours     float64       `json:"hours"`
	BusyRate  *float64      `json:"busyRate"`
}

// BreakdownKey identifies the actual upstream, optional entry and versions.
type BreakdownKey struct {
	Agent     AgentKey `json:"agent"`
	ProjectID string   `json:"projectId,omitempty"`
	Target    string   `json:"target,omitempty"`
	Revision  string   `json:"revision,omitempty"`
	Versions  Versions `json:"versions"`
}

type Breakdown struct {
	BreakdownKey
	Comparison
}
