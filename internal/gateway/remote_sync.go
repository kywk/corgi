package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"github.com/whippet/corgi/internal/registry"
)

type remoteProbe struct {
	settings                           remoteSettings
	target                             RemoteTarget
	approved                           *registry.Revision
	discovered, approvedRevision       int64
	actor, rowVersion, candidateDigest string
}

func (op *operation) remoteAgent() (CompanyAgent, error) {
	a, err := op.managedCompanyAgent()
	if err != nil {
		return a, err
	}
	if a.Kind != "remote" {
		return a, errNotFound
	}
	if !op.namedReleaseActor() {
		return a, errForbidden
	}
	return a, nil
}

func (op *operation) loadRemoteProbe(a CompanyAgent) (remoteProbe, error) {
	p := remoteProbe{actor: op.actor.Actor.ID}
	r := &p.settings
	var approved registry.Revision
	err := op.row(`SELECT r.card_url,COALESCE(r.credential_ref,''),r.connection_mode,r.timeout_seconds,r.cost_policy_id,
 COALESCE(r.discovered_revision,0),COALESCE(r.approved_revision,0),COALESCE(v.card_url,''),COALESCE(v.digest,''),COALESCE(v.capabilities->'card','{}'::jsonb),r.xmin::text,COALESCE(d.digest,'')
 FROM gateway_remote_agents r LEFT JOIN gateway_remote_revisions v ON v.agent_id=r.agent_id AND v.revision=r.approved_revision
 LEFT JOIN gateway_remote_revisions d ON d.agent_id=r.agent_id AND d.revision=r.discovered_revision
 WHERE r.agent_id=$1`, a.ID).Scan(&r.CardURL, &r.CredentialRef, &r.ConnectionMode, &r.Timeout, &r.CostPolicyID, &p.discovered, &p.approvedRevision, &approved.CardURL, &approved.Digest, &approved.Card, &p.rowVersion, &p.candidateDigest)
	if err != nil {
		return p, missing(err)
	}
	if p.approvedRevision != 0 {
		p.approved = &approved
	}
	p.target, err = op.gateway.remoteConfig.target(*r)
	if err == nil && p.target.Pricing != a.Pricing {
		return p, errState
	}
	return p, err
}

// Never wait on the upstream while holding the gateway transaction lock.
// Reauthenticate and compare both revision pointers before storing results.
func (g *Gateway) syncRemoteAgent(req *http.Request) (reply, error) {
	var p remoteProbe
	_, err := g.execute(req, workbenchPlatformPolicyWrite, "company_agent.probe", func(op *operation) (reply, error) {
		a, err := op.remoteAgent()
		if err != nil {
			return reply{}, err
		}
		if err := decode(req, &struct{}{}, true); err != nil {
			return reply{}, err
		}
		p, err = op.loadRemoteProbe(a)
		return reply{}, err
	})
	if err != nil {
		return reply{}, err
	}
	id, err := randomID("sync")
	if err != nil {
		return reply{}, err
	}
	d, probeErr := p.discover(req.Context())
	return g.execute(req, workbenchPlatformPolicyWrite, "company_agent.sync", func(op *operation) (reply, error) {
		a, err := op.remoteAgent()
		if err != nil {
			return reply{}, err
		}
		return op.storeRemoteProbe(a, p, id, d, probeErr)
	})
}

func (p remoteProbe) discover(ctx context.Context) (registry.Discovery, error) {
	source := registry.Remote{CardURL: p.settings.CardURL, AllowedEndpoints: p.target.AllowedEndpoints, Timeout: time.Duration(p.settings.Timeout) * time.Second}
	return source.Discover(ctx, p.target.Client, p.approved)
}

