package gateway

import (
	"database/sql"
	"time"

	"github.com/lib/pq"
)

// A review page can contain several registrations for the same Client.
// Keep this projection within one request and its authorized Project.
type reviewRuntime struct {
	op       operation
	bindings map[reviewPin]consumerBinding
	hashes   map[reviewPin][]string
}

func (q *reviewRequest) clientRuntime() (*reviewRuntime, error) {
	client := q.actor.accessClientID
	if r := q.runtimeByClient[client]; r != nil {
		return r, nil
	}
	r := &reviewRuntime{op: *q.operation, bindings: make(map[reviewPin]consumerBinding), hashes: make(map[reviewPin][]string)}
	// Isolate the simulation from the administrator. No consumer Key, lineage
	// or principal is selected, and no authorization is issued.
	a := principal{Identity: Identity{WorkspaceID: q.scope.WorkspaceID, ProjectID: q.scope.ProjectID}, accessClientID: client}
	err := q.row(`SELECT cp.actions, cp.targets FROM gateway_access_client_projects cp
 JOIN gateway_access_clients ac ON (ac.workspace_id,ac.id)=(cp.workspace_id,cp.access_client_id)
 WHERE cp.workspace_id=$1 AND cp.project_id=$2 AND cp.access_client_id=$3 AND ac.enabled AND cp.enabled
 FOR SHARE OF ac,cp`, q.regArgs()...).Scan(pq.Array(&a.consumerActions), pq.Array(&a.consumerTargets))
	if err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	r.op.actor = a
	if a.hasConsumerAction("invoke") {
		bindings, err := r.op.scopedBindings("", 0, 0)
		if err != nil {
			return nil, err
		}
		for _, b := range bindings {
			r.bindings[reviewPin{b.id, b.revision}] = b
		}
		if err := r.indexLiveManifests(); err != nil {
			return nil, err
		}
	}
	if q.runtimeByClient == nil {
		q.runtimeByClient = make(map[string]*reviewRuntime)
	}
	q.runtimeByClient[client] = r
	return r, nil
}

func (q *reviewRequest) bindingObservation(item regItem) (crObject, error) {
	r, err := q.clientRuntime()
	if err != nil {
		return nil, err
	}
	pin := item.binding
	b, ok := r.bindings[pin]
	if !ok || b.name != item.name || !r.op.actor.allows("invoke", b.alias) {
		return crObject{"enabled": item.status == "enabled", "online": "unknown", "available": false, "ready": false, "observedAt": q.now.UTC(), "reason": "permission_denied"}, nil
	}
	x := r.op.initialAgentStatus(item.name, item.status, []consumerBinding{b}, false, q.project.checkCreation() == nil)
	if err := r.op.projectRuntimeStatus(x); err != nil {
		return nil, err
	}
	out := crObject{}
	for _, key := range []string{"enabled", "online", "available", "ready", "observedAt", "reason"} {
		if v, ok := x[key]; ok {
			out[key] = v
		}
	}
	var last *time.Time
	var n int
	// A process last seen before the revision existed cannot be using it.
	err = q.row(`SELECT
 (SELECT max(created_at) FROM gateway_task_binding_pins WHERE `+regScope+` AND binding_id=$4 AND binding_revision=$5),
 (SELECT count(*) FROM gateway_client_instances WHERE `+regScope+` AND manifest_hash=ANY($6::text[])
 AND last_seen>$7 AND expires_at>$8 AND last_seen>=b.created_at)
 FROM gateway_binding_revisions b WHERE `+regScope+` AND binding_id=$4 AND revision=$5`,
		q.regArgs(pin.ID, pin.Revision, pq.Array(r.hashes[pin]), q.now.Add(-instanceOnlineWindow), q.now)...).Scan(&last, &n)
	if err != nil {
		return nil, err
	}
	if last != nil {
		out["lastSubmittedAt"] = last.UTC()
	}
	if n > 0 {
		out["instanceCount"] = n
	}
	return out, nil
}

// Instances have a unique row per Client, Project and process. Only a stored
// Manifest resolving to one exact revision can attribute a live process.
func (r *reviewRuntime) indexLiveManifests() error {
	op := &r.op
	rows, err := op.rows(`SELECT m.manifest_index,m.manifest_hash FROM gateway_client_manifests m
 JOIN (SELECT DISTINCT manifest_hash FROM gateway_client_instances WHERE `+regScope+`
 AND last_seen>$4 AND expires_at>$5 AND manifest_hash IS NOT NULL) live USING(manifest_hash)
 WHERE m.workspace_id=$1 AND m.project_id=$2 AND m.access_client_id=$3`, op.regArgs(op.now.Add(-instanceOnlineWindow), op.now)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var raw []byte
		var hash string
		if err := rows.Scan(&raw, &hash); err != nil {
			return err
		}
		index, err := regObject(raw)
		if err != nil {
			return err
		}
		resources := map[string]crObject{}
		for _, v := range array(index, "resources") {
			d := v.(crObject)
			resources[regString(d, "kind")+":"+regString(d, "name")] = d
		}
		for _, v := range array(index, "agents") {
			if pin, ok := r.instancePin(v.(crObject), resources); ok {
				r.hashes[pin] = append(r.hashes[pin], hash)
			}
		}
	}
	return rows.Err()
}

func (r *reviewRuntime) instancePin(d crObject, resources map[string]crObject) (reviewPin, bool) {
	var match reviewPin
	for pin, b := range r.bindings {
		if b.name != d["name"] || !b.matchesResources(d, resources) {
			continue
		}
		if d["bindingId"] != nil {
			if pin.ID == d["bindingId"] && pin.Revision == reviewNumber(d, "bindingRevision") &&
				(b.hash == d["requirementHash"] || b.matchesExport(d) || b.hash == regDigest(without(d, "bindingId", "bindingRevision", "requirementHash"))) {
				return pin, true
			}
		} else if b.hash == d["requirementHash"] {
			if match.ID != "" {
				return reviewPin{}, false
			}
			match = pin
		}
	}
	return match, match.ID != ""
}
