package gateway

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"

	"github.com/lib/pq"
)

type keyGrant struct {
	ProjectID        string   `json:"projectId"`
	Enabled          bool     `json:"enabled"`
	Actions          []string `json:"actions"`
	Targets          []string `json:"targets"`
	CreateSubproject bool     `json:"createSubproject"`
}

func (op *operation) validateGrants(k *ProjectKey, issue bool) error {
	if !op.coversGrants(workbenchKeyIssue, k.WorkspaceID, k.Grants) {
		return errNotFound
	}
	slices.SortFunc(k.Grants, func(a, b keyGrant) int { return strings.Compare(a.ProjectID, b.ProjectID) })
	active := false
	for i := range k.Grants {
		g := &k.Grants[i]
		if !validID(g.ProjectID) || i > 0 && k.Grants[i-1].ProjectID == g.ProjectID {
			return invalid("Invalid or duplicate projectId")
		}
		if !g.Enabled {
			g.CreateSubproject = false
			if g.Actions == nil {
				g.Actions = []string{}
			}
			if g.Targets == nil {
				g.Targets = []string{}
			}
		} else if g.CreateSubproject {
			return invalid("Subproject creation is not available")
		}
		v := consumerGrant{Enabled: g.Enabled, Actions: g.Actions, Targets: g.Targets}
		for _, target := range v.Targets {
			if keyLeakSourceCredential.MatchString(target) {
				return invalid("Invalid target")
			}
		}
		if err := v.validate(); err != nil {
			return err
		}
		g.Actions, g.Targets = v.Actions, v.Targets
		var status string
		var child bool
		var rps, maxJobs int64
		if err := op.row(`SELECT status,rps_limit,COALESCE((limits->>'max_concurrency')::bigint,0),is_subproject FROM gateway_projects WHERE workspace_id=$1 AND id=$2 FOR SHARE`, k.WorkspaceID, g.ProjectID).Scan(&status, &rps, &maxJobs, &child); err != nil {
			return missing(err)
		}
		if child {
			return errState
		}
		if !g.Enabled {
			continue
		}
		if status == "archived" {
			return errState
		}
		active = active || status == "active"
		if rps > 0 && k.RateLimitRPS > rps || k.MaxConcurrency > maxJobs {
			return invalid("Key limit exceeds a project ceiling")
		}
	}
	// Empty disabled grants are tombstones, not visible assignments.
	k.Grants = slices.DeleteFunc(k.Grants, func(g keyGrant) bool { return !g.Enabled && len(g.Actions) == 0 && len(g.Targets) == 0 })
	if issue && !active {
		return invalid("At least one active project is required")
	}
	if k.AccessClient != "" {
		return op.checkCredentialClient(workbenchKeyIssue, k.WorkspaceID, k.AccessClient, k.Grants)
	}
	return nil
}

func (op *operation) replaceGrants(k ProjectKey) error {
	// Keep immutable consumer IDs so later grants cannot inherit a different identity.
	_, err := op.exec(`UPDATE gateway_consumers SET enabled=false,create_subproject=false,actions='{}',targets='{}' WHERE workspace_id=$1 AND lineage_id=$2`, k.WorkspaceID, k.LineageID)
	if err != nil {
		return err
	}
	for _, g := range k.Grants {
		id, err := randomID("consumer-")
		if err != nil {
			return err
		}
		_, err = op.exec(`INSERT INTO gateway_consumers(id,workspace_id,lineage_id,project_id,enabled,actions,targets,create_subproject,created_at,access_client_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT(workspace_id,lineage_id,project_id)
 DO UPDATE SET enabled=excluded.enabled,actions=excluded.actions,targets=excluded.targets,create_subproject=excluded.create_subproject`,
			id, k.WorkspaceID, k.LineageID, g.ProjectID, g.Enabled, pq.Array(g.Actions), pq.Array(g.Targets), g.CreateSubproject, op.now, k.AccessClient)
		if err != nil {
			return err
		}
	}
	return nil
}

func expandsGrants(old, next []keyGrant) bool {
	byProject := make(map[string]keyGrant, len(old))
	for _, g := range old {
		byProject[g.ProjectID] = g
	}
	for _, g := range next {
		if !g.Enabled {
			continue
		}
		prev := byProject[g.ProjectID]
		if !prev.Enabled || g.CreateSubproject && !prev.CreateSubproject || !subset(g.Actions, prev.Actions) || !slices.Contains(prev.Targets, "*") && !subset(g.Targets, prev.Targets) {
			return true
		}
	}
	return false
}

func decodeKeyGrants(raw []byte, dest *[]keyGrant) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(dest) != nil {
		return invalid("Invalid grants")
	}
	return nil
}
