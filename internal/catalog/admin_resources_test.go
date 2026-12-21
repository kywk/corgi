package catalog

import (
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestAdminResourceByteLimit(t *testing.T) {
	c := ResourceCommand{Settings: ResourceSettings{TextBody: strings.Repeat("字", 10923)}}
	if _, err := c.draft(); err != ErrInvalid {
		t.Fatal(err)
	}
}

func TestAdminResourceTransitions(t *testing.T) {
	s, q := adminStore(t)
	ctx := t.Context()
	c := ResourceCommand{Scope: q, Kind: "skill", Actor: "admin", ChangeReasonCode: "edit", IdempotencyKey: "key", Settings: ResourceSettings{Slug: "demo", Name: "Demo", ContentFormat: "text/plain", TextBody: "字", RequiredTools: []string{}}}
	r, err := s.CreateAdminResource(ctx, c)
	if err != nil || r.Draft.Size != 3 {
		t.Fatalf("%+v %v", r, err)
	}
	replay, err := s.CreateAdminResource(ctx, c)
	if err != nil || replay.Resource.ID != r.Resource.ID {
		t.Fatal(err)
	}
	c.ResourceID = r.Resource.ID
	checkForeignDraft(t, s, c)
	verifyResourcePublish(t, s, c)
}

func checkForeignDraft(t *testing.T, s Store, c ResourceCommand) {
	ctx := t.Context()
	other := c
	other.WorkspaceID = "other"
	if _, err := s.ResourceDraft(ctx, other); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal(err)
	}
}

func verifyResourcePublish(t *testing.T, s Store, c ResourceCommand) {
	ctx := t.Context()
	var err error
	if _, err = s.PutResourceDraft(ctx, c); err != ErrConflict {
		t.Fatal(err)
	}
	c.ExpectedDraftVersion = 1
	if _, err = s.PublishResource(ctx, c); err != nil {
		t.Fatal(err)
	}
	c.ExpectedDraftVersion = 0
	if _, err = s.PutResourceDraft(ctx, c); err != ErrConflict {
		t.Fatal(err)
	}
	c.BaseRevision = 1
	if d, err := s.PutResourceDraft(ctx, c); err != nil || d.Version != 2 {
		t.Fatal(err)
	}
	if _, err = s.ArchiveResource(ctx, c); err != nil {
		t.Fatal(err)
	}
	c.ExpectedDraftVersion = 2
	c.IdempotencyKey = "next"
	if _, err = s.PublishResource(ctx, c); err != ErrConflict {
		t.Fatal(err)
	}
}
