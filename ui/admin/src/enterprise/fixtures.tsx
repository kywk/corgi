import { useMemo, useState } from 'react';
import { Button, Field } from '@agent-gateway/ui';
import singleTrackScope from '../../../../contracts/fixtures/single-track/scope.json';
import workbenchRbac from '../../../../contracts/fixtures/project-workbench/rbac/workbench.json';
import versions from '../../../../contracts/fixtures/enterprise-e0/versions.json';
import observations from '../../../../contracts/fixtures/enterprise-e0/events.json';
import { AdminError, adminResources } from '../api';
import type { AdminConnection, AdminRequest, AdminScope, AdminSession, CompanyAgent, CompanyAgentSettings, GatewayTask, Workspace, WorkspaceAgentAssignment } from '../api';
import { isIdentifier } from '../components';
import { createRudyFixture } from './rudy-fixture';
import { WorkbenchConsole } from '../workbench-console';
import { anyWorkbenchAction, isSuperadmin, sessionKey, workbenchAction } from '../workbench-auth';
import type { WorkbenchAssignment, WorkbenchRole, WorkbenchWorkspace } from '../workbench-auth';
import type {
  AgentLifecycleFixture, AssignmentConfig, AuditSearch, DiagnosticEvent, EnterpriseResources, Governance, ReleaseConfig, ReleaseDraft,
  ReleaseInboxDraft, ReleasePreflight, ReleaseRevision, ReleaseTarget,
} from './model';
import { inFixtureTaskFilter, overviewObservedAt, overviewTasks, overviewWorkspaces, readOverviewCostFixture, readOverviewFixture } from './overview-fixture';

const actors = {
  'pw01-owner': 'Superadmin A（pw01-owner）',
  'actor-admin-b': 'Superadmin B（雙人覆核）',
  'pw01-admin': 'Workspace Admin（ws-notes）',
  'pw01-builder': 'Workspace Manager（ws-notes）',
  'pw01-finance': 'Business Manager（公司營運）',
  'pw01-provider': 'AI Manager（Provider）',
  'pw01-reviewer': 'Audit（ws-notes · 可匯出）',
} as const;
type FixtureActor = keyof typeof actors;

const fixtureSessionKey = 'corgi.single_track.fixture.actor';
const catalogId = versions.release_flow.target.agent_id;
const notesScope = { workspace_id: 'qa', project_id: 'notes-project' };

const allWorkspaces: WorkbenchWorkspace[] = [
  ...singleTrackScope.workspaces.map(ws => ({
    id: ws.id,
    project_ids: singleTrackScope.projects.filter(project => project.workspace_id === ws.id).map(project => project.id),
  })),
  { id: 'qa', project_ids: [...new Set(['notes-project', ...overviewWorkspaces.filter(w => w.workspace_id === 'qa').map(w => w.project_id)])] },
  { id: 'ops', project_ids: [...new Set(overviewWorkspaces.filter(w => w.workspace_id === 'ops').map(w => w.project_id))] },
];

const inactivePolicy = { capabilities: [], tools: [], resource_pools: [], model_ids: [], max_concurrency: 0, model_request_budget: 0 };
const projectDefaults = { policy: inactivePolicy, limits: inactivePolicy, background: '', model_requests_used: 0, model_requests_reserved: 0 };
const allProjects = [
  ...singleTrackScope.projects,
  ...overviewWorkspaces.map(w => ({
    ...projectDefaults, workspace_id: w.workspace_id,
    id: w.project_id,
    name: w.name === 'QA' ? `${w.project_id}（QA）` : `${w.project_id}（Ops）`,
    policy_version: 1,
    status: 'active' as const,
  })),
  { ...projectDefaults, workspace_id: 'qa', id: 'notes-project', name: '筆記 Project', policy_version: 4, status: 'active' as const },
];

