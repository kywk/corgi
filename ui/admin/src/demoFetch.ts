import type { Session } from './api';
import type { DemoIdentity } from './deployment';

const SESSION_KEY = 'corgi.demo.role';

export const DEMO_IDENTITIES: readonly DemoIdentity[] = [
  { id: 'alice.super', label: 'Super Admin (superadmin)', role: 'superadmin' },
  { id: 'bob.wsadmin', label: 'Workspace Admin (workspace admin)', role: 'workspace admin' },
  { id: 'carol.auditor', label: 'Auditor (Read-Only · audit)', role: 'audit' },
];

type DemoRole = DemoIdentity['role'];

function buildSession(role: DemoRole): Session {
  const actorMap: Record<DemoRole, string> = {
    superadmin: 'alice.super',
    'workspace admin': 'bob.wsadmin',
    audit: 'carol.auditor',
    member: 'dave.member',
  };
  return {
    actor: { kind: 'human', id: actorMap[role] ?? 'alice.super' },
    assignments: [{ workspaceId: 'ws_ops', role }],
  };
}

function getActiveRole(): DemoRole | null {
  try {
    const saved = sessionStorage.getItem(SESSION_KEY);
    if (saved === 'superadmin' || saved === 'workspace admin' || saved === 'audit' || saved === 'member') {
      return saved;
    }
  } catch {
    // ignore storage errors
  }
  return null;
}

function setActiveRole(role: DemoRole | null) {
  try {
    if (role) sessionStorage.setItem(SESSION_KEY, role);
    else sessionStorage.removeItem(SESSION_KEY);
  } catch {
    // ignore storage errors
  }
}

const now = Date.now();
const iso = (offsetMs: number) => new Date(now + offsetMs).toISOString();

const workspaces = [
  { id: 'ws_ops', name: '平台營運部', status: 'active', createdAt: '2026-08-12T08:00:00Z' },
  { id: 'ws_rd', name: '產品研發部', status: 'active', createdAt: '2026-09-04T09:30:00Z' },
];

const projectsByWs: Record<string, Array<Record<string, unknown>>> = {
  ws_ops: [
    { workspaceId: 'ws_ops', id: 'prj_alpha', name: '文件分析', slug: 'alpha', status: 'active', createdAt: '2026-08-15T10:00:00Z' },
    { workspaceId: 'ws_ops', id: 'prj_qa', name: '品質檢查', slug: 'qa-suite', status: 'active', createdAt: '2026-09-18T11:20:00Z' },
  ],
  ws_rd: [
    { workspaceId: 'ws_rd', id: 'prj_docops', name: '技術文件助理', slug: 'doc-ops', status: 'active', createdAt: '2026-10-01T07:45:00Z' },
  ],
};

const upstreamAgents = [
  {
    id: 'agt_orch',
    name: '文件摘要工頭',
    alias: 'doc-orchestrator',
    status: 'online',
    connectionMode: 'outbound',
    role: 'manager',
    availableSlots: 6,
    totalSlots: 8,
    modelProfile: 'enterprise-llm-standard',
    lastSeenAt: iso(-18_000),
    published: true,
    publicationRevision: 4,
    publishableRevision: 4,
    revision: 4,
  },
  {
    id: 'agt_clause',
    name: '合約條款分析員',
    alias: 'clause-reader',
    status: 'online',
    connectionMode: 'outbound',
    role: 'worker',
    availableSlots: 4,
    totalSlots: 6,
    modelProfile: 'enterprise-llm-longctx',
    lastSeenAt: iso(-12_000),
    published: true,
    publicationRevision: 2,
    publishableRevision: 2,
    revision: 2,
  },
  {
    id: 'agt_compliance',
    name: '合規查核服務',
    alias: 'compliance-direct',
    status: 'online',
    connectionMode: 'direct',
    role: 'worker',
    availableSlots: 4,
    totalSlots: 4,
    modelProfile: 'internal-policy-checker',
    lastSeenAt: iso(-45_000),
    published: true,
    publicationRevision: 3,
    publishableRevision: 3,
    revision: 3,
  },
  {
    id: 'agt_sum',
    name: '新版摘要測試',
    alias: 'doc-summarizer',
    status: 'offline',
    connectionMode: 'outbound',
    role: 'worker',
    availableSlots: 0,
    totalSlots: 4,
    modelProfile: 'enterprise-llm-fast',
    lastSeenAt: iso(-900_000),
    published: false,
    publishableRevision: 3,
    revision: 3,
  },
];

