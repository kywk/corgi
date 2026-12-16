import { AdminError, json, type AdminRequest } from '../api';
import type { Subproject } from './subproject-policy';

type Pin = { publicationId: string; publicationRevision: number };
export type Publication = Pin & { alias: string; agentId: string; providerId?: string; modelId?: string };
export type Proposal = Pin & { name: string; enabled: boolean };
export type Requirement = Partial<Pin> & {
  name: string; requirementId: string; requirementRevision: number; skills: string[];
  bindingId?: string; bindingRevision?: number; enabled: boolean; missing: string[]; proposed?: Proposal;
};
export type Preview = {
  projectId: string; revision: number; previewHash: string; bindings: Requirement[]; publications: Publication[];
};
type Child = Pick<Subproject, 'workspaceId' | 'id' | 'revision'>;
const workspace = (child: Child) => '/workspaces/' + encodeURIComponent(child.workspaceId);
const availability = (child: Child) => workspace(child) + '/projects/' + encodeURIComponent(child.id) + '/availability';

export function samePin(a: Partial<Pin>, b: Partial<Pin>) {
  return a.publicationId === b.publicationId && a.publicationRevision === b.publicationRevision;
}

export function canApprove(preview: Preview, changes: Proposal[]) {
  const proposed = preview.bindings.filter(row => row.proposed);
  return !!preview.previewHash && changes.length > 0 && changes.length === proposed.length &&
    changes.every(change => proposed.some(row => row.name === change.name && !row.missing.length &&
      row.proposed?.name === change.name && samePin(row.proposed, change) && row.proposed.enabled === change.enabled));
}

export async function previewBindings(request: AdminRequest, child: Child, bindings: Proposal[], signal?: AbortSignal, accessClient?: string) {
  const data = await request<Preview>(workspace(child) + '/subproject-bindings/preview', {
    ...json('POST', { projectId: child.id, revision: child.revision, bindings, accessClient }), signal,
  });
  if (data.projectId !== child.id) throw new AdminError(404);
  if (data.revision !== child.revision) throw new AdminError(409);
  return data;
}

export async function applyBindings(request: AdminRequest, child: Child, bindings: Proposal[], preview: Preview, accessClient?: string) {
  if (preview.projectId !== child.id || preview.revision !== child.revision || !canApprove(preview, bindings)) {
    throw new AdminError(409);
  }
  const result = await request<Preview & { auditId: string }>(workspace(child) + '/subproject-bindings/apply',
    json('POST', { projectId: child.id, revision: child.revision, bindings, accessClient, previewHash: preview.previewHash }));
  if (result.projectId !== child.id) throw new AdminError(404);
  return result;
}

type Switch = { projectId: string; enabled: boolean; revision: number };

export async function readChildSwitch(request: AdminRequest, child: Child, signal: AbortSignal) {
  const state = await request<Switch>(availability(child), { signal });
  if (state.projectId !== child.id) throw new AdminError(404);
  return state;
}

export function toggleChild(request: AdminRequest, child: Child, state: Switch) {
  if (state.projectId !== child.id) throw new AdminError(404);
  return request<Switch>(availability(child), json('PUT', { enabled: !state.enabled, revision: state.revision }));
}