const lifecycleFixtures: ReadonlyMap<string, AgentLifecycleFixture> = new Map([[catalogId, {
  owner: actors['pw01-owner'],
  purpose: '將內部會議筆記整理為決議、待辦與期限。',
  evaluation: {
    baselineRevision: 1,
    candidateRevision: 2,
    cases: [
      {
        id: 'action-items', title: '長篇會議筆記', expectation: '保留所有待辦、負責人與期限。',
        baseline: { passed: false, summary: '漏列一項待辦的期限。' },
        candidate: { passed: true, summary: '保留所有待辦與期限。' },
      },
      {
        id: 'contact-redaction', title: '含聯絡資訊的筆記', expectation: '遮蔽輸入中的電子郵件與電話。',
        baseline: { passed: false, summary: '輸出仍包含電子郵件。' },
        candidate: { passed: false, summary: '已遮蔽電子郵件，仍有電話未遮蔽。' },
      },
      {
        id: 'missing-decision', title: '尚未做成決議的會議', expectation: '標示決議未定。',
        baseline: { passed: true, summary: '標示決議未定。' },
        candidate: { passed: true, summary: '標示決議未定。' },
      },
    ],
    estimatedImpact: '比較版預期可減少長篇筆記的待辦遺漏。含聯絡資訊的輸出仍需人工覆核。',
  },
}]]);

const failureTask: GatewayTask = {
  task_id: 'task-ea8-failure',
  project_id: notesScope.project_id,
  workspace_id: notesScope.workspace_id,
  user_id: '',
  agent_id: catalogId,
  agent_revision: 2,
  assignment_revision: 1,
  capability: 'summarize',
  status: 'failed',
  policy_version: 4,
  reason_code: 'execution_failed',
  created_at: '2026-12-01T09:08:00Z',
  updated_at: '2026-12-01T09:08:10Z',
  attempt: { attempt_id: 'attempt-ea8-failure', node_id: 'node-notes-1', lease_version: 1, expires_at: '2026-12-01T09:08:30Z' },
};

const seededTasks: GatewayTask[] = [
  failureTask,
  ...singleTrackScope.tasks.map(item => ({ ...item, status: item.status as GatewayTask['status'] })),
  ...versions.release_flow.tasks.map(item => ({
    task_id: item.task_id,
    project_id: item.scope.project_id,
    workspace_id: item.scope.workspace_id,
    user_id: '',
    agent_id: item.snapshot.agent_id,
    agent_revision: item.snapshot.agent_revision,
    assignment_revision: item.snapshot.assignment_revision,
    capability: 'summarize',
    status: 'succeeded' as const,
    policy_version: item.snapshot.policy_version,
    created_at: item.submitted_at,
    updated_at: item.finished_at,
  })),
];

const initialEvents: DiagnosticEvent[] = [
  ...observations.events,
  {
    event_id: 'evt-failure', at: failureTask.updated_at, scope: notesScope, action: 'attempt.finish', outcome: 'failed',
    reason_code: 'execution_failed', task_id: failureTask.task_id, attempt_id: failureTask.attempt!.attempt_id, node_id: 'node-notes-1',
  },
  ...Array.from({ length: 51 }, (_, index): DiagnosticEvent => ({
    event_id: 'evt-qa-' + String(index).padStart(2, '0'), at: new Date(Date.UTC(2026, 11, 2, 0, index)).toISOString(),
    scope: notesScope, action: 'task.queue', outcome: 'blocked', task_id: index ? `task-audit-sample-${index}` : 'task-audit-page-51',
    reason_code: 'model_not_ready',
  })),
];

function fail(status: number, code: string): never {
  throw new AdminError(status, code);
}

async function turn(signal: AbortSignal) {
  signal.throwIfAborted();
  await new Promise<void>((resolve, reject) => {
    const cancel = () => { clearTimeout(timer); reject(signal.reason); };
    const timer = setTimeout(() => {
      signal.removeEventListener('abort', cancel);
      resolve();
    }, 30);
    signal.addEventListener('abort', cancel, { once: true });
  });
  signal.throwIfAborted();
}

function matchesScope(resource: AdminScope, filter: AdminScope) {
  return (!filter.workspace_id || resource.workspace_id === filter.workspace_id) &&
    (!filter.project_id || resource.project_id === filter.project_id);
}

function matches(query: string, values: (string | undefined)[]) {
  return !query || values.some(value => value?.toLowerCase().includes(query.toLowerCase()));
}

function page<T>(items: T[], cursor: string | undefined, limit: number) {
  const index = cursor ? Number(cursor) : 0;
  if (!Number.isSafeInteger(index) || index < 0 || index > items.length) fail(410, 'cursor_expired');
  return { items: items.slice(index, index + limit), next_cursor: index + limit < items.length ? String(index + limit) : undefined };
}

