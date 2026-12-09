package gateway

import (
	"bytes"
	"encoding/json"

	"github.com/whippet/corgi/internal/agentresources"
)

// Decode the package fields in a non-null capabilities report. Omitted arrays
// are empty. A present array must have the wire shape of the corresponding B4 field.
func decodeAgentResourcePackageCapabilities(c *agentresources.Capabilities, hosts, ready json.RawMessage) error {
	if hosts != nil && (json.Unmarshal(hosts, &c.PackageHosts) != nil || c.PackageHosts == nil) {
		return invalid("Expected a package_hosts array")
	}
	if ready != nil {
		d := json.NewDecoder(bytes.NewReader(ready))
		d.DisallowUnknownFields()
		if err := d.Decode(&c.ReadyPackages); err != nil || c.ReadyPackages == nil {
			return invalid("Expected a ready_packages array")
		}
	}
	return nil
}

// Register and heartbeat call this before saving a replacement
// capabilities report. The node's enrolled projects bound the version lookup.
func (op *operation) validateAgentResourcePackageCapabilities(node Node, c *agentresources.Capabilities) error {
	if c == nil {
		return nil
	}
	if len(c.PackageHosts) > 32 || len(c.ReadyPackages) > 256 {
		return invalid("Agent resource package capabilities exceed the list limits")
	}
	hosts := make(map[string]bool, len(c.PackageHosts))
	for _, host := range c.PackageHosts {
		if !validID(host) || hosts[host] {
			return invalid("Invalid or repeated package host type")
		}
		hosts[host] = true
	}
	type projectRef struct {
		scope Scope
		ref   agentresources.Ref
	}
	seen := make(map[projectRef]bool, len(c.ReadyPackages))
	for _, ready := range c.ReadyPackages {
		key := projectRef{Scope{WorkspaceID: ready.WorkspaceID, ProjectID: ready.ProjectID}, ready.Ref}
		if !validID(ready.WorkspaceID) || !validID(ready.ProjectID) || !validID(ready.Ref.ResourceID) || ready.Ref.Revision < 1 ||
			!hosts[ready.HostType] || !agentResourcePackageDigest.MatchString(ready.PackageSHA256) || seen[key] {
			return invalid("Invalid or repeated ready package declaration")
		}
		seen[key] = true
	}
	for _, ready := range c.ReadyPackages {
		if !node.allows(ready.WorkspaceID, ready.ProjectID) {
			return errNotFound
		}
	}
	if len(c.ReadyPackages) == 0 {
		return nil
	}
	data, err := json.Marshal(c.ReadyPackages)
	if err != nil {
		return err
	}
	// Check the report together and only read package metadata. Archived
	// resources may still be used by assignments that already pin their version.
	var visible, matched int
	err = op.row(`WITH reported AS (
		SELECT workspace_id,project_id,ref->>'resource_id' AS resource_id,(ref->>'revision')::bigint AS revision,host_type,package_sha256
		FROM jsonb_to_recordset($1::jsonb) AS p(workspace_id text,project_id text,ref jsonb,host_type text,package_sha256 text)
	)
	SELECT count(*),count(*) FILTER (WHERE v.settings #>> '{package,host_type}'=p.host_type
		AND v.settings #>> '{package,sha256}'=p.package_sha256)
	FROM reported p
	JOIN gateway_agent_resources r ON r.id=p.resource_id AND r.kind='skill' AND (r.workspace_id IS NULL OR (r.workspace_id=p.workspace_id AND r.project_id=p.project_id))
	JOIN gateway_agent_resource_versions v ON v.resource_id=r.id AND v.revision=p.revision
	WHERE NOT EXISTS (SELECT 1 FROM gateway_agent_resource_revocations x WHERE x.resource_id=v.resource_id AND x.revision=v.revision)
		AND EXISTS (SELECT 1 FROM gateway_agent_resource_version_attachments a WHERE a.resource_id=v.resource_id AND a.revision=v.revision)`,
		data).Scan(&visible, &matched)
	if err != nil {
		return err
	}
	if visible != len(c.ReadyPackages) {
		return errNotFound
	}
	if matched != visible {
		return invalid("Ready package host or digest differs from the published package")
	}
	return nil
}