const agentGroups = [
  {
    id: 'grp_review',
    name: '文件覆核團隊',
    alias: 'review-crew',
    agentIds: ['agt_clause', 'agt_compliance'],
    revision: 2,
    published: true,
    publicationRevision: 2,
  },
];

const agentResources = [
  {
    resourceId: 'res_pdf',
    name: 'pdf-extract',
    kind: 'skill',
    slug: 'pdf-extract',
    latestRevision: 2,
    status: 'published',
    createdAt: '2026-10-12T04:00:00Z',
  },
  {
    resourceId: 'res_harness',
    name: 'strict-json-harness',
    kind: 'harness',
    slug: 'strict-json-harness',
    latestRevision: 1,
    status: 'published',
    createdAt: '2026-10-20T06:30:00Z',
  },
];

const releaseReviews = [
  {
    reviewId: 'rev_01',
    request: { targetType: 'upstreamAgent', targetId: 'agt_sum', action: 'publish', revision: 3 },
    requestedBy: 'engineer.lin',
    requestedAt: iso(-1_680_000),
    status: 'pending',
  },
  {
    reviewId: 'rev_02',
    request: { targetType: 'group', targetId: 'grp_review', action: 'enable', revision: 2 },
    requestedBy: 'lead.chen',
    requestedAt: iso(-7_200_000),
    status: 'pending',
  },
];

const workspaceKeys = [
  {
    lineageId: 'key_01',
    name: 'portal-prod-key-2026',
    maskedKey: 'cgk_live_••••9f2a',
    environment: 'production',
    status: 'active',
    expiresAt: iso(12 * 86_400_000),
    lastUsedAt: iso(-300_000),
    owner: '平台服務群',
  },
  {
    lineageId: 'key_02',
    name: 'qa-smoke-runner',
    maskedKey: 'cgk_test_••••3c18',
    environment: 'staging',
    status: 'active',
    expiresAt: iso(90 * 86_400_000),
    lastUsedAt: iso(-1_200_000),
    owner: '品保自動化組',
  },
];

const accessClients = [
  {
    name: '企業入口服務',
    accessClient: 'portal-app',
    enabled: true,
    grants: [{ projectId: 'prj_alpha', enabled: true, createSubproject: true, targets: ['doc-orchestrator'], actions: ['discover', 'invoke'] }],
  },
];

const subprojects = [
  {
    id: 'sub_01',
    name: '法務合約審查批次',
    externalProjectId: 'legal-batch-2026',
    status: 'active',
    accessClient: 'portal-app',
    lastUsedAt: iso(-600_000),
  },
];

const members = [
  { userId: 'alice.super', login: 'alice.super@example.com', enabled: true, role: 'superadmin', projects: [] },
  { userId: 'bob.wsadmin', login: 'bob.wsadmin@example.com', enabled: true, role: 'workspace admin', projects: [] },
  { userId: 'carol.auditor', login: 'carol.auditor@example.com', enabled: true, role: 'audit', projects: [] },
];

const adminUsers = [
  { id: 'alice.super', login: 'alice.super@example.com', directorySubject: 'cn=alice,ou=Platform,dc=example,dc=com', enabled: true, createdAt: '2026-08-01T00:00:00Z' },
  { id: 'bob.wsadmin', login: 'bob.wsadmin@example.com', directorySubject: 'cn=bob,ou=Ops,dc=example,dc=com', enabled: true, createdAt: '2026-08-10T00:00:00Z' },
  { id: 'carol.auditor', login: 'carol.auditor@example.com', directorySubject: 'cn=carol,ou=Audit,dc=example,dc=com', enabled: true, createdAt: '2026-08-15T00:00:00Z' },
];