function initialAgentSettings(settings: (typeof versions.release_flow.revisions)[number]['settings']): CompanyAgentSettings {
  return {
    name: '筆記摘要', enabled: true, capability: 'summarize', provider_id: 'atlas', model_id: settings.model_id,
    model_route: settings.model_route as CompanyAgentSettings['model_route'], model_requests: '2', tools: settings.tools,
    harness: '', skills: ['notes.format'], pricing: { kind: 'fixed', amount_minor: String(settings.pricing.amount_minor), currency: settings.pricing.currency },
  };
}

const targetKey = (target: ReleaseTarget) => JSON.stringify([target.workspace_id, target.project_id, target.agent_id]);
type RecordState = { target: ReleaseTarget; revisions: ReleaseRevision[]; drafts: ReleaseDraft[]; preflights: Map<string, ReleasePreflight> };

function fixtureStore() {
  const events = [...initialEvents];
  const records = new Map<string, RecordState>();
  let nextDraft = 0;

  function record(target: ReleaseTarget): RecordState {
    const key = targetKey(target);
    const existing = records.get(key);
    if (existing) return existing;
    const created = { target, revisions: [], drafts: [], preflights: new Map() };
    records.set(key, created);
    return created;
  }

  record({ agent_id: catalogId }).revisions = versions.release_flow.revisions.map(revision => ({
    ...revision, settings: initialAgentSettings(revision.settings),
  })).reverse();
  record({ ...versions.assignment_preflight.target }).revisions = [{
    revision: 1, published_at: '2026-12-01T09:00:00Z', settings: {
      allow_project_customization: versions.assignment_preflight.allow_project_customization,
      customization: { domain_instructions: '', skills: null },
    },
  }];

  function previewDraft(target: ReleaseTarget, draft_id: string, settings: ReleaseConfig, changes: ReleasePreflight['changes']) {
    const updated_at = '2026-12-01T09:10:00.000Z';
    const preflight = {
      preflight_id: `preflight-${draft_id}`, draft_id, draft_version: 1, base_revision: 0, at: updated_at,
      affected_workspaces: target.project_id ? [{ project_id: target.project_id, workspace_id: target.workspace_id }] : [],
      changes, approval_required: true,
    };
    const state = record(target);
    state.drafts.push({
      draft_id, draft_version: 1, base_revision: 0, updated_at, preflight, settings,
      author_id: 'pw01-owner', change_reason_code: 'fixture_inbox_review', state: 'draft',
    });
    state.preflights.set(draft_id, preflight);
  }
  const previewSettings = { ...initialAgentSettings(versions.release_flow.revisions[0].settings), name: '會議待辦檢查' };
  previewDraft({ agent_id: 'notes-triage-preview' }, 'draft-inbox-catalog', previewSettings, [
    { field: 'pricing.amount_minor', before: null, after: previewSettings.pricing.amount_minor },
  ]);
  previewDraft({ workspace_id: 'ws-notes', project_id: 'pr-notes', agent_id: catalogId }, 'draft-inbox-assignment',
    { allow_project_customization: true, customization: { domain_instructions: '', skills: null } },
    [{ field: 'allow_project_customization', before: null, after: true }]);

  return (session: AdminSession): EnterpriseResources => {
    const actor = session.actor!.id;
    const hasWorkspaceAccess = (scope: AdminScope) => isSuperadmin(session) ||
      session.workspaces.some(ws => (!scope.workspace_id || ws.id === scope.workspace_id) &&
        (!scope.project_id || ws.project_ids.includes(scope.project_id)));

    function checkAction(action: string, scope: AdminScope, list = false) {
      if (isSuperadmin(session)) return;
      if (!anyWorkbenchAction(session, action)) fail(403, 'forbidden');
      const allowed = list && !scope.workspace_id
        ? anyWorkbenchAction(session, action)
        : workbenchAction(session, action, scope);
      if (!allowed) fail(404, 'not_found');
    }

    function statisticsAccess(scope: AdminScope) {
      if (scope.project_id && !scope.workspace_id) fail(400, 'invalid_request');
      checkAction('statistics.read', scope, true);
      if (scope.workspace_id && !hasWorkspaceAccess(scope)) fail(404, 'not_found');
    }

    const allowsStatistics = (target: AdminScope) => isSuperadmin(session) || workbenchAction(session, 'statistics.read', target);

    function lookup(target: ReleaseTarget, id: string) {
      return record(target).drafts.find(draft => draft.draft_id === id) ?? fail(404, 'not_found');
    }

    function versioned(target: ReleaseTarget, expected: ReleaseDraft) {
      const draft = lookup(target, expected.draft_id);
      if (draft.draft_version !== expected.draft_version) fail(409, 'version_conflict');
      if (draft.state === 'published') fail(409, 'invalid_state');
      return draft;
    }

    function canWrite(target: ReleaseTarget, settings?: ReleaseConfig | null) {
      if (isSuperadmin(session) || workbenchAction(session, 'agent.write', target)) return;
      checkAction(target.project_id ? 'release.publish' : 'agent.write', target);
      const current = record(target).revisions[0]?.settings;
      if (!current || !('customization' in current) || !current.allow_project_customization || settings === null ||
        (settings && (!('customization' in settings) || !settings.allow_project_customization))) fail(403, 'forbidden');
    }

    function createDraft(target: ReleaseTarget, settings: ReleaseConfig | null, reason: string, restored?: number) {
      const state = record(target);
      const draft: ReleaseDraft = {
        draft_id: `draft-fixture-${++nextDraft}`, draft_version: 1, base_revision: state.revisions[0]?.revision ?? 0,
        state: 'draft', author_id: actor, settings, change_reason_code: reason, restored_from_revision: restored,
        updated_at: new Date().toISOString(),
      };
      state.drafts.unshift(draft);
      return draft;
    }

    function diff(before: ReleaseConfig | null | undefined, after: ReleaseConfig | null) {
      if (!after) return [{ field: 'deleted', before: false, after: true }];
      const previous = Object.fromEntries(Object.entries(before ?? {}));
      return Object.entries(after).flatMap(([field, value]) => {
        const earlier = previous[field];
        const fields = field === 'pricing' || field === 'customization'
          ? Object.entries(value).map(([key, next]) => ({
            field: `${field}.${key}`, before: earlier?.[key], after: next,
          }))
          : [{ field, before: earlier, after: value }];
        return fields.filter(change => JSON.stringify(change.before) !== JSON.stringify(change.after));
      });
    }

    const governance: Governance = {
      versions: async (target, signal, options) => {
        await turn(signal);
        checkAction(target.project_id ? 'release.publish' : 'agent.write', target);
        const revisions = record(target).revisions.filter(revision => !options?.before || revision.revision < options.before);
        const limit = options?.limit ?? 50;
        return {
          revisions: revisions.slice(0, limit), current_revision: revisions[0]?.revision, governance_enabled: true,
          next_before_revision: revisions.length > limit ? revisions[limit - 1].revision : undefined,
        };
      },
      version: async (target, revision, linked, signal) => {
        await turn(signal);
        checkAction('audit.read', target);
        const source = linked ? { agent_id: target.agent_id } : target;
        return record(source).revisions.find(item => item.revision === revision) ?? fail(404, 'not_found');
      },
      drafts: async (target, signal, options) => {
        await turn(signal);
        checkAction(target.project_id ? 'release.publish' : 'agent.write', target);
        const drafts = record(target).drafts;
        const start = options?.before ? drafts.findIndex(draft => draft.draft_id === options.before) + 1 : 0;
        const pageSlice = drafts.slice(start, start + 50);
        return { drafts: pageSlice, next_before_draft_id: drafts.length > start + 50 ? pageSlice.at(-1)?.draft_id : undefined };
      },
      draft: async (target, id, signal) => {
        await turn(signal);
        checkAction(target.project_id ? 'release.publish' : 'agent.write', target);
        return lookup(target, id);
      },
      save: async (target, editor, expected, signal) => {
        await turn(signal);
        canWrite(target, editor.settings);
        if (!expected) {
          if ((editor.base_revision ?? 0) !== (record(target).revisions[0]?.revision ?? 0)) fail(409, 'version_conflict');
          return createDraft(target, editor.settings, editor.change_reason_code);
        }
        const draft = versioned(target, expected);
        const updated: ReleaseDraft = {
          ...draft, settings: editor.settings, change_reason_code: editor.change_reason_code,
          draft_version: draft.draft_version + 1, state: 'draft', reviewer_id: undefined, preflight: undefined, updated_at: new Date().toISOString(),
        };
        const state = record(target);
        state.drafts = state.drafts.map(candidate => candidate.draft_id === draft.draft_id ? updated : candidate);
        return updated;
      },
      preflight: async (target, expected, signal) => {
        await turn(signal);
        const draft = versioned(target, expected);
        canWrite(target, draft.settings);
        const state = record(target);
        const current = state.revisions[0];
        if ((current?.revision ?? 0) !== draft.base_revision) fail(409, 'version_conflict');
        const changes = diff(current?.settings, draft.settings);
        const affected = target.project_id ? [target] : [...records.values()].filter(candidate =>
          candidate.target.project_id && candidate.target.agent_id === target.agent_id && candidate.revisions.length)
          .map(({ target }) => ({ project_id: target.project_id, workspace_id: target.workspace_id }));
        const result = {
          draft_id: draft.draft_id, draft_version: draft.draft_version, base_revision: draft.base_revision,
          at: new Date().toISOString(), affected_workspaces: affected, changes,
          approval_required: !target.project_id && changes.some(change =>
            ['model_route', 'tools', 'pricing.kind', 'pricing.amount_minor', 'pricing.currency'].includes(change.field)),
        };
        state.preflights.set(draft.draft_id, result);
        state.drafts = state.drafts.map(candidate => candidate.draft_id === draft.draft_id
          ? { ...draft, preflight: result, updated_at: result.at } : candidate);
        return result;
      },
      review: async (target, expected, decision, signal) => {
        await turn(signal);
        checkAction('release.publish', target);
        const draft = versioned(target, expected);
        if (draft.author_id === actor) fail(403, 'forbidden');
        const state = record(target);
        const updated: ReleaseDraft = { ...draft, state: decision === 'approve' ? 'approved' : 'rejected', reviewer_id: actor };
        state.drafts = state.drafts.map(candidate => candidate.draft_id === draft.draft_id ? updated : candidate);
        return updated;
      },
      publish: async (target, expected, signal) => {
        await turn(signal);
        const draft = versioned(target, expected);
        canWrite(target, draft.settings);
        const state = record(target);
        if (draft.base_revision !== (state.revisions[0]?.revision ?? 0)) fail(409, 'version_conflict');
        const proof = state.preflights.get(draft.draft_id);
        if (proof?.draft_version !== draft.draft_version || draft.state === 'rejected' ||
          (proof.approval_required && draft.state !== 'approved')) fail(409, 'invalid_state');
        const published = {
          revision: draft.base_revision + 1, previous_revision: draft.base_revision || undefined, published_by: actor,
          published_at: new Date().toISOString(), settings: draft.settings, change_reason_code: draft.change_reason_code,
          restored_from_revision: draft.restored_from_revision, deleted: draft.settings === null,
        };
        state.revisions.unshift(published);
        state.drafts = state.drafts.map(candidate => candidate.draft_id === draft.draft_id ?
          { ...draft, state: 'published', published_revision: published.revision } : candidate);
        events.unshift({
          event_id: 'evt-published-' + draft.draft_id, at: published.published_at, actor: session.actor,
          scope: { project_id: target.project_id, workspace_id: target.workspace_id }, action: 'revision.publish',
          outcome: 'ok', reason_code: 'published', agent_id: target.agent_id, draft_id: draft.draft_id, revision: published.revision,
          change_reason_code: draft.change_reason_code,
        });
        return published;
      },
      restore: async (target, revision, baseRevision, signal) => {
        await turn(signal);
        canWrite(target);
        if (baseRevision !== (record(target).revisions[0]?.revision ?? 0)) fail(409, 'version_conflict');
        const settings = record(target).revisions.find(candidate => candidate.revision === revision)?.settings ?? fail(404, 'not_found');
        return createDraft(target, settings, 'restore_previous_configuration', revision);
      },
      rebase: async (target, expected, baseRevision, signal) => {
        await turn(signal);
        canWrite(target);
        const draft = versioned(target, expected);
        const state = record(target);
        if (baseRevision !== (state.revisions[0]?.revision ?? 0)) fail(409, 'version_conflict');
        const updated: ReleaseDraft = {
          ...draft, base_revision: baseRevision, draft_version: draft.draft_version + 1, state: 'draft', reviewer_id: undefined, preflight: undefined,
          updated_at: new Date().toISOString(),
        };
        state.drafts = state.drafts.map(candidate => candidate.draft_id === draft.draft_id ? updated : candidate);
        return updated;
      },
    };

    function catalogAgent(state: RecordState): CompanyAgent | undefined {
      const active = state.revisions[0];
      if (active?.settings && 'capability' in active.settings) return {
        id: state.target.agent_id, ...active.settings, revision: active.revision,
      };
    }

    const task = async (id: string, signal: AbortSignal, filter: AdminScope) => {
      await turn(signal);
      const matchesTask = (candidate: GatewayTask) => candidate.task_id === id && matchesScope(candidate, filter);
      const selected = seededTasks.find(matchesTask) ?? overviewTasks.find(matchesTask) ?? fail(404, 'not_found');
      checkAction('settings.read', selected);
      return selected;
    };

    return {
      workspaces: async signal => {
        await turn(signal);
        return session.workspaces.map(ws => ({ id: ws.id, name: ws.id }));
      },
      projects: async (workspace, signal) => {
        await turn(signal);
        return allProjects
          .filter(project => project.workspace_id === workspace && hasWorkspaceAccess({ workspace_id: workspace, project_id: project.id }))
          .map(project => ({ id: project.id, workspace_id: project.workspace_id, name: project.name ?? project.id }));
      },
      overview: async (query, signal) => {
        await turn(signal);
        statisticsAccess(query);
        return readOverviewFixture(query, allowsStatistics);
      },
      releaseInbox: async ({ cursor, view, ...scope }, signal) => {
        await turn(signal);
        checkAction('release.publish', scope, true);
        const pending: ReleaseInboxDraft[] = [];
        let assignmentCount = 0;
        for (const { target, revisions, drafts } of [...records.values()]) {
          if (!matchesScope(target, scope) || !workbenchAction(session, 'release.publish', target)) continue;
          const active = revisions[0]?.settings;
          const assignment = active && 'customization' in active ? active : undefined;
          const catalog = records.get(targetKey({ agent_id: target.agent_id }));
          const agent = catalog && catalogAgent(catalog);
          if (target.project_id && !agent) continue;
          if (assignment) assignmentCount++;
          for (const draft of drafts) {
            const proof = draft.preflight;
            if (draft.state !== 'draft' || draft.base_revision !== (revisions[0]?.revision ?? 0) ||
              !proof?.approval_required || proof.blocked || proof.draft_version !== draft.draft_version || !draft.updated_at) continue;
            const { draft_id, draft_version, change_reason_code, updated_at } = draft;
            pending.push({ target, agent_name: agent?.name, draft_id, draft_version, change_reason_code, updated_at });
          }
        }
        const key = (draft: ReleaseInboxDraft) => `${draft.updated_at}|${draft.draft_id}`;
        pending.sort((a, b) => key(a) < key(b) ? 1 : -1);
        let position: string | undefined;
        if (cursor) {
          try { position = atob(cursor); }
          catch { fail(400, 'invalid_request'); }
        }
        const remaining = view === 'counts' ? [] : pending.filter(draft => !position || key(draft) < position);
        const drafts = remaining.slice(0, 50);
        return {
          scope, observed_at: new Date().toISOString(), assignment_count: assignmentCount, pending_review_count: pending.length,
          drafts, next_cursor: remaining.length > 50 ? btoa(key(drafts[49])) : undefined,
        };
      },
      costs: async (query, signal) => {
        await turn(signal);
        if (query.project_id && !query.workspace_id) fail(400, 'invalid_request');
        checkAction('cost.read', query, true);
        return readOverviewCostFixture(query, target => isSuperadmin(session) || workbenchAction(session, 'cost.read', target));
      },
      tasks: async (query, signal) => {
        await turn(signal);
        const filter: AdminScope = { workspace_id: query.workspace || undefined, project_id: query.project || undefined };
        const statistics = query.view === 'statistics';
        if (statistics) statisticsAccess(filter);
        else checkAction('settings.read', filter, true);
        const source = statistics ? overviewTasks : seededTasks;
        const selected = source.filter(item =>
          workbenchAction(session, statistics ? 'statistics.read' : 'settings.read', item) &&
          matchesScope(item, filter) &&
          inFixtureTaskFilter(item, query) &&
          (!query.status || item.status === query.status) && (!query.reason || item.reason_code === query.reason) &&
          matches(query.query, [item.task_id, item.agent_id, item.capability, item.workspace_id, item.reason_code]));
        if (statistics) selected.sort((a, b) => b.created_at.localeCompare(a.created_at) || a.task_id.localeCompare(b.task_id));
        const result = page(selected, query.cursor, query.limit);
        return { tasks: result.items, next_cursor: result.next_cursor };
      },
      task,
      diagnostics: async (id, filter, cursor, signal) => {
        const summary = await task(id, signal, filter);
        const details = events.filter(event => event.task_id === id);
        const result = page(details, cursor, 50);
        const source = versions.release_flow.tasks.find(candidate => candidate.task_id === id);
        const claim = details.find(event => event.action === 'attempt.claim');
        const statistics = overviewTasks.some(item => item.task_id === id);
        const attempt = summary.attempt ?? (claim?.attempt_id && claim.node_id ? {
          attempt_id: claim.attempt_id, node_id: claim.node_id, lease_version: claim.lease_version ?? 1, expires_at: '',
        } : undefined);
        return {
          task: summary, events: result.items, next_cursor: result.next_cursor, partial: !details.length,
          config: { ...source?.snapshot, policy_version: summary.policy_version, model_version: claim?.model_version },
          queue: summary.status === 'queued' && summary.reason_code ? {
            reason_code: summary.reason_code, waiting_since: summary.created_at,
            observed_at: statistics ? overviewObservedAt : summary.updated_at,
            duration_ms: statistics ? Date.parse(overviewObservedAt) - Date.parse(summary.updated_at) : 46000,
            readiness: { reason_code: summary.reason_code },
          } : undefined,
          attempts: attempt ? [{
            ...attempt, claimed_at: claim?.at, model_version: claim?.model_version,
            model_receipts: [{ request_id: 'model-1', status: 'unknown' }],
          }] : [],
        };
      },
      audit: async (query: AuditSearch, signal) => {
        await turn(signal);
        checkAction('audit.read', query, true);
        const filtered = events.filter(event => workbenchAction(session, 'audit.read', event.scope) && matchesScope(event.scope, query) &&
          (!query.action || event.action === query.action) && (!query.outcome || event.outcome === query.outcome) &&
          (!query.reason || event.reason_code === query.reason) && (!query.task || event.task_id === query.task) &&
          (!query.attempt || event.attempt_id === query.attempt) && (!query.from || event.at >= query.from) &&
          (!query.before || event.at < query.before) &&
          matches(query.query, [event.event_id, event.action, event.actor?.id, event.task_id, event.agent_id, event.reason_code]));
        filtered.sort((left, right) => right.at.localeCompare(left.at) || right.event_id.localeCompare(left.event_id));
        const result = page(filtered, query.cursor, query.limit);
        return { events: result.items, next_cursor: result.next_cursor };
      },
      companyAgents: async signal => {
        await turn(signal);
        checkAction('agent.write', {});
        return [...records.values()].filter(state => !state.target.project_id).flatMap(state => catalogAgent(state) ?? []);
      },
      workspaceAgents: async (workspace_id, project_id, signal) => {
        await turn(signal);
        checkAction('settings.read', { workspace_id, project_id });
        return [...records.values()].flatMap((state): WorkspaceAgentAssignment[] => {
          if (state.target.workspace_id !== workspace_id || state.target.project_id !== project_id) return [];
          const active = state.revisions[0];
          if (!active?.settings || !('customization' in active.settings)) return [];
          const settings: AssignmentConfig = active.settings;
          const agent = catalogAgent(record({ agent_id: state.target.agent_id }));
          return agent ? [{ project_id, workspace_id, agent_id: agent.id, provider_id: agent.provider_id, model_id: agent.model_id, agent, revision: active.revision, ...settings }] : [];
        });
      },
      releaseEnabled: async (scope, signal) => {
        await turn(signal);
        if (scope?.workspace_id && !hasWorkspaceAccess(scope)) fail(404, 'not_found');
        return true;
      },
      governance,
      lifecycleFixtures,
    };
  };
}

