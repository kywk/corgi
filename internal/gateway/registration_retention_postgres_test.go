package gateway

import "testing"

func TestRegistrationBodyRetention(t *testing.T) {
	g := keyFixture(t)
	g.accessClientRoutes()
	keyCall(t, g, "alice", "PUT", "/v1/admin/workspaces/one/access-clients/ac_erp",
		`{"revision":0,"name":"ERP","enabled":true,"grants":[`+grantA+`]}`, 200)
	releaseExec(t, g.db, `INSERT INTO gateway_agent_resource_blobs(sha256,size_bytes,content)
	 SELECT encode(sha256(body),'hex'),octet_length(body),body FROM (VALUES ('keep'::bytea),('free'::bytea)) AS bodies(body)`)
	releaseExec(t, g.db, `INSERT INTO gateway_registration_candidates
	 (workspace_id,project_id,access_client_id,id,kind,full_name,behavior_hash,declaration,text_sha256)
	 VALUES ('one',$1,'ac_erp','candidate','skill','erp.check','sha256:'||repeat('a',64),'{}',encode(sha256('keep'::bytea),'hex'))`, projectA)
	checkPurge := func() {
		t.Helper()
		result, err := g.db.Exec(purgeUnreferencedAgentResourceBlobs)
		if err != nil {
			t.Fatal(err)
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			t.Fatalf("purged %d, want 1: %v", n, err)
		}
	}
	checkPurge()
	releaseExec(t, g.db, `UPDATE gateway_registration_candidates SET text_sha256=NULL WHERE id='candidate'`)
	checkPurge()
}
