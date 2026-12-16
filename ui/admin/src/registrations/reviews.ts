import type { AdminRequest, AdminScope } from '../api';

export const kinds = { agent: 'Agent 需求', skill: 'Skill', harness: 'Harness', namespace: 'Namespace', retirement: '退役' };
export const states = {
  submitted: '已提交', pending_review: '待審核', reviewing: '審核中', testing: '試跑中',
  changes_requested: '需修改', rejected: '已拒絕', approved: '已核准', enabled: '已啟用',
  disabled: '已停用', retired: '已退役', revoked: '已撤銷',
};
export const views = { pending: '待處理', enabled: '已啟用', history: '歷程' };
type Reference = string | { name: string; version?: string; revision?: number };
type Action = 'admin' | 'consumer' | 'none';
type Pin = { bindingId: string; bindingRevision: number };
export type Item = Partial<Pin> & {
  itemId: string; kind: keyof typeof kinds; name: string; revision: number; status: keyof typeof states;
  runtime?: {
    enabled: boolean; online: 'online' | 'offline' | 'unknown'; available: boolean; ready: boolean;
    observedAt: string; reason?: string; lastSubmittedAt?: string; instanceCount?: number;
  };
  actionRequired?: Action; assignee?: string; suggestion?: string; dependencies?: string[];
  isDefault?: boolean; defaultBinding?: Pin; previousContent?: string; evidenceExpiresAt?: string;
  content?: string; contentHash?: string; diff?: string[]; evidenceId?: string;
  error?: { code: string; message: string; actionRequired: Action; reasons?: string[]; traceId: string;
    retryable: boolean; retryAfter?: number };
  requirement?: Partial<Pin> & {
    name: string; required?: boolean; preferredAgent?: string; requiredSkills?: Reference[];
    optionalSkills?: Reference[]; harnesses?: Reference[]; requiredTools?: string[];
    requiredCapabilities?: string[]; inputSchema?: unknown; outputSchema?: unknown;
  };
};
export type TrialResult = {
  itemId: string; itemRevision: number; candidateId: string; candidateRevision: number; policyRevision: number;
  passed: boolean; verifiedCases: number; missingSuites: number;
};
export type SavedTrial = {
  trialId: string; status: string; expiresAt?: string; evidenceId?: string;
  actorId: string; createdAt: string; results: TrialResult[];
};
export type DispatchPolicy = 'require-online' | 'allow-queue';
export type ReviewEvent = {
  dispatchPolicy?: DispatchPolicy;
  itemId: string; actorId: string; createdAt: string; action: string;
  target: 'item' | 'binding' | 'resource'; revision: number; evidenceId?: string;
};
export type Review = { history?: ReviewEvent[]; trials?: SavedTrial[]; registrationId: string; accessClient: string; submittedAt?: string; items: Item[] };
export type Queue = { registrations: Review[]; nextCursor?: string };
export type Filters = {
  view: keyof typeof views; kind: Item['kind'] | ''; status: Item['status'] | '';
  accessClient: string; wait: string; mine: boolean;
};
export const initial: Filters = { view: 'pending', kind: '', status: '', accessClient: '', wait: '', mine: false };
export type Scope = Required<AdminScope>;

export function reviewPath(scope: Scope, id?: string) {
  const base = '/workspaces/' + encodeURIComponent(scope.workspace_id) +
    '/projects/' + encodeURIComponent(scope.project_id) + '/registrations';
  return id ? base + '/' + encodeURIComponent(id) : base;
}

export function listReviews(request: AdminRequest, scope: Scope, filters: Filters, cursor: string, signal: AbortSignal) {
  const params = new URLSearchParams({ limit: '50' });
  const { kind, accessClient } = filters;
  const status = filters.status || (filters.view === 'enabled' ? 'enabled' : '');
  for (const [key, value] of Object.entries({ kind, status, accessClient, cursor })) {
    if (value) params.set(key, value);
  }
  return request<Queue>(reviewPath(scope) + '?' + params, { signal });
}

export function pending(item: Item) {
  return ['submitted', 'pending_review', 'reviewing', 'testing', 'changes_requested', 'approved'].includes(item.status);
}

