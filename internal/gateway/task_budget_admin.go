package gateway

import (
	"database/sql"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type taskBudgetTarget struct {
	Scope     string `json:"scope"`
	SubjectID string `json:"subject_id"`
	Period    string `json:"period"`
	Currency  string `json:"currency"`
}

type taskBudgetReport struct {
	taskBudgetTarget
	From     time.Time `json:"from"`
	Before   time.Time `json:"before"`
	Mode     string    `json:"mode"`
	Limit    int64     `json:"limit_minor,string"`
	Version  int64     `json:"version"`
	Settled  string    `json:"settled_minor"`
	Reserved string    `json:"reserved_minor"`
	State    string    `json:"state"`
}

type taskBudgetChange struct {
	taskBudgetTarget
	Mode     string `json:"mode"`
	Limit    string `json:"limit_minor"`
	Expected *int64 `json:"expected_version"`
	Reason   string `json:"reason"`
}

func (b taskBudgetTarget) authorize(op *operation, write bool) (string, error) {
	w, err := op.pathWorkspace(workbenchCostRead)
	if err != nil {
		return "", err
	}
	if !validID(b.SubjectID) || !agentCurrency.MatchString(b.Currency) || (b.Period != "day" && b.Period != "month") {
		return "", invalid("Invalid task budget target")
	}
	// A rollup cannot subtract a hidden project without exposing it by difference.
	// Require unrevoked aggregate authority for every contributing local project.
	manage := write || b.Scope == "parent"
	if manage {
		if err := op.authorizeScope(workbenchBudgetWrite, w.ID, ""); err != nil {
			return "", err
		}
	}
	for _, r := range op.actor.actionRevocations {
		if r.Scope.WorkspaceID == w.ID && r.Scope.ProjectID != "" && (r.Action == workbenchCostRead || manage && r.Action == workbenchBudgetWrite) &&
			(b.Scope != "child" || r.Scope.ProjectID == b.SubjectID) {
			return "", errNotFound
		}
	}
	var query string
	switch b.Scope {
	case "workspace":
		if b.SubjectID != w.ID {
			return "", errNotFound
		}
		return w.ID, nil
	case "key":
		query = "SELECT 1 FROM gateway_key_lineages WHERE workspace_id=$1 AND lineage_id=$2"
	case "parent":
		query = "SELECT 1 FROM gateway_projects WHERE workspace_id=$1 AND id=$2 AND NOT is_subproject"
	case "child":
		query = "SELECT 1 FROM gateway_subproject_epochs WHERE workspace_id=$1 AND project_id=$2 LIMIT 1"
		if write {
			query = "SELECT 1 FROM gateway_subprojects WHERE workspace_id=$1 AND project_id=$2 AND archived_at IS NULL FOR UPDATE"
		}
	default:
		return "", invalid("Invalid task budget scope")
	}
	var exists int
	err = op.row(query, w.ID, b.SubjectID).Scan(&exists)
	if err != nil {
		return "", missing(err)
	}
	return w.ID, nil
}

func (b taskBudgetTarget) report(op *operation, w string, at time.Time) (reply, error) {
	out := taskBudgetReport{taskBudgetTarget: b, Mode: "none", State: "normal"}
	out.From, out.Before = (costBudget{Period: b.Period}).window(at)
	// Read policy and exposure in one snapshot. PostgreSQL keeps the sums as
	// numeric even when an unlimited aggregate exceeds a single bigint.
	err := op.row(taskFeeUsage+`SELECT coalesce(mode,'none'),coalesce(limit_minor,0),coalesce(version,0),
 settled::text,reserved::text,CASE WHEN unpriced THEN 'unpriced'
 WHEN settled+reserved>=limit_minor THEN mode||'_limit_reached' ELSE 'normal' END
 FROM usage LEFT JOIN gateway_task_budgets ON workspace_id=$1 AND scope=$2
 AND subject_id=$3 AND period=$8 AND currency=$4`, w, b.Scope, b.SubjectID, b.Currency, out.From, out.Before, "", b.Period).
		Scan(&out.Mode, &out.Limit, &out.Version, &out.Settled, &out.Reserved, &out.State)
	if err != nil {
		return reply{}, err
	}
	return respond(http.StatusOK, out), nil
}

func getTaskBudget(op *operation) (reply, error) {
	q, err := eventQueryValues(op.request.URL.RawQuery, "scope", "subject_id", "period", "currency", "at")
	if err != nil {
		return reply{}, err
	}
	at := op.now
	if q.Has("at") {
		at, err = time.Parse(time.RFC3339, q.Get("at"))
		if err != nil || at.UTC().Year() < 1 || at.UTC().Year() >= 9999 {
			return reply{}, invalid("Invalid budget date")
		}
	}
	b := taskBudgetTarget{q.Get("scope"), q.Get("subject_id"), q.Get("period"), q.Get("currency")}
	w, err := b.authorize(op, false)
	if err != nil {
		return reply{}, err
	}
	return b.report(op, w, at)
}

func putTaskBudget(op *operation) (reply, error) {
	if !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
	var b taskBudgetChange
	if err := decode(op.request, &b, false); err != nil {
		return reply{}, err
	}
	limit, err := strconv.ParseInt(b.Limit, 10, 64)
	b.Reason = strings.TrimSpace(b.Reason)
	if op.request.URL.RawQuery != "" || err != nil || !costUnsigned.MatchString(b.Limit) ||
		b.Expected == nil || *b.Expected < 0 || (b.Mode != "hard" && b.Mode != "shadow") ||
		b.Reason == "" || utf8.RuneCountInString(b.Reason) > 256 || strings.ContainsRune(b.Reason, 0) {
		return reply{}, invalid("Invalid task budget change")
	}
	w, err := b.authorize(op, true)
	if err != nil {
		return reply{}, err
	}
	if err = op.lockTaskBudget(w, b.Scope, b.SubjectID, b.Period, b.Currency); err != nil {
		return reply{}, err
	}
	args := []any{w, b.Scope, b.SubjectID, b.Period, b.Currency, b.Mode, limit, op.now}
	query := `INSERT INTO gateway_task_budgets(workspace_id,scope,subject_id,period,currency,mode,limit_minor,updated_at,version)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,1) ON CONFLICT DO NOTHING RETURNING version`
	if *b.Expected != 0 {
		query = `UPDATE gateway_task_budgets SET mode=$6,limit_minor=$7,updated_at=$8,version=version+1
 WHERE workspace_id=$1 AND scope=$2 AND subject_id=$3 AND period=$4 AND currency=$5 AND version=$9 RETURNING version`
		args = append(args, *b.Expected)
	}
	err = op.row(query, args...).Scan(&op.event.Revision)
	if err == sql.ErrNoRows {
		return reply{}, errVersion
	}
	if err != nil {
		return reply{}, err
	}
	op.event.ResourceID = strings.Join([]string{b.Scope, b.SubjectID, b.Period, b.Currency}, "/")
	op.event.PreviousRevision = *b.Expected
	op.event.Reason = b.Reason
	return b.report(op, w, op.now)
}
