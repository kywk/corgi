package gateway

import (
	"cmp"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"time"
)

type inboxSource struct {
	Kind        string     `json:"kind"`
	Status      string     `json:"status"`
	LastSuccess *time.Time `json:"last_success_at"`
	Total       *int       `json:"total,omitempty"`
}

type inboxItem struct {
	Kind      string    `json:"kind"`
	Scope     Scope     `json:"scope"`
	SourceID  string    `json:"source_id"`
	Version   string    `json:"event_version"`
	Severity  string    `json:"severity"`
	At        time.Time `json:"occurred_at"`
	Reason    string    `json:"reason_code"`
	ObjectKey string    `json:"object_key"`
}

type operationsInbox struct {
	AsOf    time.Time     `json:"as_of"`
	Sources []inboxSource `json:"sources"`
	Items   []inboxItem   `json:"items"`
	Next    string        `json:"next_cursor,omitempty"`
}

type inboxReader struct {
	kind string
	gate Gate
	read func(*operation, Scope, statisticsWindow) ([]inboxItem, error)
}

var inboxReaders = []inboxReader{
	{"provider", workbenchProviderRead, (*operation).inboxProviders},
	{"task", workbenchSettingsRead, (*operation).inboxTasks},
	{"budget", workbenchCostRead, (*operation).inboxBudgets},
	{"review", workbenchPublish, (*operation).inboxReviews},
	{"key", workbenchKeyIssue, (*operation).inboxKeys},
}

func (g *Gateway) getOperationsInbox(r *http.Request) (reply, error) {
	return g.readAdminSnapshot(r, gateSession, getOperationsInbox)
}

func (op *operation) inboxAllowed(reader inboxReader, scope Scope) bool {
	actions := reader.gate.actions()
	if reader.kind == "provider" {
		return scope == (Scope{}) && len(op.assignmentsFor(actions, scope)) > 0
	}
	// All-scope reports are unions of grants, including Workspace-only grants.
	return slices.ContainsFunc(op.actor.Assignments, func(a RoleAssignment) bool {
		if !a.allowsAny(actions) {
			return false
		}
		if scope == (Scope{}) {
			return !op.revokedAction(actions, a.Scope)
		}
		return a.Scope.covers(scope) && !op.revokedAction(actions, scope)
	})
}

func getOperationsInbox(op *operation) (reply, error) {
	q, err := eventQueryValues(op.request.URL.RawQuery, "workspace_id", "project_id", "kind", "from", "before", "limit", "cursor")
	if err != nil {
		return reply{}, err
	}
	limit, err := eventPageLimit(q)
	if err != nil {
		return reply{}, err
	}
	scope := Scope{WorkspaceID: q.Get("workspace_id"), ProjectID: q.Get("project_id")}
	if !scope.valid() || q.Has("workspace_id") && scope.WorkspaceID == "" || q.Has("project_id") && scope.ProjectID == "" ||
		q.Has("kind") && !slices.ContainsFunc(inboxReaders, func(r inboxReader) bool { return r.kind == q.Get("kind") }) {
		return reply{}, invalid("Invalid inbox scope or kind")
	}
	if scope != (Scope{}) {
		if !slices.ContainsFunc(op.actor.Assignments, func(a RoleAssignment) bool { return a.Scope.covers(scope) }) {
			return reply{}, errNotFound
		}
		if err := op.requireExistingScope(scope); err != nil {
			return reply{}, err
		}
		op.selectedScope = &scope
	}
	cursor, binding, err := op.inboxPosition(q)
	if err != nil {
		return reply{}, err
	}
	filters, err := parseStatisticsQuery(q, cursor.AsOf)
	if err != nil {
		return reply{}, err
	}
	out := operationsInbox{AsOf: cursor.AsOf, Sources: []inboxSource{}, Items: []inboxItem{}}
	for _, reader := range inboxReaders {
		if q.Has("kind") && q.Get("kind") != reader.kind || !op.inboxAllowed(reader, scope) {
			continue
		}
		source := *op
		source.gate = reader.gate
		source.now = cursor.AsOf
		if err := out.load(&source, reader, scope, filters.Current); err != nil {
			return reply{}, err
		}
	}
	if err := out.page(op.gateway, cursor, binding, limit); err != nil {
		return reply{}, err
	}
	return respond(http.StatusOK, out), nil
}

