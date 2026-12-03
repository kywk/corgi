package gateway

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type eventActor struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Role string `json:"role,omitempty"`
}

// Task timelines use the same event IDs as audit and export with this
// narrower projection. Neither projection reads request or response data.
type telemetryEvent struct {
	SchemaVersion         int       `json:"schema_version"`
	EventID               string    `json:"event_id"`
	At                    time.Time `json:"at"`
	Action                string    `json:"action"`
	Outcome               string    `json:"outcome"`
	ReasonCode            string    `json:"reason_code"`
	Scope                 Scope     `json:"scope"`
	AgentID               string    `json:"agent_id,omitempty"`
	TaskID                string    `json:"task_id,omitempty"`
	AttemptID             string    `json:"attempt_id,omitempty"`
	NodeID                string    `json:"node_id,omitempty"`
	ToolID                string    `json:"tool_id,omitempty"`
	RequestID             string    `json:"request_id,omitempty"`
	ModelID               string    `json:"model_id,omitempty"`
	PolicyVersion         int64     `json:"policy_version,omitempty"`
	DecisionPolicyVersion int64     `json:"decision_policy_version,omitempty"`
	AgentRevision         int64     `json:"agent_revision,omitempty"`
	AssignmentRevision    int64     `json:"assignment_revision,omitempty"`
	ModelVersion          int64     `json:"model_version,omitempty"`
	LeaseVersion          int64     `json:"lease_version,omitempty"`
	DurationMS            *int64    `json:"duration_ms,omitempty"`
}

type enterpriseEvent struct {
	telemetryEvent
	WorkbenchScope       *workbenchScope       `json:"workbench_scope,omitempty"`
	Actor                *eventActor           `json:"actor,omitempty"`
	CredentialID         string                `json:"credential_id,omitempty"`
	ModelRoute           string                `json:"model_route,omitempty"`
	ResourceID           string                `json:"resource_id,omitempty"`
	DraftID              string                `json:"draft_id,omitempty"`
	DraftVersion         int64                 `json:"draft_version,omitempty"`
	ChangeReasonCode     string                `json:"change_reason_code,omitempty"`
	Revision             int64                 `json:"revision,omitempty"`
	PreviousRevision     int64                 `json:"previous_revision,omitempty"`
	RestoredFromRevision int64                 `json:"restored_from_revision,omitempty"`
	RetentionClass       string                `json:"retention_class,omitempty"`
	BatchID              string                `json:"batch_id,omitempty"`
	CutoffAt             *time.Time            `json:"cutoff_at,omitempty"`
	WindowStartAt        *time.Time            `json:"window_start_at,omitempty"`
	PurgedCount          *int64                `json:"purged_count,omitempty"`
	LifecycleChange      *AgentLifecycleChange `json:"lifecycle_change,omitempty"`
}

type storedEvent struct {
	sequence int64
	enterpriseEvent
}

const telemetryColumns = `
	e.event_id,e.at,e.action,e.outcome,e.reason_code,e.project_id,e.workspace_id,
	e.agent_id,e.task_id,e.attempt_id,e.node_id,e.tool_id,e.request_id,e.model_id,
	e.policy_version,e.decision_policy_version,e.agent_revision,e.assignment_revision,e.model_version,e.lease_version,e.duration_ms`

const enterpriseEventColumns = `e.id,` + telemetryColumns + `,
	e.actor_kind,e.actor_id,e.actor_role,e.credential_id,e.model_route,e.resource_id,e.draft_id,e.draft_version,e.change_reason_code,
	e.revision,e.previous_revision,e.restored_from_revision,e.retention_class,e.batch_id,e.cutoff_at,e.window_start_at,e.purged_count`

func (op *operation) lifecycleAuditColumn() string {
	if !op.canReadAgentLifecycle() {
		return `, NULL::jsonb`
	}
	return `, (SELECT a.lifecycle_change FROM gateway_audit a WHERE a.id=e.id AND e.project_id='' AND e.workspace_id='')`
}

