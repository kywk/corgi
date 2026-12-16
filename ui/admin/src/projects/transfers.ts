import { AdminError, json, type AdminRequest } from '../api';
import { previewBindings } from './subproject-bindings';

type Impact = { epoch: number; revision: number; runningTasks: number; requirements: number };
export type Options = Impact & { targets: string[]; canAcceptImmediately: string[] };
export type Transfer = Impact & {
  transferId: string; projectId: string; sourceWorkspaceId: string; targetWorkspaceId: string;
  status: 'pending' | 'accepted' | 'rejected' | 'cancelled'; reason: string; decisionReason: string;
};
export const decisions = { accept: 'accepted', reject: 'rejected', cancel: 'cancelled' } as const;
export type Decision = keyof typeof decisions;
const root = (workspace: string) => '/workspaces/' + encodeURIComponent(workspace);
const path = (workspace: string, project: string) => root(workspace) + '/projects/' + encodeURIComponent(project) + '/transfers';

export async function readTransfers(request: AdminRequest, workspace: string, signal: AbortSignal) {
  const { transfers } = await request<{ transfers: Transfer[] }>(root(workspace) + '/transfers', { signal });
  if (transfers.some(t => t.sourceWorkspaceId === t.targetWorkspaceId ||
    (t.sourceWorkspaceId !== workspace && t.targetWorkspaceId !== workspace))) throw new AdminError(404);
  return transfers;
}

// Each acceptance closes the old epoch. A later departure supersedes every earlier arrival.
export function arrivals(rows: Transfer[], workspace: string) {
  const latest = new Map<string, Transfer>();
  for (const row of rows) {
    if (row.status === 'accepted' && row.epoch > (latest.get(row.projectId)?.epoch ?? 0)) latest.set(row.projectId, row);
  }
  return [...latest.values()].filter(row => row.targetWorkspaceId === workspace);
}

export function readOptions(request: AdminRequest, workspace: string, project: string, signal: AbortSignal) {
  return request<Options>(path(workspace, project), { signal });
}

export async function readArrival(request: AdminRequest, workspace: string, row: Transfer, canConfigure: boolean, signal: AbortSignal) {
  if (row.targetWorkspaceId !== workspace || row.status !== 'accepted') throw new AdminError(404);
  const options = await readOptions(request, workspace, row.projectId, signal);
  if (options.epoch !== row.epoch + 1) throw new AdminError(409);
  const child = { workspaceId: workspace, id: row.projectId, revision: options.revision };
  const preview = canConfigure ? await previewBindings(request, child, [], signal) : undefined;
  return { child, preview };
}

export function proposal(request: AdminRequest, workspace: string, project: string) {
  let previous: { body: string; key: string } | undefined;
  return async (options: Options, targetWorkspaceId: string, reason: string, acceptImmediately: boolean) => {
    if (!reason.trim() || targetWorkspaceId === workspace || !options.targets.includes(targetWorkspaceId) ||
      (acceptImmediately && !options.canAcceptImmediately.includes(targetWorkspaceId))) throw new AdminError(400);
    const { epoch, revision } = options;
    const body = { targetWorkspaceId, reason: reason.trim(), epoch, revision, acceptImmediately };
    const fingerprint = JSON.stringify(body);
    if (previous?.body !== fingerprint) previous = { body: fingerprint, key: crypto.randomUUID() };
    const result = await request<Transfer>(path(workspace, project), json('POST', body, { 'Idempotency-Key': previous.key }));
    if (result.projectId !== project || result.sourceWorkspaceId !== workspace || result.targetWorkspaceId !== targetWorkspaceId ||
      result.epoch !== epoch || result.revision !== revision) throw new AdminError(404);
    return result;
  };
}

export async function decide(request: AdminRequest, workspace: string, row: Transfer, decision: Decision, reason: string) {
  if (workspace !== (decision === 'cancel' ? row.sourceWorkspaceId : row.targetWorkspaceId)) throw new AdminError(404);
  if (!reason.trim() || row.status !== 'pending') throw new AdminError(400);
  const { transferId, revision, epoch } = row;
  const url = root(workspace) + '/transfers/' + encodeURIComponent(transferId) + '/' + decision;
  const result = await request<Transfer>(url, json('POST', { revision, epoch, reason: reason.trim() }));
  if (result.transferId !== transferId || result.projectId !== row.projectId || result.sourceWorkspaceId !== row.sourceWorkspaceId ||
    result.targetWorkspaceId !== row.targetWorkspaceId || result.revision !== revision || result.epoch !== epoch ||
    result.status !== decisions[decision]) throw new AdminError(404);
  return result;
}
