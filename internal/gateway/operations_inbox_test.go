package gateway

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestOperationsInboxAuthorization(t *testing.T) {
	d := loadAC00(t)
	for actor, roles := range d.grants(t) {
		var op operation
		op.actor.Assignments = roles
		var kinds []string
		for _, r := range inboxReaders {
			if op.inboxAllowed(r, Scope{}) {
				kinds = append(kinds, r.kind)
			}
		}
		want := map[string]string{"pw01-owner": "provider task budget review key", "pw01-provider": "provider", "pw01-admin": "task budget review key", "pw01-builder": "review", "pw01-finance": "task budget", "pw01-reviewer": ""}
		if strings.Join(kinds, " ") != want[actor] {
			t.Errorf("%s: %v", actor, kinds)
		}
	}
	var op operation
	op.actor.Assignments = d.grants(t)["pw01-admin"]
	op.actor.actionRevocations = []actionRevocation{{Action: workbenchKeyIssue, Scope: d.Review.Scope}}
	for _, r := range inboxReaders {
		if op.inboxAllowed(r, Scope{WorkspaceID: "ws-b", ProjectID: "p"}) || r.kind == "key" && op.inboxAllowed(r, d.Review.Scope) {
			t.Fatal(r.kind)
		}
	}
	for _, q := range []string{"kind=unknown", "project_id=p", "limit=201", "limit=0", "kind=key&kind=key", "from=2026-01-01T00:00:00Z", "before=bad", "cursor="} {
		op.request = httptest.NewRequest("GET", "/?"+q, nil)
		if _, err := getOperationsInbox(&op); err == nil {
			t.Fatal(q)
		}
	}
}

func TestOperationsInboxSourceGap(t *testing.T) {
	out := operationsInbox{AsOf: time.Now().UTC()}
	out.recordSource("key", []inboxItem{{ObjectKey: "partial"}}, context.DeadlineExceeded)
	raw, err := json.Marshal(out.Sources[0])
	if err != nil || strings.Contains(string(raw), "total") || out.Sources[0].LastSuccess != nil || out.Sources[0].Status != "unknown" || len(out.Items) != 0 {
		t.Fatal(string(raw), err)
	}
	out.recordSource("task", nil, nil)
	s := out.Sources[1]
	if s.Status != "ok" || s.Total == nil || *s.Total != 0 || s.LastSuccess == nil || !s.LastSuccess.Equal(out.AsOf) {
		t.Fatal(s)
	}
}

func TestOperationsInboxPagination(t *testing.T) {
	block, err := aes.NewCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	op := operation{now: now, gateway: &Gateway{cipher: aead}}
	op.actor.Assignments = []RoleAssignment{bootstrapAssignment()}
	c, binding, err := op.inboxPosition(url.Values{"limit": {"2"}})
	if err != nil {
		t.Fatal(err)
	}
	projection := func() operationsInbox {
		out := operationsInbox{AsOf: now}
		a := inboxItem{ObjectKey: "same", Scope: Scope{WorkspaceID: "a", ProjectID: "p"}, Severity: "warning", At: now}
		b, older := a, a
		b.Scope.WorkspaceID = "b"
		older.At = now.Add(-time.Hour)
		if out.add("key", []inboxItem{b, older, a, older}) != 2 {
			t.Fatal("wrong unique count")
		}
		out.add("review", []inboxItem{{Severity: "action", At: now}})
		out.add("task", []inboxItem{{Severity: "history", At: now}})
		out.add("budget", []inboxItem{{Severity: "critical", At: older.At}})
		return out
	}
	out := projection()
	if err := out.page(op.gateway, c, binding, 2); err != nil || len(out.Items) != 2 || out.Items[0].Kind != "budget" || out.Items[1].Kind != "review" || out.Next == "" {
		t.Fatal(out, err)
	}
	query := func() url.Values { return url.Values{"limit": {"2"}, "cursor": {out.Next}} }
	c, binding, err = op.inboxPosition(query())
	if err != nil {
		t.Fatal(err)
	}
	second := projection()
	if err := second.page(op.gateway, c, binding, 2); err != nil || len(second.Items) != 2 || second.Items[0].Scope.WorkspaceID != "a" || !second.Items[0].At.Equal(now) || second.Items[1].Scope.WorkspaceID != "b" {
		t.Fatal(second, err)
	}
	changed := projection()
	changed.Items[0].Version = "changed"
	if changed.page(op.gateway, c, binding, 2) == nil {
		t.Fatal("accepted changed snapshot")
	}
	for _, name := range []string{"limit", "kind", "workspace_id", "from", "cursor"} {
		q := query()
		q.Set(name, "changed")
		if _, _, err := op.inboxPosition(q); err == nil {
			t.Fatal(name)
		}
	}
	for _, mutate := range []func(*operation){
		func(o *operation) { o.actor.Actor.ID = "another" },
		func(o *operation) { o.now = now.Add(6 * time.Minute) },
		func(o *operation) { o.actor.actionRevocations = []actionRevocation{{Action: workbenchKeyIssue}} },
	} {
		other := op
		mutate(&other)
		if _, _, err := other.inboxPosition(query()); err == nil {
			t.Fatal("accepted stale cursor")
		}
	}
}

