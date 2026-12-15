package gateway

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/whippet/corgi/internal/agentresources"
)

func TestPostgresReleaseInbox(t *testing.T) {
	const inbox = "/admin/release-inbox"
	const author, reviewer = "inbox-author", "inbox-reviewer"
	alpha, beta := Scope{WorkspaceID: "alpha"}, Scope{WorkspaceID: "beta"}
	grants := map[string][]RoleAssignment{
		author:      {{Role: workbenchSuperadmin}},
		reviewer:    {{Role: workbenchSuperadmin}},
		"platform":  {{Role: workbenchSuperadmin}},
		"workspace": {{Role: workbenchWorkspaceAdmin, Scope: alpha}},
		"mixed":     {{Role: workbenchWorkspaceAdmin, Scope: alpha}, {Role: workbenchWorkspaceAdmin, Scope: beta}},
		"overlap":   {{Role: workbenchWorkspaceAdmin, Scope: alpha}, {Role: workbenchWorkspaceManager, Scope: alpha}},
		"observer":  {{Role: workbenchBusinessManager, Scope: alpha}},
		"auditor":   {{Role: workbenchAudit}},
		"no-grants": {},
	}
	f := newPostgresFixture(t).withReleaseAdmin(releaseTestAdmin(grants))
	f.project("alpha", basicPolicy(), basicPolicy(), fixtureQA, fixtureOps)
	f.project("beta", basicPolicy(), basicPolicy(), fixtureQA)
	f.project("empty", basicPolicy(), basicPolicy(), fixtureQA)
	seedReleaseFixtureModel(t, f.releaseDB(), alpha.WorkspaceID, beta.WorkspaceID)

	catalog := companyAgentCatalogPath + "/agent-a"
	config := releaseFixtureAgent("agent-a").companyAgentConfig
	config.Skills = []string{"format", "review"}
	for _, id := range []string{"agent-a", "agent-b", "agent-disabled"} {
		f.want(201, "POST", companyAgentCatalogPath, testAdmin, "", CompanyAgent{ID: id, companyAgentConfig: config})
	}
	f.want(200, "PUT", "/admin/workspaces/alpha/projects/"+fixtureQA+"/agents/agent-disabled", testAdmin, "",
		map[string]bool{"allow_project_customization": false})
	f.want(200, "PATCH", companyAgentCatalogPath+"/agent-disabled", testAdmin, "", map[string]bool{"enabled": false})
	const alphaAgent = "/admin/workspaces/alpha/projects/" + fixtureQA + "/agents/agent-a"
	const opsAgent = "/admin/workspaces/alpha/projects/" + fixtureOps + "/agents/agent-a"
	const betaAgent = "/admin/workspaces/beta/projects/" + fixtureQA + "/agents/agent-a"
	delegation := agentresources.Delegation{WriteDomainInstructions: true}
	for _, path := range []string{alphaAgent, opsAgent, betaAgent} {
		f.want(200, "PUT", path, testAdmin, "", map[string]any{
			"allow_project_customization": true,
			"agent_resource_delegation":   delegation,
		})
		f.want(200, "PATCH", path, testAdmin, "", map[string][]string{"skills": {"format"}})
	}

	create := func(path string, base int64, reason string, settings any) ReleaseDraft {
		t.Helper()
		return unpack[ReleaseDraft](t, f.releaseWant(201, "POST", path+"/drafts", author, releaseBody(base, reason, settings)))
	}
	preflight := func(path string, draft ReleaseDraft) ReleasePreflight {
		t.Helper()
		return unpack[ReleasePreflight](t, f.releaseWant(200, "POST", path+"/drafts/"+draft.DraftID+"/preflight", author, releaseExpected(draft.DraftVersion)))
	}
	pending := func(path string, base int64, reason string, settings any) ReleaseDraft {
		t.Helper()
		draft := create(path, base, reason, settings)
		if proof := preflight(path, draft); !proof.ApprovalRequired || proof.Blocked {
			t.Fatalf("%s should be ready for approval: %+v", reason, proof)
		}
		return draft
	}
	config.Pricing = AgentPricing{Kind: "fixed", Currency: "TWD", AmountMinor: 100}
	catalogDraft := pending(catalog, 1, "catalog-price", config)
	delegated := releaseAssignmentSettings{
		AllowProjectCustomization: true,
		ResourceDelegation:        &delegation,
		Customization: AgentCustomization{
			DomainInstructions: "synthetic-inbox-private-instructions", Skills: []string{"format", "review"},
		},
	}
	qaDraft := pending(alphaAgent, 2, "alpha-qa", delegated)
	opsDraft := pending(opsAgent, 2, "alpha-ops", delegated)
	betaDraft := pending(betaAgent, 2, "beta-qa", delegated)
	alphaPrivatePath := strings.Replace(alphaAgent, "agent-a", "agent-b", 1)
	betaPrivatePath := strings.Replace(betaAgent, "agent-a", "agent-b", 1)
	alphaPrivate := pending(alphaPrivatePath, 0, "alpha-platform", delegated)
	betaPrivate := pending(betaPrivatePath, 0, "beta-platform", delegated)

	create(catalog, 1, "unsubmitted", config)
	blockedSettings := config
	blockedSettings.Capability = "unsupported"
	if proof := preflight(catalog, create(catalog, 1, "blocked", blockedSettings)); !proof.Blocked {
		t.Fatal("expected a blocked preflight")
	}
	directSettings := config
	directSettings.Pricing = AgentPricing{Kind: "free"}
	directSettings.Name = "Direct publish fixture"
	if proof := preflight(catalog, create(catalog, 1, "direct", directSettings)); proof.ApprovalRequired {
		t.Fatal("expected a preflight without an approval requirement")
	}
	for _, decision := range []string{"approve", "reject"} {
		draft := pending(catalog, 1, decision, config)
		f.releaseWant(200, "POST", catalog+"/drafts/"+draft.DraftID+"/"+decision, reviewer, releaseExpected(1))
	}

	read := func(actor, query string) releaseInbox {
		t.Helper()
		body := f.releaseWant(200, "GET", inbox+query, actor, nil)
		if strings.Contains(string(body.body), "synthetic-inbox-private-instructions") || strings.Contains(string(body.body), `"settings"`) {
			t.Fatal("inbox included full draft settings")
		}
		out := unpack[releaseInbox](t, body)
		if out.Drafts == nil || out.ObservedAt.IsZero() {
			t.Fatalf("missing response metadata: %+v", out)
		}
		return out
	}
	check := func(page releaseInbox, assignmentCount, total int64, wantIDs ...string) {
		t.Helper()
		gotIDs := make([]string, 0, len(page.Drafts))
		for _, draft := range page.Drafts {
			gotIDs = append(gotIDs, draft.DraftID)
		}
		if page.AssignmentCount != assignmentCount || page.PendingReviewCount != total || !slices.Equal(gotIDs, wantIDs) {
			t.Fatalf("assignments=%d pending=%d drafts=%v, want %d %d %v", page.AssignmentCount, page.PendingReviewCount, gotIDs, assignmentCount, total, wantIDs)
		}
	}

	t.Run("grants and projection", func(t *testing.T) {
		check(read("workspace", "?workspace_id=alpha&project_id="+fixtureQA), 2, 1, qaDraft.DraftID)
		check(read("workspace", "?workspace_id=alpha"), 3, 2, opsDraft.DraftID, qaDraft.DraftID)
		check(read("overlap", ""), 3, 2, opsDraft.DraftID, qaDraft.DraftID)
		check(read("mixed", ""), 4, 3, betaDraft.DraftID, opsDraft.DraftID, qaDraft.DraftID)
		check(read("mixed", "?workspace_id=beta&project_id="+fixtureQA), 1, 1, betaDraft.DraftID)
		check(read(author, "?workspace_id=empty&project_id="+fixtureQA), 0, 0)
		check(read(author, "?view=counts"), 4, 6)
		f.releaseWant(200, "GET", alphaAgent+"/drafts/"+qaDraft.DraftID, "workspace", nil)
		checkFault(t, f.releaseWant(403, "GET", alphaPrivatePath+"/drafts/"+alphaPrivate.DraftID, "workspace", nil), "forbidden")
		checkFault(t, f.releaseWant(403, "GET", catalog+"/drafts/"+catalogDraft.DraftID, "mixed", nil), "forbidden")
		for _, query := range []string{"?workspace_id=alpha&project_id=missing", "?workspace_id=beta&project_id=" + fixtureOps, "?workspace_id=beta"} {
			checkFault(t, f.releaseWant(404, "GET", inbox+query, "workspace", nil), "not_found")
		}
		for _, actor := range []string{"observer", "auditor", "no-grants"} {
			checkFault(t, f.releaseWant(403, "GET", inbox, actor, nil), "forbidden")
		}
		anonymous, err := f.exchange("GET", inbox, "", "", nil, func(r *http.Request) {
			r.Header.Del("X-Test-Host-Session")
		})
		if err != nil || anonymous.code != 401 {
			t.Fatalf("anonymous inbox: HTTP %d (%v)", anonymous.code, err)
		}
		checkFault(t, anonymous, "unauthenticated")
		for _, query := range []string{"?project_id=" + fixtureQA, "?limit=0", "?limit=201", "?cursor=", "?cursor=!invalid", "?view=counts&limit=1", "?project_id=" + fixtureQA + "&project_id=" + fixtureOps} {
			checkFault(t, f.releaseWant(400, "GET", inbox+query, author, nil), "invalid_request")
		}
	})

	t.Run("Project action revocations", func(t *testing.T) {
		db := f.releaseDB()
		scope := Scope{WorkspaceID: "alpha", ProjectID: fixtureQA}
		for _, suffix := range []string{"/drafts", "/revisions", "/agent-revisions"} {
			list := f.releaseWant(200, "GET", alphaAgent+suffix, "mixed", nil)
			page := unpack[struct {
				Drafts    []ReleaseDraft
				Revisions []ReleaseRevision
			}](t, list)
			if len(page.Drafts)+len(page.Revisions) == 0 {
				t.Fatalf("%s: expected a visible release record", suffix)
			}
		}
		f.revokeFixtureAction(db, "mixed", workbenchPublish, scope)
		check(read("mixed", ""), 2, 2, betaDraft.DraftID, opsDraft.DraftID)
		check(read("mixed", "?workspace_id=alpha"), 1, 1, opsDraft.DraftID)
		for _, suffix := range []string{"/drafts", "/revisions", "/agent-revisions"} {
			checkFault(t, f.releaseWant(403, "GET", alphaAgent+suffix, "mixed", nil), "forbidden")
			f.releaseWant(200, "GET", betaAgent+suffix, "mixed", nil)
		}
		f.revokeFixtureAction(db, "platform", workbenchPlatformPolicyWrite, scope)
		check(read("platform", "?view=counts"), 4, 5)
		check(read("platform", "?workspace_id=alpha"), 3, 2, opsDraft.DraftID, qaDraft.DraftID)
	})

	t.Run("cursor and state transitions", func(t *testing.T) {
		db := f.releaseDB()
		releaseExec(t, db, `UPDATE gateway_release_drafts SET updated_at=(SELECT max(updated_at) FROM gateway_release_drafts)
			WHERE id IN ($1,$2)`, alphaPrivate.DraftID, betaPrivate.DraftID)
		tied := []string{alphaPrivate.DraftID, betaPrivate.DraftID}
		slices.Sort(tied)
		slices.Reverse(tied)
		first := read(author, "?limit=2")
		check(first, 4, 6, tied...)
		if first.NextCursor == "" {
			t.Fatal("expected a cursor after the tied rows")
		}
		for id, path := range map[string]string{alphaPrivate.DraftID: alphaPrivatePath, betaPrivate.DraftID: betaPrivatePath} {
			if id == tied[1] {
				f.releaseWant(200, "POST", path+"/drafts/"+id+"/approve", reviewer, releaseExpected(1))
				f.releaseWant(200, "POST", path+"/drafts/"+id+"/publish", author, releaseExpected(1))
			}
		}
		next := read(author, "?limit=2&cursor="+url.QueryEscape(first.NextCursor))
		check(next, 5, 5, betaDraft.DraftID, opsDraft.DraftID)
		last := read(author, "?limit=2&cursor="+url.QueryEscape(next.NextCursor))
		check(last, 5, 5, qaDraft.DraftID, catalogDraft.DraftID)
		if last.NextCursor != "" {
			t.Fatal("unexpected cursor after the final page")
		}
		f.releaseWant(200, "POST", opsAgent+"/drafts/"+opsDraft.DraftID+"/reject", reviewer, releaseExpected(1))
		check(read(author, "?view=counts"), 5, 4)
		edited := unpack[ReleaseDraft](t, f.releaseWant(200, "PATCH", alphaAgent+"/drafts/"+qaDraft.DraftID, author,
			map[string]any{"expected_draft_version": 1, "change_reason_code": "recheck"}))
		check(read(author, "?view=counts"), 5, 3)
		preflight(alphaAgent, edited)
		check(read(author, "?view=counts"), 5, 4)
		f.want(200, "PATCH", catalog, testAdmin, "", map[string]string{"name": "New active baseline"})
		check(read(author, "?view=counts"), 5, 3)
		before := read("workspace", "?view=counts")
		f.want(200, "PUT", alphaAgent, testAdmin, "", map[string]any{
			"allow_project_customization": false,
			"agent_resource_delegation":   agentresources.Delegation{},
		})
		check(before, before.AssignmentCount, 1)
		check(read("workspace", "?view=counts"), before.AssignmentCount, 0)
	})
}
