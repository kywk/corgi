package gateway

import "testing"

func TestCR30Candidates(t *testing.T) {
	g, key, _ := pa21Fixture(t)
	releaseExec(t, g.db, `UPDATE gateway_projects SET policy='{"capabilities":["work"],"model_ids":["assist"]}'`)
	releaseExec(t, g.db, "UPDATE gateway_consumers SET actions=array_append(actions,'requestAgent'); UPDATE gateway_access_client_projects SET actions=array_append(actions,'requestAgent')")
	m := crDeclaration("alpha", []any{crObject{"name": "review", "requiredCapabilities": []any{"work"}}, crObject{"name": "missing", "requiredSkills": []any{"erp.check"}}}, []any{})
	result := pa21Request(t, g, key, crReg, crWire(m), 201)
	tx, now, err := g.transaction(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	op := operation{ctx: t.Context(), tx: tx, now: now, gateway: g}
	op.actor.WorkspaceID = "one"
	op.actor.ProjectID = projectA
	id := result["registrationId"].(string)
	if err := op.row("SELECT access_client_id FROM gateway_registrations WHERE id=$1", id).Scan(&op.actor.accessClientID); err != nil {
		t.Fatal(err)
	}
	items, err := op.registrationItems(id)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		plans, err := op.reviewPlans(item, items)
		if err != nil {
			t.Fatal(err)
		}
		if len(plans) != 3 {
			t.Fatalf("plans %d", len(plans))
		}
		for _, p := range plans {
			if (len(p.Missing) > 0) != (item.name == "missing") {
				t.Fatalf("%s %s %v", item.name, p.ID, p.Missing)
			}
			if item.name == "review" && p.ID == "group:team" {
				if len(p.Members) != 2 {
					t.Fatal("member count")
				}
				pin, err := op.freezeBinding(p)
				if err != nil {
					t.Fatal(err)
				}
				impact, err := op.reviewImpact(pin.ID, pin.Revision, false)
				if err != nil || len(impact.Bindings) != 1 || len(impact.Targets) != 3 {
					t.Fatal(impact, err)
				}
			}
		}
	}
}

func TestCR30Closure(t *testing.T) {
	g, key := crFixture(t)
	m := crDeclaration("alpha", []any{}, []any{crObject{"name": "erp.check", "kind": "skill", "content": "check", "version": "1.2.3", "requiredTools": []any{"read"}}, crObject{"name": "erp.run", "kind": "harness", "content": "run", "requiredSkills": []any{crObject{"name": "erp.check", "version": "^1.0.0"}}}})
	id := pa21Request(t, g, key, crReg, crWire(m), 201)["registrationId"]
	tx, now, err := g.transaction(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	op := operation{ctx: t.Context(), tx: tx, now: now, gateway: g}
	op.actor.WorkspaceID = "one"
	op.actor.ProjectID = projectA
	if err := op.row("SELECT access_client_id FROM gateway_registrations WHERE id=$1", id).Scan(&op.actor.accessClientID); err != nil {
		t.Fatal(err)
	}
	items, err := op.registrationItems(id.(string))
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.kind != "harness" {
			continue
		}
		plans, err := op.reviewPlans(item, items)
		if err != nil || len(plans[0].Missing) == 0 {
			t.Fatal("ungranted namespace", err)
		}
		if _, err := op.exec("INSERT INTO gateway_registration_namespaces(workspace_id,project_id,name) VALUES($1,$2,'erp')", "one", projectA); err != nil {
			t.Fatal(err)
		}
		if _, err := op.exec("INSERT INTO gateway_namespace_grants VALUES($1,$2,'erp',$3,false,true,true)", op.regArgs()...); err != nil {
			t.Fatal(err)
		}
		plans, err = op.reviewPlans(item, items)
		if err != nil {
			t.Fatal(err)
		}
		p := plans[0]
		if len(p.Missing) != 0 || len(p.Resources) != 2 || p.Resources[0].Name != "erp.check" || !p.Dual || len(p.Tools) != 1 {
			t.Fatal(p.Missing)
		}
		for _, r := range p.Resources {
			if err := op.freezeResource(r); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := op.exec("UPDATE gateway_registration_resource_revisions SET status='enabled'"); err != nil {
			t.Fatal(err)
		}
		pin, err := op.grantedResource(resourceKey{"skill", "erp.check"}, crObject{"version": "^1.0.0"})
		if err != nil || pin.ID != p.Resources[0].ID {
			t.Fatal(err)
		}
		return
	}
	t.Fatal("missing harness")
}
