import { AdminError, json } from '../api';
import type { AdminRequest, Project, ProjectGrant } from '../api';

export type AccessClient = { accessClient: string; name: string; enabled: boolean; grants: ProjectGrant[] };
export type Directory = { items: AccessClient[]; revision: number };
export const registration = { requestAgent: '申請 Agent', registerSkill: '註冊 Skill', registerHarness: '註冊 Harness' };
export const execution = { discover: '探索', invoke: '呼叫', read: '讀取任務', resume: '續行', cancel: '取消任務' };
export const purposes = {
  註冊: Object.keys(registration),
  執行: ['invoke', 'read', 'resume', 'cancel'],
  監測: ['discover'],
};

const path = (workspace: string) => '/workspaces/' + encodeURIComponent(workspace) + '/access-clients';
export function readClients(request: AdminRequest, workspace: string, signal: AbortSignal) {
  return request<Directory>(path(workspace), { signal });
}

// PUT replaces every Project. Keep the other ceilings from the same Workspace revision.
export async function saveClient(request: AdminRequest, workspace: string, revision: number,
  client: AccessClient, grant: ProjectGrant) {
  const { name, enabled, accessClient } = client;
  const grants = client.grants.filter(g => g.projectId !== grant.projectId);
  grants.push(grant);
  const saved = await request<AccessClient & { revision: number }>(path(workspace) + '/' + encodeURIComponent(accessClient),
    json('PUT', { name: name.trim(), enabled, grants, revision }));
  if (saved.accessClient !== accessClient) throw new AdminError(409);
  return saved;
}

export function validGrant({ actions, targets }: ProjectGrant) {
  return actions.length > 0 && (targets.length > 0 || actions.every(a => Object.hasOwn(registration, a))) &&
    targets.every(t => (t === '*' && targets.length === 1) || /^[a-z0-9][a-z0-9_-]*$/.test(t));
}

export function withinCeiling(grant: ProjectGrant, ceiling: ProjectGrant) {
  return ceiling.enabled && grant.enabled && ceiling.projectId === grant.projectId && validGrant(grant) &&
    grant.actions.every(a => ceiling.actions.includes(a)) &&
    grant.targets.every(t => ceiling.targets.includes('*') || ceiling.targets.includes(t));
}

export function validNamespace(value: string) {
  return /^(?!(?:corgi|platform|system)(?:\.|$))[a-z0-9]+(?:-[a-z0-9]+)*(?:\.[a-z0-9]+(?:-[a-z0-9]+)*)*$/.test(value);
}

export function emptyManifest({ id, slug }: Project, accessClient: string, namespace: string) {
  if (namespace && !validNamespace(namespace)) throw new Error('Namespace 格式不符');
  return JSON.stringify({
    manifestVersion: '1.0', project: { id, slug: slug || undefined }, accessClient,
    namespace: namespace || undefined, agents: [], skills: [], harnesses: [],
  }, null, 2);
}