func TestPostgresOperationsInbox(t *testing.T) {
	d := loadAC00(t)
	f, draft := seedAC00(t, d)
	db := f.releaseDB()
	const path = "/admin/operations/inbox?from=2026-01-02T04:00:00Z&before=2026-01-02T05:00:00Z"
	releaseExec(t, db, `UPDATE gateway_keys SET expires_at=now()+interval '6 days'`)
	releaseExec(t, db, `INSERT INTO gateway_cost_budgets(workspace_id,project_id,currency,period,mode,warning_micros,limit_micros)
 VALUES ('ws-a','p','USD','day','hard',0,0),('ws-b','p','USD','day','shadow',0,0),('ws-a','p','TWD','month','shadow',0,1)`)
	read := func(actor, suffix string) operationsInbox {
		t.Helper()
		return unpack[operationsInbox](t, f.releaseWant(200, "GET", path+suffix, actor, nil))
	}
	page := read("pw01-owner", "")
	if len(page.Sources) != 5 {
		t.Fatal(page)
	}
	for _, s := range page.Sources {
		if s.Status != "ok" || s.Total == nil || *s.Total < 1 || s.LastSuccess == nil {
			t.Fatal(s)
		}
	}
	if !slices.ContainsFunc(page.Items, func(i inboxItem) bool { return i.Kind == "review" && i.SourceID == draft }) {
		t.Fatal(page)
	}
	admin := read("pw01-admin", "")
	if len(admin.Sources) != 4 {
		t.Fatal(admin)
	}
	for _, i := range admin.Items {
		if i.Scope.WorkspaceID != "ws-a" {
			t.Fatal(i)
		}
	}
	for _, s := range admin.Sources {
		if s.Total == nil || *s.Total != map[string]int{"task": 1, "key": 2, "review": 1, "budget": 2}[s.Kind] {
			t.Fatal(s)
		}
	}
	f.releaseWant(404, "GET", path+"&workspace_id=ws-b", "pw01-admin", nil)
	if p := read("pw01-finance", "&kind=key"); len(p.Sources)+len(p.Items) != 0 {
		t.Fatal(p)
	}
	limited := read("pw01-admin", "&limit=1")
	releaseExec(t, db, `INSERT INTO gateway_admin_grant_revocations(actor_id,permission,workspace_id,project_id) VALUES ('pw01-admin','key.issue','ws-a','p')`)
	f.releaseWant(400, "GET", path+"&limit=1&cursor="+limited.Next, "pw01-admin", nil)
	if p := read("pw01-admin", "&kind=key"); len(p.Items) != 0 || len(p.Sources) != 1 || p.Sources[0].Total == nil || *p.Sources[0].Total != 0 {
		t.Fatal(p)
	}
	if p := read("pw01-admin", "&kind=key&workspace_id=ws-a&project_id=p"); len(p.Sources) != 0 {
		t.Fatal(p)
	}
	first := read("pw01-owner", "&limit=1")
	next := "&limit=1&cursor=" + first.Next
	second := read("pw01-owner", next)
	if !first.AsOf.Equal(second.AsOf) || len(second.Items) != 1 || second.Items[0] != page.Items[1] {
		t.Fatal(second)
	}
	releaseExec(t, db, "UPDATE gateway_providers SET enabled=false")
	f.releaseWant(400, "GET", path+next, "pw01-owner", nil)
	if p := read("pw01-owner", "&kind=provider"); len(p.Items) != 0 || len(p.Sources) != 1 || p.Sources[0].Total == nil || *p.Sources[0].Total != 0 {
		t.Fatal(p)
	}
	// A failed statement must leave the next source readable.
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	op := operation{ctx: context.Background(), tx: tx, now: time.Now().UTC(), gate: workbenchKeyIssue}
	op.actor.Assignments = []RoleAssignment{bootstrapAssignment()}
	bad := inboxReader{kind: "task", read: func(o *operation, _ Scope, _ statisticsWindow) ([]inboxItem, error) {
		return nil, o.row("SELECT 1/0").Scan(new(int))
	}}
	var out operationsInbox
	for _, r := range []inboxReader{bad, {kind: "key", read: (*operation).inboxKeys}} {
		if err := out.load(&op, r, Scope{}, statisticsWindow{}); err != nil {
			t.Fatal(err)
		}
	}
	raw, _ := json.Marshal(out.Sources[0])
	if strings.Contains(string(raw), "total") || out.Sources[0].Status != "unknown" || out.Sources[1].Status != "ok" || len(out.Items) == 0 {
		t.Fatal(out)
	}
}
