import demo from '../../locales/zh-TW/demo.json';
import type { Operation, Session } from '../api';
import type { DemoIdentity } from '../deployment';
import type { operations } from '../generated/api-types';
import { routes } from '../generated/admin-routes';
import * as data from './data';
import { monitoring } from './monitoring';

export type DemoRole = DemoIdentity['role'];
export interface DemoRequest {
  role: DemoRole;
  path: Record<string, string>;
  query: URLSearchParams;
}

type Json<T> = T extends { content: { 'application/json': infer V } } ? V : never;
type Reply<K extends Operation> = Json<operations[K]['responses'][Extract<keyof operations[K]['responses'], 200 | 201>]>;
type ReadOperation = { [K in Operation]: (typeof routes)[K]['method'] extends 'GET' ? K : never }[Operation];

type Monitoring = Extract<Operation, `${string}Monitoring${string}`>;
type Handler<T> = (request: DemoRequest) => T;
/** 每個讀取操作都要有回應，新增 API 時漏寫會編譯失敗。監控報表另由 monitoring.ts 對照畫面型別。 */
type Reads = { [K in Exclude<ReadOperation, 'getAdminSession' | Monitoring>]: Handler<Reply<K>> };

type Reason = keyof typeof demo;
/** 與 Gateway 相同，附上原文與代碼。 */
export class DemoProblem extends Error {
  readonly code: string;
  constructor(readonly status: number, readonly title: string, reason: Reason) {
    super(demo[reason]);
    this.code = `demo.${reason}`;
  }
}

const actors: Record<DemoRole, string> = {
  superadmin: 'alice.super',
  'workspace admin': 'bob.wsadmin',
  audit: 'carol.auditor',
  member: 'dave.member',
};
export const sessionFor = (role: DemoRole): Session => ({
  actor: { kind: 'human', id: actors[role] },
  assignments: [{ workspaceId: 'ws_ops', role }],
});

function allow(role: DemoRole, roles: DemoRole[], reason: Reason) {
  if (!roles.includes(role)) throw new DemoProblem(403, 'Forbidden', reason);
}

const reads: Reads = {
  listWorkspaces: () => ({ workspaces: data.workspaces }),
  listProjects: ({ path }) => ({ projects: data.projects.filter((item) => item.workspaceId === path.workspaceId) }),
  listAdminSubprojects: () => data.subprojects,
  listSubprojectAccess: () => ({ grants: [] }),
  listAccessClients: () => ({ items: data.accessClients, revision: 1 }),
  listWorkspaceKeys: () => ({ items: data.workspaceKeys, revision: 1 }),
  listUpstreamAgents: () => ({ items: data.upstreamAgents }),
  getUpstreamAgent: ({ path }) => data.agentDetail(path.agentId),
  listUpstreamAgentCredentials: () => ({ items: data.agentCredentials }),
  listAgentGroups: () => ({ items: data.agentGroups }),
  listProjectAgentResources: () => ({ resources: data.agentResources }),
  getProjectAgentResourceDraft: ({ path }) => data.resourceDraft(path.resourceId),
  getProjectAgentResourceUsage: () => ({ items: data.resourceUsage }),
  listProjectAgentResourceVersions: ({ path }) => data.resourceVersions(path.resourceId),
  getProjectAgentResourceVersion: ({ path }) => data.resourceVersion(path.resourceId, Number(path.revision)),
  listReleaseReviews: () => ({ items: data.releaseReviews }),
  listCosts: () => data.costs,
  getTaskBudget: () => data.taskBudget,
  listEventSubscriptions: () => ({ items: data.eventSubscriptions }),
  listConsumerEventDeliveries: () => ({ deliveries: data.deliveries }),
  listAuditEvents: () => ({ events: data.auditEvents }),
  listWorkspaceMembers: ({ role }) => {
    allow(role, ['superadmin', 'workspace admin'], 'members_forbidden');
    return { members: data.members };
  },
  listAdminUsers: ({ role }) => {
    allow(role, ['superadmin'], 'accounts_forbidden');
    return { users: data.adminUsers };
  },
};

const reports: Record<Monitoring, Handler<unknown>> = {
  getMonitoringLive: ({ query }) => monitoring.live(query),
  getMonitoringSummary: ({ query }) => monitoring.summary(query),
  getMonitoringSeries: ({ query }) => monitoring.series(query),
  listMonitoringTasks: ({ query }) => monitoring.tasks(query),
  getMonitoringTask: ({ query, path }) => monitoring.detail(query, path.taskId),
  listMonitoringInsights: ({ query }) => monitoring.insights(query),
  exportMonitoring: () => monitoring.exports(),
};

function decide({ path, role }: DemoRequest, status: 'approved' | 'rejected') {
  const review = data.releaseReviews.find((item) => item.reviewId === path.reviewId);
  if (!review) throw new DemoProblem(404, 'Not Found', 'review_not_found');
  return Object.assign(review, { status, reviewedBy: actors[role], reviewedAt: new Date().toISOString() });
}
const writes: Partial<Record<Operation, Handler<unknown>>> = {
  approveReleaseReview: (request) => decide(request, 'approved'),
  rejectReleaseReview: (request) => decide(request, 'rejected'),
};

const handlers: Partial<Record<Operation, Handler<unknown>>> = { ...reads, ...reports, ...writes };
const table = (Object.entries(routes) as [Operation, (typeof routes)[Operation]][]).map(([id, { path, method }]) => ({
  id,
  method,
  pattern: new RegExp('^' + path.replace(/\{(\w+)\}/g, '(?<$1>[^/]+)') + '$'),
}));

/** 只有覆核會改變示範資料，其餘寫入接受後不保存。 */
export function answer(method: string, url: URL, role: DemoRole): unknown {
  for (const route of table) {
    const match = route.method === method && route.pattern.exec(url.pathname);
    if (!match) continue;
    const path = Object.fromEntries(Object.entries(match.groups ?? {}).map(([name, value]) => [name, decodeURIComponent(value)]));
    return handlers[route.id]?.({ role, path, query: url.searchParams }) ?? { ok: true };
  }
  throw new DemoProblem(404, 'Not Found', 'unsupported');
}
