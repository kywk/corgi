package gateway

import (
	"database/sql"
	"encoding/base64"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func consumerAvailability(op *operation) (reply, error) {
	a, r := op.actor, op.request
	if a.keyID == "" {
		return reply{}, errUnauthenticated
	}
	if r.PathValue("project") != a.ProjectID || !consumerProjectID.MatchString(a.ProjectID) {
		return reply{}, errProjectInaccessible
	}
	if a.parentProjectID != "" {
		if r.Method == http.MethodPost || r.URL.RawQuery != "" {
			return reply{}, invalid("Subprojects require discovery")
		}
		if !a.hasConsumerAction("discover") {
			return reply{}, errRegistrationDenied
		}
		s, err := op.subprojectAvailability(a.WorkspaceID, a.ProjectID, a.accessClientID, a.consumerTargets)
		if err != nil {
			return reply{}, err
		}
		return op.consumerHeartbeatReply(s.Available > 0, s.revision, s.Agents, s.validator)
	}
	m, err := op.heartbeatInput()
	if err != nil {
		return reply{}, err
	}
	var active bool
	var revision int64
	err = op.row(`SELECT p.status='active',w.availability_revision FROM gateway_projects p
 JOIN gateway_workspaces w ON w.id=p.workspace_id WHERE w.id=$1 AND p.id=$2`, a.WorkspaceID, a.ProjectID).Scan(&active, &revision)
	if err != nil {
		return reply{}, missing(err)
	}
	agents, err := op.handshakeAgents(m, active)
	if err != nil {
		return reply{}, err
	}
	// A selector for a hidden or nonexistent pin must not disclose progress
	// for a different binding of the same requirement.
	if r.Method == http.MethodPost {
		for i, raw := range array(m, "agents") {
			d := raw.(crObject)
			if d["bindingId"] != nil && agents[i]["bindingId"] == nil && agents[i]["reason"] != "binding_conflict" {
				agents[i] = op.initialAgentStatus(regString(d, "name"), "", nil, false, active)
			}
		}
	}
	return op.consumerHeartbeatReply(active, revision, agents, regString(m, "manifestHash"))
}

func (op *operation) consumerHeartbeatReply(active bool, revision int64, agents []crObject, validator string) (reply, error) {
	a, r := op.actor, op.request
	snapshot := crObject{"id": a.ProjectID, "accessClient": a.accessClientID, "available": active, "revision": max(revision, 1), "agents": agents}
	out := respond(http.StatusOK, snapshot)
	out.headers = map[string]string{"Date": op.now.UTC().Format(http.TimeFormat), "Cache-Control": "private, no-cache"}
	if r.Method != http.MethodPost {
		tag, match := op.heartbeatETag(snapshot, validator)
		out.headers["ETag"] = tag
		if match {
			out.status = http.StatusNotModified
			out.body = nil
		}
	}
	local := *op
	local.actor.accessClientID = a.executionClient()
	if err := local.observeHeartbeat(); err != nil {
		return reply{}, err
	}
	return out, nil
}

func (op *operation) heartbeatInput() (crObject, error) {
	a, r := op.actor, op.request
	discover := a.hasConsumerAction("discover")
	var query crObject
	var hash string
	var err error
	if r.Method == http.MethodPost {
		if !discover && !a.hasConsumerAction("invoke") && !a.hasConsumerAction("requestAgent") {
			return nil, errRegistrationDenied
		}
		query, err = registrationInput(r, "Query")
		if err != nil {
			return nil, err
		}
		if query["includeDiscovered"] == true && !discover {
			return nil, errRegistrationDenied
		}
		hash = regString(query, "manifestHash")
	} else {
		if !discover {
			return nil, errRegistrationDenied
		}
		hash, err = consumerQuery(op, "manifestHash")
		if err != nil {
			return nil, err
		}
		if hash == "" {
			return crObject{"source": "discover"}, nil
		}
		schemas, err := registrationSchemas()
		if err != nil {
			return nil, err
		}
		if schemas["Digest"].Validate(hash) != nil {
			return nil, invalid("Invalid manifestHash")
		}
	}
	var raw []byte
	err = op.row("SELECT manifest_index FROM gateway_client_manifests WHERE "+regScope+" AND manifest_hash=$4", op.regArgs(hash)...).Scan(&raw)
	m := crObject{}
	if err == nil {
		m, err = regObject(raw)
	} else if err == sql.ErrNoRows && query != nil {
		err = nil
	}
	if err != nil {
		return nil, missing(err)
	}
	m["source"] = "manifest"
	if query != nil {
		if query["includeDiscovered"] == true {
			m["source"] = "hybrid"
		}
		m["agents"] = heartbeatSelectors(m, query)
	}
	return m, nil
}

// Hydrate only exact declarations. Keep unknown names in request order without
// letting a guessed hash expose another item's registration state.
func heartbeatSelectors(m, query crObject) []any {
	saved := map[string]crObject{}
	for _, v := range array(m, "agents") {
		d := v.(crObject)
		saved[regString(d, "name")] = d
	}
	out := []any{}
	for _, v := range array(query, "agents") {
		s := v.(crObject)
		name := regString(s, "name")
		d := saved[name]
		if d == nil || d["requirementHash"] != s["requirementHash"] {
			d = crObject{"name": name}
		} else if s["bindingId"] != nil {
			if d["bindingId"] != nil && (d["bindingId"] != s["bindingId"] || d["bindingRevision"] != s["bindingRevision"]) {
				d = crObject{"name": name}
			} else {
				d = maps.Clone(d)
				d["bindingId"], d["bindingRevision"] = s["bindingId"], s["bindingRevision"]
			}
		}
		out = append(out, d)
	}
	return out
}

// The weak validator ignores per-request trace IDs and the moving clock of
// freshly generated snapshots. Actual sample times and evidence bounds remain
// part of the projection. Keep the original earliest expiry across 304s.
func (op *operation) heartbeatETag(snapshot crObject, hash string) (string, bool) {
	a, r := op.actor, op.request
	now := op.now.UTC()
	until := now.Add(90 * time.Second)
	agents := []crObject{}
	for _, status := range snapshot["agents"].([]crObject) {
		x := maps.Clone(status)
		if problem, ok := x["error"].(crObject); ok {
			x["error"] = without(problem, "traceId")
		}
		for field, ttl := range map[string]time.Duration{"onlineValidUntil": 30 * time.Second, "statusValidUntil": 90 * time.Second} {
			deadline, _ := x[field].(time.Time)
			if deadline.Before(until) {
				until = deadline
			}
			if deadline.Equal(now.Add(ttl)) && (field == "statusValidUntil" || x["online"] == "unknown" && x["observedAt"] == now) {
				delete(x, field)
			}
		}
		if x["online"] == "unknown" && x["observedAt"] == now {
			delete(x, "observedAt")
		}
		agents = append(agents, x)
	}
	digest := jsonHash(op.regArgs(a.keyID, a.consumerActions, a.consumerTargets, r.Header.Get("Corgi-Instance-Id"), r.Header.Get("Corgi-Manifest-Hash"), hash, without(snapshot, "agents"), agents))
	tagFor := func(expiry int64) string {
		return `W/"` + strconv.FormatInt(expiry, 10) + "." + base64.RawURLEncoding.EncodeToString(jsonHash([]any{digest, expiry})) + `"`
	}
	for _, line := range r.Header.Values("If-None-Match") {
		for item := range strings.SplitSeq(line, ",") {
			tag := strings.TrimPrefix(strings.TrimSpace(item), "W/")
			value, _, ok := strings.Cut(strings.TrimPrefix(tag, `"`), ".")
			if !ok {
				continue
			}
			expires, err := strconv.ParseInt(value, 10, 64)
			if err == nil && now.UnixNano() < expires && expires <= until.UnixNano() && "W/"+tag == tagFor(expires) {
				return "W/" + tag, true
			}
		}
	}
	return tagFor(until.UnixNano()), false
}
