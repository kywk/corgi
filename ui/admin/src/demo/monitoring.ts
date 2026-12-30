import type { Meta, Responses, Summary } from '../monitoring/types';
import { iso } from './clock';

type Report = { [K in keyof Responses]: Responses[K] & { meta: Meta } };

function makeSummary(start: string, end: string, count: number): Summary {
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

interface Context {
  meta: Meta;
  ws: string;
  prj: string;
  previous: { start: string; end: string };
}

function context(params: URLSearchParams): Context {
  const ws = params.get('workspaceId') || 'ws_ops';
  const prj = params.get('projectId') || 'prj_alpha';
  const attempt = params.get('unit') === 'attempt';
  return {
    ws,
    prj,
    previous: {
      start: params.get('previousFrom') || iso(-2 * 86_400_000),
      end: params.get('previousBefore') || iso(-86_400_000),
    },
    meta: {
      scope: { workspaceId: ws, projectId: prj },
      timezone: 'Asia/Taipei',
      window: { start: params.get('from') || iso(-86_400_000), end: params.get('before') || iso(0) },
      unit: attempt ? 'attempt' : 'task',
      timeBasis: params.get('timeBasis') || (attempt ? 'dispatchedAt' : 'acceptedAt'),
      updatedAt: iso(-5_000),
      completeSince: { service: '2026-10-01T00:00:00Z' },
    },
  };
}

function liveReport({ meta, ws, prj }: Context): Report['live'] {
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

function summaryReport({ meta, ws, prj, previous }: Context): Report['summary'] {
  const { start, end } = meta.window;
  return {
    meta,
    current: makeSummary(start, end, 1428),
    previous: makeSummary(previous.start, previous.end, 1310),
    rows: [
      {
        key: 'agt_orch',
        name: '文件摘要工頭',
        workspaceId: ws,
        projectId: prj,
        sourceProjectId: prj,
        agentId: 'agt_orch',
        current: makeSummary(start, end, 820),
        previous: makeSummary(previous.start, previous.end, 760),
      },
      {
        key: 'agt_clause',
        name: '合約條款分析員',
        workspaceId: ws,
        projectId: prj,
        sourceProjectId: prj,
        agentId: 'agt_clause',
        current: makeSummary(start, end, 608),
        previous: makeSummary(previous.start, previous.end, 550),
      },
    ],
    breakdowns: [],
  };
}

function seriesReport({ meta, prj }: Context): Report['series'] {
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

function tasksReport({ meta, ws, prj }: Context): Report['tasks'] {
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

function detailReport({ meta, ws, prj }: Context, taskId: string): Report['detail'] {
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

export const monitoring = {
  live: (params: URLSearchParams) => liveReport(context(params)),
  summary: (params: URLSearchParams) => summaryReport(context(params)),
  series: (params: URLSearchParams) => seriesReport(context(params)),
  tasks: (params: URLSearchParams) => tasksReport(context(params)),
  detail: (params: URLSearchParams, taskId: string) => detailReport(context(params), taskId),
  insights: (params: URLSearchParams): Report['insights'] => ({ meta: context(params).meta, items: [] }),
  exports: (): Responses['exports'] => ({
    fileName: 'corgi-demo-export.csv',
    csv: 'taskId,outcome\ntsk_01j9x4k2,success\n',
  }),
};