// A PostgreSQL statement error aborts the transaction until rollback. Bound
// each source separately so one slow query cannot consume the report timeout.
func (out *operationsInbox) load(op *operation, reader inboxReader, scope Scope, window statisticsWindow) error {
	if _, err := op.exec("SAVEPOINT inbox_source"); err != nil {
		return err
	}
	if _, err := op.exec("SET LOCAL statement_timeout = '750ms'"); err != nil {
		return err
	}
	items, err := reader.read(op, scope, window)
	if err != nil {
		if _, rollbackErr := op.exec("ROLLBACK TO SAVEPOINT inbox_source"); rollbackErr != nil {
			return rollbackErr
		}
	}
	if _, releaseErr := op.exec("RELEASE SAVEPOINT inbox_source"); releaseErr != nil {
		return releaseErr
	}
	out.recordSource(reader.kind, items, err)
	return nil
}

func (out *operationsInbox) recordSource(kind string, items []inboxItem, err error) {
	source := inboxSource{Kind: kind, Status: "unknown"}
	if err == nil {
		source.Status = "ok"
		source.LastSuccess = &out.AsOf
		n := out.add(kind, items)
		source.Total = &n
	}
	out.Sources = append(out.Sources, source)
}

func (out *operationsInbox) add(kind string, items []inboxItem) int {
	type key struct {
		scope  Scope
		object string
	}
	latest := make(map[key]int)
	for _, item := range items {
		item.Kind = kind
		item.At = item.At.UTC()
		k := key{item.Scope, item.ObjectKey}
		if i, ok := latest[k]; ok {
			prev := out.Items[i]
			if item.At.After(prev.At) || item.At.Equal(prev.At) && item.Version > prev.Version {
				out.Items[i] = item
			}
		} else {
			latest[k] = len(out.Items)
			out.Items = append(out.Items, item)
		}
	}
	return len(latest)
}

func inboxOrder(a, b inboxItem) int {
	rank := func(i inboxItem) int {
		switch i.Severity {
		case "critical":
			return 0
		case "action":
			return 1
		case "warning":
			return 2
		}
		return 3
	}
	return cmp.Or(cmp.Compare(rank(a), rank(b)), b.At.Compare(a.At), cmp.Compare(a.Kind, b.Kind),
		cmp.Compare(a.Scope.WorkspaceID, b.Scope.WorkspaceID), cmp.Compare(a.Scope.ProjectID, b.Scope.ProjectID), cmp.Compare(a.ObjectKey, b.ObjectKey))
}

// No persistent snapshot state. Authenticate the effective grants and query
// as associated data, then verify the entire visible projection on each page.
type inboxCursor struct {
	AsOf   time.Time
	Offset int
	Digest string
}

func inboxDigest(value any) string {
	raw, _ := json.Marshal(value)
	sum := sha256.Sum256(raw)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func (op *operation) inboxPosition(q url.Values) (inboxCursor, string, error) {
	raw, present := q["cursor"]
	q.Del("cursor")
	var revocations []string
	for _, r := range op.actor.actionRevocations {
		revocations = append(revocations, inboxDigest(r))
	}
	slices.Sort(revocations)
	binding := inboxDigest([]any{op.actor.AdminIdentity, revocations, q.Encode()})
	c := inboxCursor{AsOf: op.now}
	if !present {
		return c, binding, nil
	}
	bad := invalid("Invalid or expired inbox cursor")
	if raw[0] == "" || len(raw[0]) > 512 {
		return c, "", bad
	}
	sealed, err := base64.RawURLEncoding.Strict().DecodeString(raw[0])
	if err != nil {
		return c, "", bad
	}
	plain, err := op.gateway.openCredential("operations/inbox", binding, sealed)
	if err != nil || json.Unmarshal([]byte(plain), &c) != nil || c.Offset <= 0 || op.now.Sub(c.AsOf) > 5*time.Minute {
		return c, "", bad
	}
	return c, binding, nil
}

func (out *operationsInbox) page(g *Gateway, c inboxCursor, binding string, limit int) error {
	slices.SortFunc(out.Items, inboxOrder)
	if c.Offset == 0 && len(out.Items) <= limit {
		return nil
	}
	// Hash in order without buffering a second copy of the full JSON response.
	h := sha256.New()
	encoder := json.NewEncoder(h)
	if err := encoder.Encode(out.Sources); err != nil {
		return err
	}
	for i := range out.Items {
		if err := encoder.Encode(&out.Items[i]); err != nil {
			return err
		}
	}
	digest := base64.RawURLEncoding.EncodeToString(h.Sum(nil))
	if c.Offset > 0 && (c.Digest != digest || c.Offset >= len(out.Items)) {
		return invalid("Inbox snapshot changed, restart pagination")
	}
	out.Items = out.Items[c.Offset:]
	if len(out.Items) > limit {
		c.Offset += limit
		c.Digest = digest
		raw, err := json.Marshal(c)
		if err != nil {
			return err
		}
		sealed, err := g.sealCredential("operations/inbox", binding, string(raw))
		if err != nil {
			return err
		}
		out.Next = base64.RawURLEncoding.EncodeToString(sealed)
		out.Items = out.Items[:limit]
	}
	return nil
}

func (op *operation) inboxRows(query string, args ...any) ([]inboxItem, error) {
	rows, err := op.rows(query, args...)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (inboxItem, error) {
		var i inboxItem
		err := row.Scan(&i.Scope.WorkspaceID, &i.Scope.ProjectID, &i.SourceID, &i.Version, &i.Severity, &i.At, &i.Reason, &i.ObjectKey)
		return i, err
	})
}

