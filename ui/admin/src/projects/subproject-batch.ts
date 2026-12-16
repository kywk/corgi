import { AdminError } from '../api';
import { canApprove, type Preview, type Proposal } from './subproject-bindings';
import type { Subproject } from './subproject-policy';

export type Item = { projectId: string; revision: number; activate: boolean; bindings: Proposal[]; previewHash?: string };
type Result = Preview & { activated: boolean; auditId?: string };
type Outcome = { index: number; projectId: string } & (
  { result: Result; error?: never } | { error: { code: string; message: string }; result?: never }
);
export type Batch = { batchId: string; results: Outcome[] };
export type Plan = { batchId: string; items: Item[]; results: Outcome[] };

export function validateBatch(items: Item[], response: Batch, applying?: string): Plan {
  const { batchId } = response;
  if (!/^batch_[A-Za-z0-9_-]{43}$/.test(batchId) || (applying && batchId !== applying) ||
    response.results.length !== items.length || new Set(items.map(item => item.projectId)).size !== items.length) {
    throw new AdminError(409);
  }
  const results = [...response.results].sort((a, b) => a.index - b.index);
  results.forEach(({ index, projectId, result, error }, i) => {
    const item = items[i];
    if (index !== i || projectId !== item.projectId || (result && result.projectId !== projectId) ||
      !!result === !!error) throw new AdminError(404);
    if (result && result.revision !== item.revision + (applying ? 1 : 0)) throw new AdminError(409);
  });
  const retained = items.map((item, i) => {
    const code = results[i].error?.code;
    return code === 'project_inaccessible' || code === 'forbidden'
      ? { projectId: item.projectId, revision: item.revision, activate: false, bindings: [] } : item;
  });
  return { batchId, results, items: retained };
}

export function approved(plan: Plan, original?: Plan): Item[] {
  return plan.results.flatMap(({ result, index }) => {
    const item = plan.items[index];
    if (!result || !canApprove(result, item.bindings)) return [];
    // A requirement re-created under the same name needs a new selection.
    const before = original?.results.find(row => row.projectId === item.projectId)?.result;
    if (original && result.bindings.some(row => row.proposed && !before?.bindings.some(old =>
      old.name === row.name && old.requirementId === row.requirementId))) return [];
    return [{ ...item, previewHash: result.previewHash }];
  });
}

// Apply can contain only the approved subset, so its indexes differ from preview.
export function mergeResults(plan: Plan, applied: Plan): Plan {
  const byId = new Map(applied.results.map(row => [row.projectId, row]));
  return { ...plan, results: plan.results.map(row => {
    const outcome = byId.get(row.projectId);
    if (outcome) return { ...outcome, index: row.index };
    if (row.error) return row;
    return { index: row.index, projectId: row.projectId,
      error: { code: 'missing_resources', message: '缺件或版本不符，未套用' } };
  }) };
}

export function failedItems(plan: Plan, latest: Subproject[]) {
  return plan.results.flatMap(({ index, projectId, result, error }) => {
    if (result || error.code === 'project_inaccessible' || error.code === 'forbidden') return [];
    const child = latest.find(row => row.id === projectId && row.status !== 'ARCHIVED');
    return child ? [{ ...plan.items[index], revision: child.revision }] : [];
  });
}
