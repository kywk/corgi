package gateway

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/whippet/corgi/internal/agentchat"
	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/internal/rudysandbox"
)

var errReviewEvidence = &apiError{409, "evidence_expired", "Trial expired or composition changed"}

type reviewEvidence struct {
	id, trial, actor         string
	expires                  time.Time
	snapshots, cases, result crObject
}

func (q *reviewRequest) trialCases() (crObject, []platformCasePolicy, error) {
	policies, err := q.platformCasePolicies(q.scope, "")
	cases := crObject{"composition": 1}
	for _, policy := range policies {
		cases[policy.Ref.ResourceID] = policy.Ref.Revision
	}
	return cases, policies, err
}
func (q *reviewRequest) trial() (crObject, error) {
	if reviewNumber(q.input, "policyRevision") != q.project.PolicyVersion || q.project.Status != "active" {
		return nil, errReviewConflict
	}
	versions, policies, err := q.trialCases()
	if err != nil {
		return nil, err
	}
	snapshots, results := crObject{}, crObject{}
	passed := true
	for _, raw := range array(q.input, "items") {
		s := raw.(crObject)
		item, err := q.selected(s)
		if err != nil {
			return nil, err
		}
		if snapshots[item.id] != nil || !slices.Contains([]string{"reviewing", "testing", "approved", "disabled"}, item.status) {
			return nil, errReviewConflict
		}
		plans, err := q.plans(item, s)
		if err != nil {
			return nil, err
		}
		p := plans[0]
		for _, m := range p.Missing {
			if m == "permission_denied" || strings.HasPrefix(m, "tool:") || strings.HasPrefix(m, "invoke:") {
				return nil, errRegistrationDenied
			}
		}
		if len(p.Missing) > 0 || p.hash() == "" {
			return nil, errReviewConflict
		}
		if !subset(p.Tools, q.project.Policy.Tools) {
			return nil, errRegistrationDenied
		}
		for _, r := range p.Resources {
			if err := q.freezeResource(r); err != nil {
				return nil, err
			}
		}
		result, err := q.isolatedCheck(p, policies)
		if err != nil {
			return nil, err
		}
		results[item.id] = result
		if result["passed"] != true {
			passed = false
		}
		rev := item.revision
		if item.status == "reviewing" || item.status == "testing" {
			if err := q.transition(item, "testing"); err != nil {
				return nil, err
			}
			rev++
		}
		snapshots[item.id] = crObject{"candidateId": p.ID, "candidateRevision": p.Revision, "itemRevision": rev, "hash": p.hash(), "policy": p.Policy, "dual": p.Dual}
	}
	id := "trial_" + rand.Text()
	expires := q.now.Add(24 * time.Hour)
	out := crObject{"trialId": id, "status": "failed"}
	if passed {
		out["status"] = "passed"
		out["expiresAt"] = expires.UTC()
		out["evidenceId"] = "ev_" + rand.Text()
	}
	_, err = q.exec(`INSERT INTO gateway_registration_trials(workspace_id,project_id,access_client_id,registration_id,id,evidence_id,actor_id,snapshots,case_versions,result,expires_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, q.regArgs(q.reg, id, out["evidenceId"], q.actor.Actor.ID, reviewJSON(snapshots), reviewJSON(versions), reviewJSON(results), expires)...)
	return out, err
}

func (q *reviewRequest) trialStatus() (crObject, error) {
	id := q.request.PathValue("trialId")
	var ev sql.NullString
	var expires time.Time
	err := q.row("SELECT evidence_id,expires_at FROM gateway_registration_trials WHERE "+regScope+" AND registration_id=$4 AND id=$5", q.regArgs(q.reg, id)...).Scan(&ev, &expires)
	if err != nil {
		return nil, missing(err)
	}
	out := crObject{"trialId": id, "status": "failed"}
	if ev.Valid {
		out["status"] = "passed"
		out["evidenceId"] = ev.String
		out["expiresAt"] = expires.UTC()
	}
	return out, nil
}

// The isolation runner receives only local fixtures. No business credential,
// network transport, task, lease or executable package enters this process.
func (q *reviewRequest) isolatedCheck(p reviewPlan, policies []platformCasePolicy) (crObject, error) {
	text := strings.Builder{}
	var mounts []agentresources.Entry
	for _, r := range p.Resources {
		var body, hash string
		var err error
		if r.Source == "platform" {
			err = q.row("SELECT settings->>'text_body',text_sha256 FROM gateway_agent_resource_versions WHERE resource_id=$1 AND revision=$2 AND body_purged_at IS NULL", r.ID, r.Revision).Scan(&body, &hash)
		} else {
			err = q.row(`SELECT convert_from(b.content,'UTF8'),b.sha256 FROM gateway_registration_resource_revisions v JOIN gateway_registration_candidates c
 ON (c.workspace_id,c.project_id,c.access_client_id,c.id)=(v.workspace_id,v.project_id,v.source_client_id,v.candidate_id)
 JOIN gateway_agent_resource_blobs b ON b.sha256=c.text_sha256 WHERE v.workspace_id=$1 AND v.project_id=$2 AND v.resource_id=$3 AND v.revision=$4 AND v.content_hash=$5`, q.scope.WorkspaceID, q.scope.ProjectID, r.ID, r.Revision, r.Hash).Scan(&body, &hash)
		}
		if err != nil {
			return nil, missing(err)
		}
		if body == "" || textSHA256(body) != hash {
			return nil, errReviewConflict
		}
		if text.Len() > 0 {
			text.WriteByte('\n')
		}
		text.WriteString(body)
		if r.Source != "platform" {
			mounts = append(mounts, resourceTextEntry(r.Kind, "project_resource", "project", body, reviewStrings(r.Declaration, "requiredTools")))
		}
	}
	if text.Len() > agentresources.MaxResolveBytes || len(p.Resources) > agentresources.MaxEntries {
		return nil, errRegistrationSize
	}
	if text.Len() == 0 {
		text.WriteString(reviewJSON(p.Contract))
	}
	sha := textSHA256(text.String())
	result := crObject{"passed": true, "composition": p.hash(), "textHash": sha}
	members := p.Members
	if len(members) == 0 {
		members = []string{p.ID}
	}
	for _, id := range members {
		request, err := q.trialRequest(p, id, mounts)
		if err != nil {
			return nil, err
		}
		handlers := map[string]agentchat.ToolHandler{}
		used := []string{}
		for _, tool := range p.Tools {
			request.AddTool(agentchat.ToolDefinition{ID: tool, Name: tool, Parameters: json.RawMessage(`{"type":"object"}`)})
			handlers[tool] = func(ctx context.Context, _ int64, _ int, args json.RawMessage) (string, error) {
				if !agentchat.JSONObject(args) {
					return "", errRegistrationDenied
				}
				used = append(used, tool)
				return `{"isolated":true}`, ctx.Err()
			}
		}
		digest, err := agentchat.Run(q.ctx, request, 2, handlers, reviewFixtureCompletion(p.Tools))
		if err != nil || !slices.Equal(used, p.Tools) {
			result["passed"] = false
		}
		result["transcript:"+id] = digest
		for _, policy := range policies {
			if !policy.Rule.Matches(id, regString(p.Policy, "capability")) {
				continue
			}
			proof, err := q.requiredCaseRun(p, id, policy, sha)
			if err != nil {
				return nil, err
			}
			if proof == "" {
				result["passed"] = false
			}
			result["case:"+id+":"+policy.Ref.ResourceID] = proof
		}
	}
	return result, nil
}

// Assemble each member independently, retaining the trust and ordering of
// publication mounts. The registration may add only project instructions.
func (q *reviewRequest) trialRequest(p reviewPlan, id string, mounts []agentresources.Entry) (agentchat.Request, error) {
	member := p.snapshots[id]
	input := agentchat.Input{Background: q.project.Background, DomainInstructions: member.DomainInstructions, Skills: member.Skills, Input: json.RawMessage(reviewJSON(crObject{"member": id, "contract": p.Contract}))}
	var m agentresources.Manifest
	if member.Resources != nil {
		m = *member.Resources
		m.Entries = slices.Clone(m.Entries)
	}
	size := m.ResolvedTextSizeBytes
	for _, e := range mounts {
		size += e.TextSizeBytes
	}
	if size > agentresources.MaxResolveBytes || len(m.Entries)+len(mounts) > agentresources.MaxEntries {
		return agentchat.Request{}, errRegistrationSize
	}
	if member.ResourcePolicy != nil {
		// This runner exposes only local fixture handlers. A Gateway-only
		// tool restriction is therefore enforceable without a worker.
		policy := member.ResourcePolicy
		if policy.Resolution.ResultMode != agentresources.HostReference || len(policy.Resolution.RequiredSteps) > 0 || member.Resources == nil || resourceManifestHasPackages(member.Resources) {
			return agentchat.Request{}, errResourcePolicyResolutionRuntime
		}
		for _, capability := range policy.Resolution.RequiredHostCapabilities {
			if capability != agentresources.LayeredLoad && capability != agentresources.GatewayToolsOnly {
				return agentchat.Request{}, errResourcePolicyResolutionRuntime
			}
		}
		verified, err := policy.WorkerManifest(member.Resources)
		if err != nil || !verified.VerifyText() {
			return agentchat.Request{}, errResourcePolicyResolutionRuntime
		}
		manifest := &verified
		if len(mounts) > 0 {
			layer := agentresources.InstructionLayer{Layer: agentresources.StandardInstructions}
			for _, e := range mounts {
				layer.Entries = append(layer.Entries, agentresources.PolicyEntry{Entry: e})
			}
			manifest.InstructionLayers = append(manifest.InstructionLayers, layer)
		}
		return agentchat.NewPolicyResourceRequest(input, manifest)
	}
	if member.Resources == nil {
		if member.Harness != "" {
			m.Entries = append(m.Entries, resourceTextEntry("harness", "catalog", "platform", member.Harness, nil))
		}
		if member.DomainInstructions != "" {
			m.Entries = append(m.Entries, resourceTextEntry("harness", "assignment", "project", member.DomainInstructions, nil))
		}
	}
	m.Entries = append(m.Entries, mounts...)
	return agentchat.NewResourceRequest("", input, &m)
}

func reviewFixtureCompletion(tools []string) agentchat.Complete {
	return func(ctx context.Context, round int64, r agentchat.Request, decode agentchat.Decode) (agentchat.Choice, error) {
		if err := ctx.Err(); err != nil {
			return agentchat.Choice{}, err
		}
		digest, err := rudysandbox.RequestDigest(r)
		if err != nil {
			return agentchat.Choice{}, err
		}
		if round == 0 && len(tools) > 0 {
			calls := []crObject{}
			for _, name := range tools {
				calls = append(calls, crObject{"id": name, "type": "function", "function": crObject{"name": name, "arguments": "{}"}})
			}
			return decode([]byte(reviewJSON(crObject{"choices": []any{crObject{"finish_reason": "tool_calls", "message": crObject{"role": "assistant", "tool_calls": calls}}}})))
		}
		return agentchat.Choice{FinishReason: "stop", Message: agentchat.Message{Role: "assistant", Content: &digest}}, nil
	}
}

func (q *reviewRequest) evidence(i regItem, s crObject, activating bool) (reviewEvidence, reviewPlan, error) {
	ev := reviewEvidence{id: regString(s, "evidenceId")}
	var empty reviewPlan
	var snapshots, cases, result []byte
	err := q.row(`SELECT id,actor_id,snapshots,case_versions,result,expires_at FROM gateway_registration_trials WHERE `+regScope+` AND registration_id=$4 AND evidence_id=$5 AND expires_at>clock_timestamp()`, q.regArgs(q.reg, ev.id)...).Scan(&ev.trial, &ev.actor, &snapshots, &cases, &result, &ev.expires)
	if err == sql.ErrNoRows {
		return ev, empty, errReviewEvidence
	}
	if err != nil {
		return ev, empty, err
	}
	ev.snapshots, err = regObject(snapshots)
	if err != nil {
		return ev, empty, err
	}
	ev.cases, err = regObject(cases)
	if err != nil {
		return ev, empty, err
	}
	ev.result, err = regObject(result)
	if err != nil {
		return ev, empty, err
	}
	snap, _ := ev.snapshots[i.id].(crObject)
	current, policies, err := q.trialCases()
	if err != nil {
		return ev, empty, err
	}
	if snap == nil || reviewJSON(current) != reviewJSON(ev.cases) {
		return ev, empty, errReviewEvidence
	}
	if !activating && reviewNumber(snap, "itemRevision") != i.revision {
		var prior bool
		if err := q.row("SELECT EXISTS(SELECT FROM gateway_registration_decisions WHERE "+regScope+" AND registration_id=$4 AND item_id=$5 AND action='approve' AND outcome->>'evidenceId'=$6 AND expected_revision=$7)", q.regArgs(q.reg, i.id, ev.id, i.revision-1)...).Scan(&prior); err != nil {
			return ev, empty, err
		}
		if !prior {
			return ev, empty, errReviewEvidence
		}
	}
	if s["candidateId"] != nil && (s["candidateId"] != snap["candidateId"] || reviewNumber(s, "candidateRevision") != reviewNumber(snap, "candidateRevision")) {
		return ev, empty, errReviewConflict
	}
	plans, err := q.plans(i, snap)
	if err != nil {
		return ev, empty, err
	}
	p := plans[0]
	if len(p.Missing) > 0 || p.hash() != snap["hash"] || p.Dual != snap["dual"] {
		return ev, empty, errReviewEvidence
	}
	proof, _ := ev.result[i.id].(crObject)
	if proof["passed"] != true {
		return ev, empty, errReviewEvidence
	}
	for _, id := range append(slices.Clone(p.Members), p.ID) {
		for _, policy := range policies {
			key := "case:" + id + ":" + policy.Ref.ResourceID
			if proof[key] == nil {
				continue
			}
			run, err := q.requiredCaseRun(p, id, policy, regString(proof, "textHash"))
			if err != nil {
				return ev, empty, err
			}
			if run == "" || run != proof[key] {
				return ev, empty, errReviewEvidence
			}
		}
	}
	for _, r := range p.Resources {
		if r.Item == i.id || r.Source == "platform" {
			continue
		}
		var state string
		if err := q.row("SELECT status FROM gateway_registration_resource_revisions WHERE workspace_id=$1 AND project_id=$2 AND resource_id=$3 AND revision=$4 AND content_hash=$5", q.scope.WorkspaceID, q.scope.ProjectID, r.ID, r.Revision, r.Hash).Scan(&state); err != nil {
			return ev, empty, missing(err)
		}
		if state != "enabled" && (state != "approved" || activating || s["action"] == "approve_and_enable") {
			return ev, empty, errReviewConflict
		}
	}
	return ev, p, nil
}

// A local fixture exercises the tool boundary, never the model assertions.
// Those require the dedicated Rudy Worker's current, verified transcript.
func (q *reviewRequest) requiredCaseRun(p reviewPlan, id string, policy platformCasePolicy, sha string) (string, error) {
	h, err := q.platformCaseHarness(policy)
	if err != nil || h == nil {
		return "", err
	}
	run, err := scanRudySandboxRun(q.row(`SELECT `+rudySandboxRunFields+` FROM gateway_rudy_sandbox_runs
 WHERE workspace_id=$1 AND project_id=$2 AND definition->'draft'->>'text_sha256'=$3
 AND definition->'platform_policy'=$4::jsonb AND definition->>'tool_mode'='stub'
 AND ($5='' OR (provider_id=$5 AND model_id=$6)) AND created_at>clock_timestamp()-interval '24 hours'
 ORDER BY created_at DESC,id DESC LIMIT 1`, q.scope.WorkspaceID, q.scope.ProjectID, sha, reviewJSON(policy.Ref), regString(p.Policy, "provider:"+id), regString(p.Policy, "model:"+id)), false)
	if errors.Is(err, errNotFound) || errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if run.Evidence != "passed" {
		return "", nil
	}
	current, err := q.currentRudySandboxBinding(run)
	if err != nil || !current {
		return "", err
	}
	for _, test := range policy.Cases {
		matched := false
		for rounds := int64(1); rounds <= rudysandbox.MaxRounds; rounds++ {
			if run.CaseDigests[test.ID] == rudyCaseDigest(test, rounds) {
				matched = true
				break
			}
		}
		if !matched || !slices.ContainsFunc(run.Cases, func(r rudysandbox.Result) bool { return r.ID == test.ID && r.Outcome == "passed" }) {
			return "", nil
		}
	}
	return run.ID, nil
}