export function needsMe(item: Item, actor: string) {
  return pending(item) && (item.actionRequired ?? item.error?.actionRequired) === 'admin' &&
    (!item.assignee || item.assignee === actor);
}

export function elapsed(review: Review, now: number) {
  return Math.max(0, now - Date.parse(review.submittedAt ?? ''));
}

export function matches(review: Review, filters: Filters, actor: string, now: number) {
  const age = elapsed(review, now);
  if (filters.wait === 'short' && !(age < 3600000)) return false;
  if (filters.wait === 'long' && !(age >= 3600000)) return false;
  if (filters.accessClient && filters.accessClient !== review.accessClient) return false;
  if (!review.items.length) return filters.view === 'history' && !filters.mine && !filters.status && !filters.kind;
  return review.items.some(item =>
    (!filters.kind || filters.kind === item.kind) && (!filters.status || filters.status === item.status) &&
    (!filters.mine || needsMe(item, actor)) &&
    (filters.view === 'pending' ? pending(item) : filters.view === 'enabled' ? item.status === 'enabled' : true));
}

export function reference(ref: Reference) {
  if (typeof ref === 'string') return ref;
  return ref.name + (ref.revision ? ' r' + ref.revision : ref.version ? ' ' + ref.version : '');
}

export function blockers(review: Review) {
  const items = new Map(review.items.map(item => [item.itemId, item]));
  const reasons = new Set<string>();
  for (const item of review.items) {
    if (item.error) reasons.add(item.name + ' · ' + item.error.message);
    for (const id of dependencies(item, review.items)) {
      const dep = items.get(id);
      if (!dep || !['approved', 'enabled'].includes(dep.status)) {
        reasons.add(dep ? dep.name + ' · ' + states[dep.status] : id + ' · 未提供相依明細');
      }
    }
  }
  return [...reasons];
}

// CR31 returns full names for resource edges. Resolve by kind when a Skill
// and Harness share a name. Platform references may be outside this request.
export function dependencies(item: Item, items: Item[]) {
  const edges = new Set<string>();
  for (const name of item.dependencies ?? []) {
    const direct = items.find(i => i.itemId === name);
    if (direct) { edges.add(direct.itemId); continue; }
    const refers = (refs?: Reference[]) => refs?.some(r => (typeof r === 'string' ? r : r.name) === name);
    const skill = refers(item.requirement?.requiredSkills);
    const harness = refers(item.requirement?.harnesses);
    const matches = items.filter(i => i.name === name &&
      ((i.kind === 'skill' && (skill || !harness)) || (i.kind === 'harness' && (harness || !skill))));
    if (!matches.length) edges.add(name);
    for (const match of matches) edges.add(match.itemId);
  }
  if (item.kind === 'skill' || item.kind === 'harness') {
    const ns = items.find(i => i.kind === 'namespace' && i.name === item.name.slice(0, item.name.lastIndexOf('.')));
    if (ns) edges.add(ns.itemId);
  }
  return [...edges];
}

export function selection(item: Item) {
  return { itemId: item.itemId, expectedRevision: item.revision };
}

export type Candidate = { itemId: string; candidateId: string; candidateRevision: number; missing: string[]; permissions: string[] };
export type Impact = { bindings: Pin[]; projects?: string[]; tasks?: string[]; clients?: string[]; targets?: string[] };
export type Preview = { policyRevision: number; candidates: Candidate[]; impact: Impact };

export function candidatePin(c: Candidate) {
  return { candidateId: c.candidateId, candidateRevision: c.candidateRevision };
}

export type TrialChoice = { item: Item; candidate: Candidate; policyRevision: number };

export function trialBody(choices: TrialChoice[]) {
  const version = choices[0]?.policyRevision;
  if (!Number.isSafeInteger(version) || version < 1 ||
    new Set(choices.map(c => c.item.itemId)).size !== choices.length ||
    choices.some(c => c.policyRevision !== version || c.item.itemId !== c.candidate.itemId ||
      c.candidate.missing.length || !['reviewing', 'testing', 'approved', 'disabled'].includes(c.item.status))) return;
  return {
    policyRevision: version,
    items: choices.map(c => ({ ...selection(c.item), ...candidatePin(c.candidate) })),
  };
}
