import { json } from './api';
import type { AdminRequest, WorkspaceAssignmentSettings } from './api';
import type { AgentResourceRef } from './agent-resource-config';
import { policyPreviewHeaders } from './agent-resource-policy/api';
import type { PolicyProblem, PolicySnapshot } from './agent-resource-policy/api';

export type ResourceKind = 'harness' | 'skill';

export interface InventoryResource {
  resource_id: string;
  kind: ResourceKind;
  name: string;
  status: 'active' | 'archived';
  latest_revision: number;
}

export interface ResourceOption {
  ref: AgentResourceRef;
  name: string;
  status: 'published' | 'archived' | 'revoked';
}

type ResourceSource = 'platform_resource' | 'project_resource' | 'catalog_harness' | 'assignment_domain_instructions'
  | 'assignment_harness' | 'catalog_manual_skill' | 'assignment_manual_skill';

interface ResolutionEntry {
  kind: ResourceKind;
  source: ResourceSource;
  trust: 'platform' | 'project';
  required: boolean;
  ref?: AgentResourceRef;
  manual_id?: string;
  name?: string;
  text_body?: string;
  text_size_bytes: number;
  required_tools: string[];
}

export interface ResourcePreviewResult {
  platform_options: Record<'allowed_harness_refs' | 'required_skill_refs' | 'allowed_skill_refs' | 'default_skill_refs', ResourceOption[]>;
  platform_skill_selection: 'inherit' | 'explicit';
  blockers: (PolicyProblem & { limit_bytes?: number; actual_bytes?: number })[];
  policy_resolution?: PolicySnapshot;
  resolution?: {
    agent_revision: number;
    assignment_revision: number;
    resolved_text_size_bytes: number;
    entries: ResolutionEntry[];
  };
}

export type ResourcePreviewTarget = { project: string; workspace: string; agent: string };

export interface ResourcePreviewInput {
  agent_revision: number;
  assignment_revision: number;
  assignment?: WorkspaceAssignmentSettings;
}

function collectionPath(project?: string) {
  return project ? `/projects/${encodeURIComponent(project)}/agent-resources` : '/agent-resources';
}

export async function readResourceInventory(request: AdminRequest, project: string | undefined, signal: AbortSignal) {
  const path = collectionPath(project);
  const resources: InventoryResource[] = [];
  const query = new URLSearchParams({ status: 'active', limit: '200' });
  do {
    const page = await request<{ resources: InventoryResource[]; next_cursor?: string }>(`${path}?${query}`, { signal });
    resources.push(...page.resources);
    if (!page.next_cursor) return resources;
    query.set('cursor', page.next_cursor);
  } while (true);
}

export async function readResourceVersions(request: AdminRequest, project: string | undefined, id: string, signal: AbortSignal) {
  const path = `${collectionPath(project)}/${encodeURIComponent(id)}/versions`;
  const options: ResourceOption[] = [];
  const query = new URLSearchParams({ limit: '200' });
  do {
    const page = await request<{
      versions: { resource_id: string; revision: number; name: string; status: 'published' | 'revoked' }[];
      next_before_revision?: number;
    }>(`${path}?${query}`, { signal });
    for (const version of page.versions) {
      options.push({
        ref: { resource_id: version.resource_id, revision: version.revision }, name: version.name, status: version.status,
      });
    }
    if (!page.next_before_revision) return options;
    query.set('before_revision', String(page.next_before_revision));
  } while (true);
}

export function requestResourcePreview(request: AdminRequest, { project, workspace, agent }: ResourcePreviewTarget,
  input: ResourcePreviewInput, signal: AbortSignal) {
  const [p, w, a] = [project, workspace, agent].map(encodeURIComponent);
  return request<ResourcePreviewResult>(`/projects/${p}/workspaces/${w}/agents/${a}/agent-resources/preview`, {
    ...json('POST', input, policyPreviewHeaders), signal,
  });
}
