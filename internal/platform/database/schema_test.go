package database_test

import (
	"testing"

	schema "github.com/whippet/corgi/db"
	"github.com/whippet/corgi/internal/platform/config"
	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/testdb"
)

// The tables may live in any schema, as long as the settings name it.
func TestSchemaIsConfigurable(t *testing.T) {
	ctx, dsn := t.Context(), testdb.New(t)
	db, err := database.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{`ALTER SCHEMA public RENAME TO "corgi app"`, `CREATE SCHEMA public`} {
		if _, err := db.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	if _, err := database.Open(ctx, dsn); err == nil {
		t.Fatal("found the tables in the wrong schema")
	}
	c := config.Database{Schema: "corgi app", MaxConns: 3, MinConns: 9}
	c.MaxLifetime, c.MaxIdle = 60e9, 60e9
	if db, err = database.Open(ctx, dsn, c.Tune); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if got := db.Config(); got.MaxConns != 3 || got.MinConns != 3 {
		t.Fatalf("pool = %d to %d", got.MinConns, got.MaxConns)
	}
}

func TestSchemaVersion(t *testing.T) {
	if newest, err := schema.ExpectedVersion(); err != nil || newest != database.SchemaVersion {
		t.Fatalf("SchemaVersion is %d, the newest migration is V%d, %v", database.SchemaVersion, newest, err)
	}
	ctx := t.Context()
	db, err := database.Open(ctx, testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	next := database.SchemaVersion + 1
	for _, step := range []struct {
		sql  string
		args []any
		ok   bool
	}{
		// A rolling upgrade migrates first, while this version still runs.
		{`INSERT INTO flyway_schema_history SELECT installed_rank+1,$1::int::text,description,type,'V'||$1::int||'__next.sql',checksum,installed_by,now(),1,true FROM flyway_schema_history ORDER BY installed_rank DESC LIMIT 1`, []any{next}, true},
		{`UPDATE flyway_schema_history SET success=false WHERE version=$1::int::text`, []any{next}, false},
		{`DELETE FROM flyway_schema_history WHERE version IS NOT NULL`, nil, false},
	} {
		if _, err := db.Exec(ctx, step.sql, step.args...); err != nil {
			t.Fatal(err)
		}
		if err := database.CheckVersion(ctx, db); (err == nil) != step.ok {
			t.Fatalf("after %s: %v", step.sql, err)
		}
	}
}