const auditEvents = [
  { id: 'aud_01', action: 'approveReleaseReview', subject: 'doc-orchestrator', actor: { kind: 'human', id: 'bob.wsadmin' }, outcome: 'allowed', at: iso(-3_600_000) },
  { id: 'aud_02', action: 'issueWorkspaceKey', subject: 'portal-prod-key-2026', actor: { kind: 'human', id: 'alice.super' }, outcome: 'allowed', at: iso(-86_400_000) },
];

const eventSubscriptions = [
  { id: 'sub_evt_01', url: 'https://events.example.com/hooks/corgi', eventTypes: ['task.completed', 'release.approved'], workspaceId: 'ws_ops', projectId: 'prj_alpha', enabled: true },
];

function makeSummary(start: string, end: string, count: number) {
  return {
    window: { start, end },
    externalCalls: count,
    delegations: Math.round(count * 0.13),
    attempts: count + 18,
    completed: count,
    completedPerHour: Number((count / 24).toFixed(1)),
    service: {
      success: { numerator: count - 9, denominator: count, value: (count - 9) / count },
      failure: { numerator: 9, denominator: count, value: 9 / count },
      coverage: { numerator: count, denominator: count, value: 1 },
      outcomes: { success: count - 9, failure: 6, execution_timeout: 3 },
    },
    target: {
      success: { numerator: count - 9, denominator: count, value: (count - 9) / count },
      failure: { numerator: 9, denominator: count, value: 9 / count },
      coverage: { numerator: count, denominator: count, value: 1 },
      outcomes: { success: count - 9, failure: 6, execution_timeout: 3 },
    },
    agent: {
      success: { numerator: count + 5, denominator: count + 18, value: (count + 5) / (count + 18) },
      failure: { numerator: 13, denominator: count + 18, value: 13 / (count + 18) },
      coverage: { numerator: count + 18, denominator: count + 18, value: 1 },
      outcomes: { success: count + 5, failure: 10, execution_timeout: 3 },
    },
    retryRate: { numerator: 12, denominator: count, value: 12 / count },
    reassignmentRate: { numerator: 6, denominator: count, value: 6 / count },
    firstSuccessRate: { numerator: count - 15, denominator: count, value: (count - 15) / count },
    response: { coverage: { numerator: count, denominator: count, value: 1 }, totalMs: count * 1820, averageMs: 1820, p50Ms: 1410, p95Ms: 4820, p99Ms: 6950 },
    queue: { coverage: { numerator: count, denominator: count, value: 1 }, totalMs: count * 42, averageMs: 42, p50Ms: 18, p95Ms: 125, p99Ms: 240 },
    attemptDuration: { coverage: { numerator: count + 18, denominator: count + 18, value: 1 }, totalMs: count * 1760, averageMs: 1760, p50Ms: 1380, p95Ms: 4650, p99Ms: 6700 },
    failureReasons: { upstream_timeout: 3, upstream_error: 6 },
    consecutiveFailures: 0,
    capacity: {
      slotSeconds: 86400 * 18,
      occupiedSlotSeconds: 86400 * 6.4,
      busyRate: 0.355,
      peakConcurrency: 12,
      averageIdleSeconds: 18,
      saturatedSeconds: 120,
      saturationPeriods: 1,
      longestHighLoadSeconds: 90,
    },
    completeSince: { service: '2026-10-01T00:00:00Z' },
    updatedAt: iso(-5_000),
  };
}