func (op *operation) storeRemoteProbe(a CompanyAgent, p remoteProbe, id string, d registry.Discovery, probeErr error) (reply, error) {
	current, err := op.loadRemoteProbe(a)
	if err != nil {
		return reply{}, err
	}
	if current.actor != p.actor {
		return reply{}, errForbidden
	}
	// A failure or an unchanged refresh also supersedes in-flight results,
	// even when neither revision pointer moved.
	if current.rowVersion != p.rowVersion || current.settings != p.settings || current.discovered != p.discovered || current.approvedRevision != p.approvedRevision {
		return reply{}, errVersion
	}
	op.event.RequestID = id
	if probeErr != nil {
		op.event.ReasonCode = "discovery_failed"
		_, err := op.exec(`UPDATE gateway_remote_agents SET health='unhealthy',sync_status='failed',incompatible=true WHERE agent_id=$1`, a.ID)
		return respond(202, map[string]string{"sync_id": id, "sync_status": "failed"}), err
	}
	rev := p.discovered
	c := d.Candidate
	// A refresh must not invalidate pending reviews or replace their submitter.
	if op.actor.Actor.Kind != "system" || p.candidateDigest != c.Digest {
		rev++
		iface := c.Interfaces[0]
		diff, err := json.Marshal(map[string]any{"changes": append([]string{}, d.Changes...), "submitted_by": p.actor, "sync_id": id})
		if err != nil {
			return reply{}, err
		}
		_, err = op.exec(`INSERT INTO gateway_remote_revisions(agent_id,revision,card_url,credential_ref,connection_mode,
 timeout_seconds,cost_policy_id,endpoint,protocol_version,capabilities,digest,diff)
 SELECT agent_id,$2,card_url,credential_ref,connection_mode,timeout_seconds,cost_policy_id,$3,$4,
 jsonb_build_object('streaming',COALESCE($5::jsonb#>'{capabilities,streaming}','false'::jsonb),'card',$5::jsonb,'binding',$6::text,'tenant',$7::text),$8,$9 FROM gateway_remote_agents WHERE agent_id=$1`,
			a.ID, rev, iface.URL, iface.ProtocolVersion, string(c.Card), iface.Binding, iface.Tenant, c.Digest, string(diff))
		if err != nil {
			return reply{}, err
		}
	}
	incompatible := p.approved == nil || p.approved.Digest != c.Digest || len(d.Changes) > 0
	_, err = op.exec(`UPDATE gateway_remote_agents SET health='healthy',sync_status='succeeded',
 last_success_at=$2,discovered_revision=$3,incompatible=$4 WHERE agent_id=$1`, a.ID, op.now, rev, incompatible)
	op.event.Revision = rev
	return respond(202, map[string]any{"sync_id": id, "sync_status": "succeeded", "discovered_revision": rev}), err
}

func approveRemoteAgent(op *operation) (reply, error) {
	a, err := op.remoteAgent()
	if err != nil {
		return reply{}, err
	}
	var b struct {
		Revision int64               `json:"expected_revision"`
		Digest   string              `json:"digest"`
		Reason   string              `json:"reason"`
		Contract PublicationContract `json:"contract"`
	}
	if err := decode(op.request, &b, false); err != nil {
		return reply{}, err
	}
	if !b.Contract.valid() || b.Contract.capability() != a.Capability || b.Revision <= 0 || len(b.Digest) != 64 || !validLabel(b.Reason, 256) {
		return reply{}, invalid("Invalid remote review")
	}
	p, err := op.loadRemoteProbe(a)
	if err != nil {
		return reply{}, err
	}
	if p.discovered != b.Revision {
		return reply{}, errVersion
	}
	if p.approvedRevision == b.Revision {
		return reply{}, errState
	}
	var streaming bool
	var author, submitter, digest, endpoint string
	err = op.row(`SELECT h.published_by,v.diff->>'submitted_by',v.digest,v.endpoint,COALESCE(v.capabilities @> '{"streaming":true}',false)
 FROM gateway_remote_agents r JOIN gateway_remote_revisions v ON v.agent_id=r.agent_id AND v.revision=r.discovered_revision
 JOIN gateway_release_revisions h ON h.catalog_agent_id=r.agent_id AND h.revision=1
 WHERE r.agent_id=$1 AND r.health='healthy' AND r.sync_status='succeeded' FOR UPDATE OF r`, a.ID).Scan(&author, &submitter, &digest, &endpoint, &streaming)
	if missing(err) == errNotFound {
		return reply{}, errState
	}
	if err != nil {
		return reply{}, err
	}
	if author == "" || submitter == "" || author == p.actor || submitter == p.actor || !slices.Contains(p.target.AllowedEndpoints, endpoint) {
		return reply{}, errForbidden
	}
	if int(b.Contract.Timeout) > p.settings.Timeout || (b.Contract.Capabilities["streaming"] && !streaming) {
		return reply{}, invalid("Contract exceeds remote capabilities")
	}
	if digest != b.Digest {
		return reply{}, errVersion
	}
	op.event.Reason = b.Reason
	op.event.Revision = b.Revision
	op.event.PreviousRevision = p.approvedRevision
	_, err = op.exec(`INSERT INTO gateway_remote_approvals(agent_id,revision,approved_by,review)
 VALUES ($1,$2,$3,jsonb_build_object('reason',$4::text,'digest',$5::text,'contract',$6::jsonb))`, a.ID, b.Revision, p.actor, b.Reason, digest, string(b.Contract.json()))
	if err != nil {
		return reply{}, err
	}
	_, err = op.exec(`UPDATE gateway_remote_agents SET approved_revision=$2,incompatible=false WHERE agent_id=$1`, a.ID, b.Revision)
	return respond(200, map[string]any{"agent_id": a.ID, "approved_revision": b.Revision, "approved_by": p.actor}), err
}