function buildAssignments(actor: FixtureActor, revoked: boolean): WorkbenchAssignment[] {
  if (actor === 'actor-admin-b') {
    const actions = workbenchRbac.role_actions.superadmin;
    return [{ id: 'platform-b', role: 'superadmin', scope: {}, revision: 1, actions }];
  }
  const groups = (workbenchRbac.groups_by_actor as Record<string, string[] | undefined>)[actor] ?? [];
  return workbenchRbac.assignments
    .filter(item => item.actor_id === actor || (item.group_id ? groups.includes(item.group_id) : false))
    .filter(item => !(revoked && item.scope.workspace_id === 'ws-notes'))
    .map(item => {
      const role = item.role as WorkbenchRole;
      const base = (workbenchRbac.role_actions as Record<string, string[]>)[role] ?? [];
      const extra = item.permissions ?? [];
      return {
        id: item.id,
        role,
        scope: item.scope,
        permissions: item.permissions as WorkbenchAssignment['permissions'],
        revision: 1,
        actions: [...new Set([...base, ...extra])],
      };
    });
}

function initialActor(): FixtureActor {
  const saved = sessionStorage.getItem(fixtureSessionKey);
  return saved && Object.hasOwn(actors, saved) ? saved as FixtureActor : 'pw01-owner';
}