function monitoringPayload(subpath: string) {
  const [endpoint, queryString = ''] = subpath.split('?');
  const params = new URLSearchParams(queryString);
  const ws = params.get('workspaceId') || 'ws_ops';
  const prj = params.get('projectId') || 'prj_alpha';
  const start = params.get('from') || iso(-86_400_000);
  const end = params.get('before') || iso(0);
  const prevStart = params.get('previousFrom') || iso(-2 * 86_400_000);
  const prevEnd = params.get('previousBefore') || iso(-86_400_000);
  const meta = {
    scope: { workspaceId: ws, projectId: prj },
    timezone: 'Asia/Taipei',
    window: { start, end },
    unit: params.get('unit') || 'task',
    timeBasis: params.get('timeBasis') || 'completedAt',
    updatedAt: iso(-5_000),
    completeSince: { service: '2026-10-01T00:00:00Z' },
  };
  const current = makeSummary(start, end, 1428);
  const previous = makeSummary(prevStart, prevEnd, 1310);

  if (endpoint === 'live') {
    return {
      meta,
      live: {
        at: iso(-2_000),
        agents: [
          { agent: { workspaceId: ws, sourceProjectId: prj, agentId: 'agt_orch' }, connected: true, dispatchable: true, slots: 8, occupied: 2, utilization: 0.25 },
          { agent: { workspaceId: ws, sourceProjectId: prj, agentId: 'agt_clause' }, connected: true, dispatchable: true, slots: 6, occupied: 2, utilization: 0.333 },
          { agent: { workspaceId: ws, sourceProjectId: prj, agentId: 'agt_compliance' }, connected: true, dispatchable: true, slots: 4, occupied: 1, utilization: 0.25 },
        ],
        queued: 0,
        longestWaitSeconds: 0,
        timeoutRisk: [],
        dispatched: [],
        running: [
          {
            workspaceId: ws,
            projectId: prj,
            taskId: 'tsk_01j9x4p1',
            attemptId: 'att_01',
            agent: { workspaceId: ws, sourceProjectId: prj, agentId: 'agt_compliance' },
            versions: { agent: 'v3', skill: 'v2', harness: 'v1' },
            dispatchedAt: iso(-2_200),
            startedAt: iso(-2_000),
            endedAt: '',
            outcome: 'working',
            first: true,
            retry: false,
            reassigned: false,
          },
        ],
        activeTasks: [
          {
            workspaceId: ws,
            projectId: prj,
            taskId: 'tsk_01j9x4p1',
            sourceProjectId: prj,
            target: 'compliance-direct',
            revision: '3',
            acceptedAt: iso(-2_400),
            completedAt: '',
            outcome: 'working',
            queueMs: 12,
            queuedAt: '',
            deadline: iso(118_000),
          },
        ],
        recent: [makeSummary(iso(-900_000), iso(0), 64)],
      },
    };
  }
  if (endpoint === 'summary') {
    return {
      meta,
      current,
      previous,
      rows: [
        {
          key: 'agt_orch',
          name: '文件摘要工頭',
          workspaceId: ws,
          projectId: prj,
          sourceProjectId: prj,
          agentId: 'agt_orch',
          current: makeSummary(start, end, 820),
          previous: makeSummary(prevStart, prevEnd, 760),
        },
        {
          key: 'agt_clause',
          name: '合約條款分析員',
          workspaceId: ws,
          projectId: prj,
          sourceProjectId: prj,
          agentId: 'agt_clause',
          current: makeSummary(start, end, 608),
          previous: makeSummary(prevStart, prevEnd, 550),
        },
      ],
      breakdowns: [],
    };
  }
  if (endpoint === 'series') {
    return {
      meta,
      rows: [
        { key: prj, name: '文件分析', projectId: prj, current: makeSummary(iso(-21_600_000), iso(-14_400_000), 320), previous: makeSummary(iso(-108_000_000), iso(-100_800_000), 290) },
        { key: prj, name: '文件分析', projectId: prj, current: makeSummary(iso(-14_400_000), iso(-7_200_000), 540), previous: makeSummary(iso(-100_800_000), iso(-93_600_000), 495) },
        { key: prj, name: '文件分析', projectId: prj, current: makeSummary(iso(-7_200_000), iso(0), 568), previous: makeSummary(iso(-93_600_000), iso(-86_400_000), 525) },
      ],
      daily: Array.from({ length: 24 }, (_, hour) => ({ hour, completed: 40 + (hour % 6) * 12, hours: 1, busyRate: 0.25 + (hour % 5) * 0.1 })),
      weekly: [],
    };
  }
  if (endpoint === 'tasks') {
    return {
      meta,
      items: [
        {
          task: {
            workspaceId: ws,
            projectId: prj,
            taskId: 'tsk_01j9x4k2',
            sourceProjectId: prj,
            target: 'doc-orchestrator',
            revision: '4',
            acceptedAt: iso(-300_000),
            completedAt: iso(-294_860),
            outcome: 'success',
            queueMs: 18,
            queuedAt: '',
            deadline: iso(-180_000),
          },
          attempts: [
            {
              workspaceId: ws,
              projectId: prj,
              taskId: 'tsk_01j9x4k2',
              attemptId: 'att_99',
              agent: { workspaceId: ws, sourceProjectId: prj, agentId: 'agt_orch' },
              versions: { agent: 'v4', skill: 'v2', harness: 'v1' },
              dispatchedAt: iso(-299_980),
              startedAt: iso(-299_800),
              endedAt: iso(-294_860),
              outcome: 'success',
              first: true,
              retry: false,
              reassigned: false,
            },
          ],
        },
      ],
    };
  }
  if (endpoint.startsWith('tasks/')) {
    const taskId = decodeURIComponent(endpoint.slice('tasks/'.length));
    return {
      meta,
      task: {
        workspaceId: ws,
        projectId: prj,
        taskId,
        sourceProjectId: prj,
        target: 'doc-orchestrator',
        revision: '4',
        acceptedAt: iso(-300_000),
        completedAt: iso(-294_860),
        outcome: 'success',
        queueMs: 18,
        queuedAt: '',
        deadline: iso(-180_000),
      },
      attempts: [
        {
          workspaceId: ws,
          projectId: prj,
          taskId,
          attemptId: 'att_99',
          agent: { workspaceId: ws, sourceProjectId: prj, agentId: 'agt_orch' },
          versions: { agent: 'v4', skill: 'v2', harness: 'v1' },
          dispatchedAt: iso(-299_980),
          startedAt: iso(-299_800),
          endedAt: iso(-294_860),
          outcome: 'success',
          first: true,
          retry: false,
          reassigned: false,
        },
      ],
      children: [],
      timeline: [
        { at: iso(-300_000), kind: 'accepted' },
        { at: iso(-299_980), kind: 'dispatched', attemptId: 'att_99' },
        { at: iso(-299_800), kind: 'started', attemptId: 'att_99' },
        { at: iso(-294_860), kind: 'ended', attemptId: 'att_99' },
        { at: iso(-294_860), kind: 'completed' },
      ],
    };
  }
  if (endpoint === 'insights') {
    return { meta, items: [] };
  }
  if (endpoint === 'exports') {
    return { fileName: 'corgi-demo-export.csv', csv: 'taskId,outcome\ntsk_01j9x4k2,success\n' };
  }
  return { meta };
}