func (op *operation) inboxProviders(_ Scope, _ statisticsWindow) ([]inboxItem, error) {
	return op.inboxRows(`SELECT '','',p.id,concat_ws('/',p.version,p.sync_sequence,p.session_epoch),'critical',
		COALESCE(CASE WHEN p.available_until<=$1 THEN p.available_until END,p.last_sync_attempt_at,p.last_seen_at,$1::timestamptz),
		'provider_unavailable',p.id FROM gateway_providers p WHERE p.enabled AND NOT EXISTS
		(SELECT 1 FROM gateway_provider_availability a WHERE a.provider_id=p.id AND (a.available_until IS NULL OR a.available_until>$1))`, op.now)
}

func (op *operation) inboxTasks(_ Scope, w statisticsWindow) ([]inboxItem, error) {
	args := []any{w.From, w.Before}
	allowed := op.scopeFilter(op.gate, &args, "t.workspace_id", "t.project_id")
	return op.inboxRows(`SELECT t.workspace_id,t.project_id,t.id,extract(epoch FROM t.updated_at)::text,'history',
		t.updated_at,COALESCE(NULLIF(t.reason_code,''),'task_failed'),t.id FROM gateway_tasks t
		WHERE t.status='failed' AND t.created_at>=$1 AND t.created_at<$2 AND `+taskExecutionKind+`='production' AND `+allowed, args...)
}

func (op *operation) inboxBudgets(scope Scope, _ statisticsWindow) ([]inboxItem, error) {
	alerts, err := op.costBudgetAlerts(scope, "")
	if err != nil {
		return nil, err
	}
	var items []inboxItem
	for _, b := range alerts {
		if b.Status == "normal" {
			continue
		}
		severity := "warning"
		if b.Status == "hard_limit_reached" {
			severity = "critical"
		}
		items = append(items, inboxItem{Scope: Scope{WorkspaceID: b.WorkspaceID, ProjectID: b.ProjectID}, SourceID: b.Currency,
			Version: inboxDigest(b), Severity: severity, At: b.PeriodStart, Reason: b.Status, ObjectKey: b.Currency})
	}
	return items, nil
}

func (op *operation) inboxReviews(scope Scope, _ statisticsWindow) ([]inboxItem, error) {
	from, args := op.pendingReleaseDrafts(scope)
	return op.inboxRows(`SELECT COALESCE(d.workspace_id,''),COALESCE(d.project_id,''),d.id,
		concat_ws('/',d.version,d.preflight->>'preflight_id'),'action',d.updated_at,'pending_review',d.agent_id||'/'||d.id `+from, args...)
}

func (op *operation) inboxKeys(_ Scope, _ statisticsWindow) ([]inboxItem, error) {
	args := []any{op.now}
	allowed := op.scopeFilter(op.gate, &args, "k.workspace_id", "c.project_id")
	return op.inboxRows(`SELECT k.workspace_id,c.project_id,k.id,concat_ws('/',extract(epoch FROM k.expires_at),m.days),'warning',
		greatest(k.created_at,k.expires_at-m.days*interval '24 hours'),'key_expiring_'||m.days||'d',k.id
		FROM gateway_keys k JOIN gateway_consumers c USING(workspace_id,lineage_id) CROSS JOIN LATERAL (SELECT CASE WHEN k.expires_at<=$1::timestamptz+interval '24 hours' THEN 1
		WHEN k.expires_at<=$1::timestamptz+interval '168 hours' THEN 7 ELSE 30 END AS days) m
		WHERE c.enabled AND k.revoked_at IS NULL AND k.expires_at>$1 AND k.expires_at<=$1::timestamptz+interval '720 hours'
		AND (k.revoke_after IS NULL OR k.revoke_after>$1) AND `+allowed, args...)
}