func (e *telemetryEvent) destinations() []any {
	e.SchemaVersion = 1
	return []any{
		&e.EventID, &e.At, &e.Action, &e.Outcome, &e.ReasonCode, &e.Scope.ProjectID, &e.Scope.WorkspaceID,
		&e.AgentID, &e.TaskID, &e.AttemptID, &e.NodeID, &e.ToolID, &e.RequestID, &e.ModelID, &e.PolicyVersion,
		&e.DecisionPolicyVersion, &e.AgentRevision, &e.AssignmentRevision, &e.ModelVersion, &e.LeaseVersion, &e.DurationMS,
	}
}

func scanEnterpriseEvent(row scanner) (storedEvent, error) {
	var e storedEvent
	var actor eventActor
	var lifecycle []byte
	targets := append([]any{&e.sequence}, e.telemetryEvent.destinations()...)
	err := row.Scan(append(targets, &actor.Kind, &actor.ID, &actor.Role,
		&e.CredentialID, &e.ModelRoute, &e.ResourceID, &e.DraftID, &e.DraftVersion, &e.ChangeReasonCode,
		&e.Revision, &e.PreviousRevision, &e.RestoredFromRevision, &e.RetentionClass, &e.BatchID,
		&e.CutoffAt, &e.WindowStartAt, &e.PurgedCount, &lifecycle)...)
	if actor.Kind != "" && actor.ID != "" {
		e.Actor = &actor
	}
	if e.Scope.ProjectID == "" && e.Scope.WorkspaceID != "" {
		e.WorkbenchScope = &workbenchScope{WorkspaceID: e.Scope.WorkspaceID}
		e.Scope = Scope{}
	}
	asUTC(&e.At)
	asUTC(e.CutoffAt)
	asUTC(e.WindowStartAt)
	if err == nil && len(lifecycle) != 0 {
		err = json.Unmarshal(lifecycle, &e.LifecycleChange)
	}
	return e, err
}

type eventFilters struct {
	Action     string     `json:"action,omitempty"`
	Outcome    string     `json:"outcome,omitempty"`
	ReasonCode string     `json:"reason_code,omitempty"`
	TaskID     string     `json:"task_id,omitempty"`
	AttemptID  string     `json:"attempt_id,omitempty"`
	From       *time.Time `json:"from,omitempty"`
	Before     *time.Time `json:"before,omitempty"`
}

func (f *eventFilters) validate() error {
	for _, id := range []string{f.Action, f.ReasonCode, f.TaskID, f.AttemptID} {
		if id != "" && !validID(id) {
			return invalid("Invalid event filter")
		}
	}
	switch f.Outcome {
	case "", "ok", "blocked", "denied", "failed", "unknown":
	default:
		return invalid("Invalid event outcome")
	}
	for _, date := range []*time.Time{f.From, f.Before} {
		if date != nil && date.Year() < 1 {
			return invalid("Invalid event time range")
		}
		asUTC(date)
	}
	if f.From != nil && f.Before != nil && !f.From.Before(*f.Before) {
		return invalid("from must precede before")
	}
	return nil
}

func eventFiltersFromQuery(q url.Values) (eventFilters, error) {
	f := eventFilters{
		Action: q.Get("action"), Outcome: q.Get("outcome"), ReasonCode: q.Get("reason_code"),
		TaskID: q.Get("task_id"), AttemptID: q.Get("attempt_id"),
	}
	for key, target := range map[string]**time.Time{"from": &f.From, "before": &f.Before} {
		if q.Has(key) {
			parsed, err := time.Parse(time.RFC3339Nano, q.Get(key))
			if err != nil {
				return f, invalid("Invalid event time range")
			}
			*target = &parsed
		}
	}
	err := f.validate()
	return f, err
}

// This predicate is shared by audit search, export delivery and expiration of
// checkpoints. Only the fixed fields in eventFilters enter the stored query.
const eventFilterRecord = ` AS f(action text,outcome text,reason_code text,task_id text,attempt_id text,
	"from" timestamptz,"before" timestamptz)`

const eventFilterPredicate = `
	(f.action IS NULL OR e.action=f.action)
	AND (f.outcome IS NULL OR e.outcome=f.outcome)
	AND (f.reason_code IS NULL OR e.reason_code=f.reason_code)
	AND (f.task_id IS NULL OR e.task_id=f.task_id)
	AND (f.attempt_id IS NULL OR e.attempt_id=f.attempt_id)
	AND (f."from" IS NULL OR e.at>=f."from")
	AND (f."before" IS NULL OR e.at<f."before")`

