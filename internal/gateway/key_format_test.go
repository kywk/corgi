package gateway

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
)

func TestProjectKeyV2Vectors(t *testing.T) {
	data, err := os.ReadFile("../../contracts/fixtures/consumer-governance/key-format.json")
	if err != nil {
		t.Fatal("read frozen Key format vectors")
	}
	var fixture struct {
		Prefix, Pattern, Alphabet string
		Vectors                   []struct {
			BodyHex  string `json:"body_hex"`
			Checksum string
		}
	}
	if json.Unmarshal(data, &fixture) != nil || len(fixture.Vectors) == 0 ||
		fixture.Prefix != projectKeyPrefix || fixture.Pattern != projectKeyV2Pattern.String() || fixture.Alphabet != projectKeyChecksumAlphabet {
		t.Fatal("v2 implementation disagrees with the frozen format")
	}
	for i, vector := range fixture.Vectors {
		raw, err := hex.DecodeString(vector.BodyHex)
		if err != nil || len(raw) != 32 {
			t.Fatalf("invalid format vector %d", i)
		}
		body := base64.RawURLEncoding.EncodeToString(raw)
		candidate := fixture.Prefix + body + "_" + vector.Checksum
		if !validProjectKeyV2(candidate) || len(candidate) != 61 {
			t.Errorf("v2 validation rejected format vector %d", i)
		}
		nonCanonicalBody := body[:len(body)-1] + "B"
		if validProjectKeyV2(fixture.Prefix+nonCanonicalBody+"_"+projectKeyChecksum(nonCanonicalBody)) ||
			validProjectKeyV2(candidate[:len(candidate)-1]) || validProjectKeyV2(corruptProjectKeyChecksum(candidate)) ||
			validProjectKeyV2(fixture.Prefix+body) {
			t.Errorf("v2 validation accepted an invalid form of vector %d", i)
		}
	}
}

func corruptProjectKeyChecksum(candidate string) string {
	replacement := "0"
	if candidate[len(candidate)-1] == '0' {
		replacement = "1"
	}
	return candidate[:len(candidate)-1] + replacement
}

func TestPostgresProjectKeyFormatMigration050(t *testing.T) {
	f := newPostgresFixture(t)
	app := eventTestGateway(t, f.config, newEventTestClock())
	seedEventProject(t, app, "format-fixture")
	if _, err := app.db.Exec(`ALTER TABLE gateway_keys DROP COLUMN token_format`); err != nil {
		t.Fatal("prepare the pre-050 schema")
	}
	insert := func(id string) {
		t.Helper()
		if _, err := app.db.Exec(`INSERT INTO gateway_keys (id,project_id,name,role,workspace_ids,token_hash,created_at)
			VALUES ($1,'format-fixture','fixture','project','{reports}',$2,now())`, id, tokenHash(id)); err != nil {
			t.Fatal("insert a Key with the legacy column list")
		}
	}
	insert("before-050")
	migration, err := migrations.ReadFile("migrations/050.sql")
	if err != nil {
		t.Fatal("read migration 050")
	}
	if _, err := app.db.Exec(string(migration)); err != nil {
		t.Fatal("apply migration 050")
	}
	insert("old-gateway")
	var issued issuedKey
	eventAPI(t, app, "POST", "/v1/admin/projects/format-fixture/keys", "",
		map[string]any{"name": "fixture", "workspace_ids": []string{"reports"}}, 201, &issued)
	if !validProjectKeyV2(issued.Token) {
		t.Fatal("new issuance did not produce a v2 Key")
	}
	if _, err := app.db.Exec(string(migration)); err != nil {
		t.Fatal("reapply migration 050")
	}
	for id, want := range map[string]string{"before-050": "v1", "old-gateway": "v1", issued.Key.ID: "v2"} {
		var format string
		if err := app.db.QueryRow(`SELECT token_format FROM gateway_keys WHERE id=$1`, id).Scan(&format); err != nil || format != want {
			t.Fatal("migration changed a Key's format incorrectly")
		}
	}
}