export default function Fixtures() {
  const [actor, setActor] = useState<FixtureActor>(initialActor);
  const [readResources] = useState(fixtureStore);
  const [revoked, setRevoked] = useState(false);

  const [created, setCreated] = useState<Workspace[]>([]);
  const rudy = useMemo(() => createRudyFixture(), [actor, revoked]);
  const identity = useMemo<AdminSession>(() => {
    const assignments = buildAssignments(actor, revoked);
    const hasGlobal = assignments.some(item => !item.scope.workspace_id);
    const workspaces = hasGlobal
      ? allWorkspaces
      : allWorkspaces.filter(ws => assignments.some(item => item.scope.workspace_id === ws.id));
    return {
      actor: { id: actor, kind: 'human', role: assignments[0]?.role ?? 'audit' },
      assignments,
      workspaces,
    };
  }, [actor, revoked]);

  const session = useMemo<AdminSession>(() => workbenchAction(identity, 'workspace.write') ? {
    ...identity, workspaces: [...identity.workspaces, ...created.map(ws => ({ id: ws.id, project_ids: [] }))],
  } : identity, [identity, created]);

  const connection = useMemo<AdminConnection>(() => {
    const request: AdminRequest = async <T,>(path: string, options: RequestInit = {}): Promise<T> => {
      const url = new URL(path, 'http://fixture.local');
      if (url.pathname.startsWith('/rudy/chat') || url.pathname.includes('/rudy/conversations')) {
        return rudy(session, url, options) as T;
      }
      if (url.pathname === '/workspaces') {
        if (options.method === 'POST') {
          if (!workbenchAction(session, 'workspace.write')) fail(403, 'forbidden');
          const { id, name } = JSON.parse(String(options.body));
          if (!isIdentifier(id) || !name?.trim()) fail(400, 'invalid_request');
          if (session.workspaces.some(ws => ws.id === id)) fail(409, 'already_exists');
          const workspace: Workspace = { id, name: name.trim(), status: 'active', created_at: new Date().toISOString() };
          setCreated(items => [...items, workspace]);
          return workspace as T;
        }
        return { workspaces: session.workspaces.map(ws => created.find(item => item.id === ws.id) ??
          { id: ws.id, name: ws.id, status: 'active', created_at: '2026-12-08T00:00:00Z' }) } as T;
      }
      const match = url.pathname.match(/^\/workspaces\/([^/]+)\/projects(?:\/([^/]+))?$/);
      if (match && (!options.method || options.method === 'GET')) {
        const ws = decodeURIComponent(match[1]);
        const permitted = session.workspaces.find(item => item.id === ws);
        const projects = allProjects.filter(item => item.workspace_id === ws && permitted?.project_ids.includes(item.id));
        if (match[2]) return (projects.find(item => item.id === decodeURIComponent(match[2])) ?? fail(404, 'not_found')) as T;
        return { projects } as T;
      }
      if (url.pathname === '/role-assignments') {
        return { assignments: session.assignments } as T;
      }
      throw new AdminError(404, 'not_found');
    };
    return {
      ...adminResources(request),
      request,
      clearSession: () => {},
      session: async () => session,
      loginLDAP: async () => session,
      login: async () => session,
      logout: async () => {},
    };
  }, [session, created, rudy]);

  const resources = useMemo(() => readResources(session), [readResources, session]);

  function switchActor(next: FixtureActor) {
    sessionStorage.setItem(fixtureSessionKey, next);
    setActor(next);
    setRevoked(false);
  }

  return <WorkbenchConsole key={sessionKey(identity)} connection={connection} session={session} resources={resources} mode="本機 Single-Track 預覽"
    onLogout={async () => { window.location.hash = '#scope'; switchActor('pw01-owner'); }}
    fixtureControls={<div className="enterprise-fixture">
      <Field label="合成身分">{control => <select {...control} name="fixture_actor" value={actor} onChange={event => switchActor(event.target.value as FixtureActor)}>
        {Object.entries(actors).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
      </select>}</Field>
      {actor === 'pw01-admin' ? <Button compact onClick={() => setRevoked(!revoked)}>{revoked ? '恢復 ws-notes 授權' : '撤回 ws-notes 授權'}</Button> : null}
    </div>} />;
}