function jsonResponse(data: unknown, status = 200, headers: Record<string, string> = {}) {
  return new Response(status === 204 ? null : JSON.stringify(data), {
    status,
    headers: {
      ...(status === 204 ? {} : { 'Content-Type': 'application/json' }),
      ...headers,
    },
  });
}

function problem(status: number, title: string, detail: string) {
  return jsonResponse({ status, title, detail }, status);
}

function readBody(init?: RequestInit): Record<string, unknown> {
  if (!init?.body || typeof init.body !== 'string') return {};
  try {
    return JSON.parse(init.body) as Record<string, unknown>;
  } catch {
    return {};
  }
}

export function installDemoFetch() {
  const originalFetch = window.fetch.bind(window);
  window.fetch = async (input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
    const rawUrl = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url;
    const url = new URL(rawUrl, window.location.href);
    const method = (init?.method ?? (input instanceof Request ? input.method : 'GET')).toUpperCase();
    const pathname = url.pathname;

    if (pathname.endsWith('/config.json')) {
      return jsonResponse({
        publicUrl: 'https://gateway.example.com',
        tokenLogin: true,
        accountLogin: true,
        demoIdentities: DEMO_IDENTITIES,
      });
    }

    if (!pathname.startsWith('/v1/admin/')) {
      return originalFetch(input, init);
    }

    if (pathname === '/v1/admin/session' && method === 'GET') {
      const role = getActiveRole();
      if (!role) return problem(401, 'Unauthorized', '請選擇示範身分登入。');
      return jsonResponse(buildSession(role), 200, { 'X-CSRF-Token': 'demo-csrf' });
    }

    if ((pathname === '/v1/admin/session' || pathname === '/v1/admin/session/ldap') && method === 'POST') {
      const body = readBody(init);
      const requested = String(body.demoRole || 'superadmin') as DemoRole;
      const valid = DEMO_IDENTITIES.some((i) => i.role === requested) ? requested : 'superadmin';
      setActiveRole(valid);
      return jsonResponse(buildSession(valid), 200, { 'X-CSRF-Token': 'demo-csrf' });
    }

    if (pathname === '/v1/admin/session' && method === 'DELETE') {
      setActiveRole(null);
      return jsonResponse(null, 204);
    }

    const activeRole = getActiveRole();
    if (!activeRole) {
      return problem(401, 'Unauthorized', '示範階段已結束，請重新登入。');
    }

    if (method !== 'GET' && activeRole === 'audit') {
      return problem(403, 'Forbidden', '稽核角色僅具唯讀權限，無法異動資料。');
    }

    if (pathname === '/v1/admin/workspaces' && method === 'GET') {
      return jsonResponse({ workspaces });
    }

    const projectsMatch = pathname.match(/^\/v1\/admin\/workspaces\/([^/]+)\/projects$/);
    if (projectsMatch && method === 'GET') {
      const wsId = decodeURIComponent(projectsMatch[1]);
      return jsonResponse({ projects: projectsByWs[wsId] ?? projectsByWs.ws_ops });
    }

    if (/^\/v1\/admin\/workspaces\/[^/]+\/projects\/[^/]+\/subprojects$/.test(pathname) && method === 'GET') {
      return jsonResponse({ subprojects });
    }
    if (/^\/v1\/admin\/workspaces\/[^/]+\/projects\/[^/]+\/subproject-access$/.test(pathname) && method === 'GET') {
      return jsonResponse({ grants: [] });
    }
    if (/^\/v1\/admin\/workspaces\/[^/]+\/access-clients$/.test(pathname) && method === 'GET') {
      return jsonResponse({ items: accessClients });
    }
    if (/^\/v1\/admin\/workspaces\/[^/]+\/api-keys$/.test(pathname) && method === 'GET') {
      return jsonResponse({ items: workspaceKeys });
    }

    if (/^\/v1\/admin\/workspaces\/[^/]+\/projects\/[^/]+\/upstream-agents$/.test(pathname) && method === 'GET') {
      return jsonResponse({ items: upstreamAgents });
    }
    const agentDetailMatch = pathname.match(/^\/v1\/admin\/workspaces\/[^/]+\/projects\/[^/]+\/upstream-agents\/([^/]+)$/);
    if (agentDetailMatch && method === 'GET') {
      const found = upstreamAgents.find((a) => a.id === decodeURIComponent(agentDetailMatch[1])) ?? upstreamAgents[0];
      return jsonResponse({
        ...found,
        authType: 'bearer',
        endpointUrl: 'https://agent.example.com/a2a',
        mounts: [],
        cardCheck: { status: 'matched', checkedAt: iso(-60_000) },
      });
    }
    if (/^\/v1\/admin\/workspaces\/[^/]+\/projects\/[^/]+\/upstream-agents\/[^/]+\/credentials$/.test(pathname)) {
      return jsonResponse({ items: [] });
    }

    if (/^\/v1\/admin\/workspaces\/[^/]+\/projects\/[^/]+\/groups$/.test(pathname) && method === 'GET') {
      return jsonResponse({ items: agentGroups });
    }
    if (/^\/v1\/admin\/workspaces\/[^/]+\/projects\/[^/]+\/agent-resources$/.test(pathname) && method === 'GET') {
      return jsonResponse({ resources: agentResources });
    }
    if (/^\/v1\/admin\/workspaces\/[^/]+\/projects\/[^/]+\/agent-resources\/[^/]+\/usage$/.test(pathname)) {
      return jsonResponse({ items: [{ agentName: '文件摘要工頭', revision: 2, serving: true, current: true }] });
    }
    if (/^\/v1\/admin\/workspaces\/[^/]+\/projects\/[^/]+\/agent-resources\/[^/]+\/versions$/.test(pathname)) {
      return jsonResponse({
        versions: [
          { revision: 2, status: 'published', publishedBy: { kind: 'human', id: 'bob.wsadmin' }, publishedAt: '2026-11-02T09:00:00Z' },
        ],
      });
    }

    if (/^\/v1\/admin\/workspaces\/[^/]+\/projects\/[^/]+\/reviews$/.test(pathname) && method === 'GET') {
      return jsonResponse({ items: releaseReviews });
    }
    const reviewActionMatch = pathname.match(/^\/v1\/admin\/workspaces\/[^/]+\/projects\/[^/]+\/reviews\/([^/]+)\/(approve|reject)$/);
    if (reviewActionMatch && method === 'POST') {
      const reviewId = decodeURIComponent(reviewActionMatch[1]);
      const nextStatus = reviewActionMatch[2] === 'approve' ? 'approved' : 'rejected';
      const target = releaseReviews.find((r) => r.reviewId === reviewId);
      if (target) target.status = nextStatus;
      return jsonResponse(target ?? { reviewId, status: nextStatus });
    }

    if (pathname === '/v1/admin/costs' && method === 'GET') {
      return jsonResponse({
        entries: [{ taskId: 'tsk_01j9x4k2', at: iso(-300_000), agentId: 'agt_orch', estimatedCostMicros: 42000, currency: 'USD' }],
        totals: [{ currency: 'USD', estimatedCostMicros: 42000 }],
        budgets: [{ projectId: 'prj_alpha', period: 'monthly', currency: 'USD', limitMicros: 500000000, estimatedCostMicros: 128500000, heldMicros: 0, status: 'active' }],
      });
    }
    if (/^\/v1\/admin\/workspaces\/[^/]+\/task-budgets$/.test(pathname) && method === 'GET') {
      return jsonResponse({ workspaceId: 'ws_ops', period: 'monthly', currency: 'USD', limitMicros: 1000000000, estimatedCostMicros: 210000000 });
    }
    if (pathname === '/v1/admin/event-subscriptions' && method === 'GET') {
      return jsonResponse({ items: eventSubscriptions });
    }
    if (/^\/v1\/admin\/event-subscriptions\/[^/]+\/deliveries$/.test(pathname) && method === 'GET') {
      return jsonResponse({ deliveries: [] });
    }

    if (/^\/v1\/admin\/workspaces\/[^/]+\/members$/.test(pathname) && method === 'GET') {
      if (activeRole === 'audit' || activeRole === 'member') {
        return problem(403, 'Forbidden', '此角色無法存取工作區成員管理。');
      }
      return jsonResponse({ members });
    }
    if (pathname === '/v1/admin/users' && method === 'GET') {
      if (activeRole !== 'superadmin') {
        return problem(403, 'Forbidden', '僅平台超級管理員可管理帳號。');
      }
      return jsonResponse({ users: adminUsers });
    }
    if (pathname === '/v1/admin/audit' && method === 'GET') {
      return jsonResponse({ events: auditEvents });
    }

    if (pathname.startsWith('/v1/admin/monitoring/')) {
      return jsonResponse(monitoringPayload(pathname.slice('/v1/admin/monitoring/'.length) + url.search));
    }

    return jsonResponse({ ok: true });
  };
}

installDemoFetch();