func (f eventFilters) databaseJSON() (string, error) {
	value, err := json.Marshal(f)
	return string(value), err
}

type eventPosition struct {
	at time.Time
	id string
}

var eventIDPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func decodeEventPosition(raw string) (*eventPosition, error) {
	if raw == "" {
		return nil, nil
	}
	if len(raw) > 128 {
		return nil, invalid("Invalid event cursor")
	}
	data, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return nil, invalid("Invalid event cursor")
	}
	stamp, id, ok := strings.Cut(string(data), "|")
	at, err := time.Parse(time.RFC3339Nano, stamp)
	if !ok || err != nil || at.Year() < 1 || !eventIDPattern.MatchString(id) {
		return nil, invalid("Invalid event cursor")
	}
	return &eventPosition{at: at, id: id}, nil
}

func (e telemetryEvent) cursor() string {
	return base64.RawURLEncoding.EncodeToString([]byte(e.At.Format(time.RFC3339Nano) + "|" + e.EventID))
}

func eventPageLimit(q url.Values) (int, error) {
	if !q.Has("limit") {
		return 50, nil
	}
	limit, err := strconv.Atoi(q.Get("limit"))
	if err != nil || limit < 1 || limit > 200 {
		return 0, invalid("Invalid limit")
	}
	return limit, nil
}

func eventQueryValues(raw string, allowed ...string) (url.Values, error) {
	q, err := url.ParseQuery(raw)
	if err != nil {
		return nil, invalid("Invalid query parameters")
	}
	for key, values := range q {
		if len(values) != 1 || !slices.Contains(allowed, key) {
			return nil, invalid("Invalid query parameters")
		}
	}
	return q, nil
}

func auditKeyword(raw string) (string, error) {
	if len(raw) > 256 || !utf8.ValidString(raw) || strings.ContainsRune(raw, 0) {
		return "", invalid("Invalid audit search")
	}
	return strings.TrimSpace(raw), nil
}

const eventScopePredicate = `($2='' OR e.project_id=$2) AND ($3='' OR e.workspace_id=$3)`

const eventKeywordPredicate = `($4='' OR EXISTS (
	SELECT 1 FROM unnest(ARRAY[e.event_id::text,e.action,e.outcome,e.reason_code,e.project_id,e.workspace_id,
		e.actor_id,e.agent_id,e.resource_id,e.task_id,e.attempt_id,e.node_id,e.tool_id,e.request_id,e.credential_id,
		e.model_id,e.model_route,e.draft_id,e.change_reason_code,e.batch_id]) AS field(value)
	WHERE strpos(lower(field.value),lower($4))>0
))`

type auditEventPage struct {
	Events     []enterpriseEvent `json:"events"`
	NextCursor string            `json:"next_cursor,omitempty"`
}

// args starts with the fixed CTE, scope, keyword and pagination parameters.
// Access is a SQL predicate from the authorization layer, before ordering or limiting.
func (op *operation) readAuditEventPage(args []any, access string, limit int) (auditEventPage, error) {
	rows, err := op.rows(`SELECT `+enterpriseEventColumns+op.lifecycleAuditColumn()+` FROM gateway_diagnostic_events e
		CROSS JOIN jsonb_to_record($1::jsonb)`+eventFilterRecord+`
		WHERE e.audit_retained AND (`+access+`) AND `+eventScopePredicate+` AND `+eventFilterPredicate+`
		AND `+eventKeywordPredicate+` AND ($5::timestamptz IS NULL OR (e.at,e.event_id)<($5,$6::uuid))
		ORDER BY e.at DESC,e.event_id DESC LIMIT $7`, args...)
	if err != nil {
		return auditEventPage{}, err
	}
	events, err := collect(rows, scanEnterpriseEvent)
	if err != nil {
		return auditEventPage{}, err
	}
	page := auditEventPage{Events: make([]enterpriseEvent, 0, min(len(events), limit))}
	if len(events) > limit {
		events = events[:limit]
		page.NextCursor = events[limit-1].cursor()
	}
	for _, event := range events {
		page.Events = append(page.Events, event.enterpriseEvent)
	}
	return page, nil
}
