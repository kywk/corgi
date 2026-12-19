package artifact

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/whippet/corgi/internal/testdb"
)

var owner = Owner{"w", "prj_029a4321-0000-4000-a000-000000000001", "c", "u"}
var answer = Ref{"t", "answer"}
var parts = []Part{
	{"text", "text/plain", []byte("摘要")},
	{"data", "application/json", []byte(`{"summary":"ok"}`)},
	{"file", "application/octet-stream", []byte("tiny")},
	{"file", "application/octet-stream", []byte("large payload")},
}

func fixture(t *testing.T, db *sql.DB) *Store {
	t.Helper()
	l, err := OpenLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	schema, err := (&jsonschema.Schema{Type: "object", Required: []string{"summary"}, Properties: map[string]*jsonschema.Schema{"summary": {Type: "string"}}}).Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(db, Config{
		Local: l, Backend: "local", InlineBytes: 4, MaxBytes: 1024, TemporaryTTL: time.Minute, MaxTTL: time.Hour, LinkTTL: time.Minute,
		SigningKey: bytes.Repeat([]byte{1}, 32), DownloadURL: "https://example.invalid/file", AllowPersistent: true,
		Validate: func(_ context.Context, _ Ref, ps []Part) (string, error) {
			for _, p := range ps {
				if p.Kind == "data" {
					if err := ValidateJSON(schema, p.Body); err != nil {
						return "", err
					}
				}
			}
			return digest([]byte("contract")), nil
		},
		Authorize: func(context.Context, Owner, Ref, string, []Info) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAT11ValidationAndStorage(t *testing.T) {
	s := fixture(t, &sql.DB{})
	ctx := t.Context()
	for _, bad := range []Part{
		{"text", "text/plain", []byte{0xff}},
		{"data", "application/json", []byte("{")},
		{"data", "application/json", []byte(`{"summary":3}`)},
		{"file", "application/octet-stream", make([]byte, 1025)},
	} {
		if _, err := s.Prepare(ctx, answer, []Part{bad}, Policy{}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid part: %v", err)
		}
	}
	l := s.cfg.Local.(*Local)
	info, err := inspect(parts[3])
	if err != nil {
		t.Fatal(err)
	}
	key := info.SHA256
	if err := verifyUpload(ctx, l, key, parts[3].Body, info); err != nil {
		t.Fatal(err)
	}
	if err := l.Put(ctx, key, []byte("overwrite")); err == nil {
		t.Fatal("overwrite")
	}
	if err := l.root.WriteFile(key, bytes.Repeat([]byte("!"), int(info.Size)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readVerified(ctx, l, key, info); !errors.Is(err, ErrStorage) {
		t.Fatal("corrupt download")
	}
	for range 2 {
		if err := l.Delete(ctx, key); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAT12RetentionAndLinks(t *testing.T) {
	s := fixture(t, &sql.DB{})
	now := time.Now().Truncate(time.Microsecond)
	s.now = func() time.Time { return now }
	for _, p := range []Policy{{Retention: "timed", TTL: 2 * time.Hour}, {Retention: "persistent"}} {
		if _, _, err := s.expiry(p); err == nil {
			t.Fatal("unapproved policy")
		}
	}
	mode, end, err := s.expiry(Policy{})
	if err != nil || mode != "metadata" || end.Sub(now) != time.Minute {
		t.Fatal("default retention")
	}
	_, end, err = s.expiry(Policy{Retention: "timed", TTL: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	link, err := s.link(owner, &record{ref: answer, expiry: sql.NullTime{Time: *end, Valid: true}}, 3)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if q.Get("project") != owner.Project {
		t.Fatal("download link missing project")
	}
	wrong := u.Query()
	wrong.Set("project", "another")
	if _, _, _, err := s.parse(owner, wrong); err == nil {
		t.Fatal("accepted substituted project")
	}
	if _, _, until, err := s.parse(owner, q); err != nil || !until.Equal(*end) {
		t.Fatal("link must expire with content")
	}
	other := owner
	other.Principal = "other"
	if _, _, _, err := s.parse(other, q); err == nil {
		t.Fatal("wrong principal")
	}
	q.Set("part", "2")
	if _, _, _, err := s.parse(owner, q); err == nil {
		t.Fatal("tampered URL")
	}
	now = *end
	if _, _, _, err := s.parse(owner, u.Query()); err == nil {
		t.Fatal("expired link")
	}
}

func TestAT11AT12Postgres(t *testing.T) {
	for _, backend := range []string{"local", "s3"} {
		t.Run(backend, func(t *testing.T) { checkDelivery(t, backend) })
	}
}

func checkDelivery(t *testing.T, backend string) {
	db, err := sql.Open("postgres", testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	exec := func(q string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	exec(`
	     INSERT INTO gateway_workspaces(id,name) VALUES ('w','W');
	     INSERT INTO gateway_projects(workspace_id,id,name,background,policy,policy_version,limits)
	     VALUES ('w','prj_029a4321-0000-4000-a000-000000000001','P','','{}',1,'{}');
	     INSERT INTO gateway_policy_versions VALUES ('w','prj_029a4321-0000-4000-a000-000000000001',1,'{}','{}');
	     INSERT INTO gateway_access_clients(workspace_id,id,enabled,name) VALUES ('w','ac_service',true,'service');
        INSERT INTO gateway_access_client_projects(workspace_id,access_client_id,project_id,enabled,actions,targets)
        VALUES ('w','ac_service','prj_029a4321-0000-4000-a000-000000000001',true,'{invoke,resume,read}','{*}');
        INSERT INTO gateway_consumers(access_client_id,id,workspace_id,project_id) VALUES ('ac_service','c','w','prj_029a4321-0000-4000-a000-000000000001');
	     INSERT INTO gateway_principals VALUES ('w','prj_029a4321-0000-4000-a000-000000000001','c','u','delegated','issuer','user');
	     INSERT INTO gateway_contexts(workspace_id,project_id,consumer_id,principal_id,context_id) VALUES ('w','prj_029a4321-0000-4000-a000-000000000001','c','u','ctx');
	     INSERT INTO gateway_providers(id,kind,name,endpoint,enabled)
	     VALUES ('provider','openai_compatible','Provider','https://example.invalid',true);
	     INSERT INTO gateway_provider_models(provider_id,model_id) VALUES ('provider','model');
	     INSERT INTO gateway_company_agents(id,name,enabled,capability,pricing_kind,price_amount_minor,price_currency,
	     provider_id,model_id,model_route,model_requests,tools,harness,skills)
	     VALUES ('m','Managed',true,'summary','free',0,'','provider','model','gateway',1,'{}','local','{}');
	     INSERT INTO gateway_agent_grants VALUES ('w','m',true,1,'approved');
	     INSERT INTO gateway_project_agents(workspace_id,project_id,agent_id,provider_id,model_id,company_revision,allow_project_customization)
	     VALUES ('w','prj_029a4321-0000-4000-a000-000000000001','m','provider','model',1,false);
	     INSERT INTO gateway_contracts VALUES ('w','prj_029a4321-0000-4000-a000-000000000001','summary');
	     INSERT INTO gateway_contract_versions VALUES ('w','prj_029a4321-0000-4000-a000-000000000001','summary',1,'{}','{}','{}','{}','none','required',60,'{}');
	     INSERT INTO gateway_publications(workspace_id,project_id,id,alias,tool_name) VALUES ('w','prj_029a4321-0000-4000-a000-000000000001','pub','summary','summary');
	     INSERT INTO gateway_publication_revisions(workspace_id,project_id,publication_id,revision,
	     contract_id,contract_version,agent_id,group_id,strategy,member_count)
	     VALUES ('w','prj_029a4321-0000-4000-a000-000000000001','pub',1,'summary',1,'m',NULL,'ordered',1);
	     INSERT INTO gateway_publication_members VALUES ('w','prj_029a4321-0000-4000-a000-000000000001','pub',1,'m',1,'managed',1,1,NULL);
	     INSERT INTO gateway_tasks(id,workspace_id,project_id,consumer_id,principal_id,publication_id,publication_revision,
	     a2a_context_id,user_id,capability,tools,model_requests,input,background,policy_version,status,idempotency_key,request_hash,created_at,updated_at)
	     VALUES ('t','w','prj_029a4321-0000-4000-a000-000000000001','c','u','pub',1,'ctx','u','summary','{}',0,'','',1,'succeeded','msg','hash',now(),now());`)
	s := fixture(t, db)
	if backend == "s3" {
		s.cfg.S3 = testBucket(t)
		s.cfg.Backend = backend
	}
	timed, keep := Ref{"t", "timed"}, Ref{"t", "keep"}
	prepare := func(r Ref, p Policy, ps []Part) *Prepared {
		t.Helper()
		a, err := s.Prepare(ctx, r, ps, p)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	a := prepare(answer, Policy{}, parts)
	b := prepare(timed, Policy{Retention: "timed", TTL: time.Hour}, parts[:1])
	c := prepare(keep, Policy{Retention: "persistent", PersistentApproved: true}, parts[:1])
	orphan := prepare(Ref{"t", "rollback"}, Policy{}, parts[3:])
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, item := range []*Prepared{a, b, c} {
		if err := item.Attach(ctx, tx); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	tx, err = db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := orphan.Attach(ctx, tx); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	other := owner
	other.Principal = "other"
	if _, err := s.load(ctx, other, answer); !errors.Is(err, ErrDenied) {
		t.Fatalf("principal mismatch: %v", err)
	}
	if err := s.Deliver(ctx, owner, answer.Task, func([]Result) error { return context.Canceled }); !errors.Is(err, context.Canceled) {
		t.Fatalf("interruption: %v", err)
	}
	var link *url.URL
	err = s.Deliver(ctx, owner, answer.Task, func(rs []Result) error {
		if len(rs) != 3 || len(rs[0].Parts) != 4 {
			t.Fatal("incomplete response")
		}
		for i, p := range rs[0].Parts {
			if p.SHA256 != digest(parts[i].Body) || i < 3 && !bytes.Equal(p.Body, parts[i].Body) {
				t.Fatal("wrong payload")
			}
		}
		var err error
		link, err = url.Parse(rs[0].Parts[3].URL)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	auth := s.cfg.Authorize
	s.cfg.Authorize = func(context.Context, Owner, Ref, string, []Info) error { return ErrDenied }
	if err := s.Download(ctx, owner, link.Query(), &out); !errors.Is(err, ErrDenied) || out.Len() != 0 {
		t.Fatal("revoked")
	}
	s.cfg.Authorize = auth
	if err := s.Download(ctx, owner, link.Query(), &out); err != nil || !bytes.Equal(out.Bytes(), parts[3].Body) {
		t.Fatalf("download: %v", err)
	}
	if _, err := s.load(ctx, owner, answer); !errors.Is(err, ErrDenied) {
		t.Fatal("replay")
	}
	exec(`UPDATE gateway_artifacts SET expires_at=now()-interval '1 minute' WHERE artifact_id='timed';
	     UPDATE gateway_artifact_objects SET expires_at=now()-interval '1 minute' WHERE state='staged'`)
	if _, err := s.load(ctx, owner, timed); !errors.Is(err, ErrDenied) {
		t.Fatal("expired")
	}
	if err := s.Sweep(ctx, 10); err != nil {
		t.Fatal(err)
	}
	if _, err := s.load(ctx, owner, keep); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{a.parts[3].key, orphan.parts[0].key} {
		if _, err := s.backend(backend).Get(ctx, key); err == nil || backend == "local" && !errors.Is(err, os.ErrNotExist) {
			t.Fatal("object not deleted")
		}
	}
	var clean bool
	err = db.QueryRow(`SELECT count(*)=5 AND count(inline_body)=0 AND count(purged_at)=5
	     FROM gateway_artifact_parts WHERE artifact_id IN ('answer','timed')`).Scan(&clean)
	if err != nil || !clean {
		t.Fatalf("purged metadata: %v", err)
	}

	err = db.QueryRow(`SELECT count(*)>0 AND bool_and(to_jsonb(e)::text NOT LIKE '%large payload%'
      AND to_jsonb(e)::text NOT LIKE '%sig=%') FROM gateway_task_events e WHERE task_id='t' AND kind='artifact'`).Scan(&clean)
	if err != nil || !clean {
		t.Fatalf("expected metadata-only event: %v", err)
	}
}

func TestDownloadParameters(t *testing.T) {
	s, err := NewSigner("https://example.invalid/artifacts/download", bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(100, 0)
	s.now = func() time.Time { return now }
	link, err := s.Sign(owner, answer, 1, now.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	if ref, n, _, err := s.Verify(owner, u.Query()); err != nil || ref != answer || n != 1 {
		t.Fatal("valid URL rejected")
	}
	for field := range u.Query() {
		q := u.Query()
		q.Add(field, q.Get(field))
		if _, _, _, err = s.Verify(owner, q); err != ErrDenied {
			t.Fatalf("duplicate %s", field)
		}
		q.Set(field, q.Get(field)+"0")
		if _, _, _, err = s.Verify(owner, q); err != ErrDenied {
			t.Fatalf("tampered %s", field)
		}
	}
	now = now.Add(time.Second)
	if _, _, _, err = s.Verify(owner, u.Query()); err != ErrDenied {
		t.Fatal("expired link accepted")
	}
}
