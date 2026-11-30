import { useMemo, useState } from 'react';
import { Button, Field } from '@agent-gateway/ui';
import identity from '../../../../contracts/fixtures/enterprise-e0/identity.json';
import versions from '../../../../contracts/fixtures/enterprise-e0/versions.json';
import observations from '../../../../contracts/fixtures/enterprise-e0/events.json';
import { AdminError } from '../api';
import type { AdminRole, AdminScope, CompanyAgent, CompanyAgentSettings, GatewayTask, WorkspaceAgentAssignment } from '../api';
import { EnterpriseConsole } from './console';
import { auditRoles, canList, hasGrant, managementRoles, platformRoles, sessionKey, taskRoles } from './model';
import type {
  AgentLifecycleFixture, AssignmentConfig, AuditSearch, DiagnosticEvent, EnterpriseResources, Governance, ReleaseConfig, ReleaseDraft,
  ReleaseInboxDraft, ReleasePreflight, ReleaseRevision, ReleaseTarget, ScopedSession,
} from './model';
import { inFixtureTaskFilter, overviewObservedAt, overviewTasks, overviewWorkspaces, readOverviewCostFixture, readOverviewFixture } from './overview-fixture';

const actors = {
  'actor-admin-a': '平台管理者 A',
  'actor-admin-b': '平台管理者 B',
  'actor-project-notes': 'Project 管理者',
  'actor-ops': '值班人員',
  'actor-audit': '稽核人員',
} as const;
type FixtureActor = keyof typeof actors;
const fixtureSessionKey = 'corgi.e0.fixture.actor';
const catalogId = versions.release_flow.target.agent_id;
const lifecycleFixtures: ReadonlyMap<string, AgentLifecycleFixture> = new Map([[catalogId, {
  owner: actors['actor-admin-a'],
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
const scopes = identity.workspaces;
const scopeOptions = [...scopes, ...overviewWorkspaces];
const projectNames: Record<string, string> = { 'notes-project': '筆記 Project', 'records-project': '紀錄 Project' };
const notesScope = { project_id: 'notes-project', workspace_id: 'qa' };
const failureTask: GatewayTask = {
  task_id: 'task-ea8-failure', project_id: notesScope.project_id, workspace_id: notesScope.workspace_id, user_id: '',
  agent_id: catalogId, capability: 'summarize', status: 'failed', policy_version: 4, agent_revision: 2, assignment_revision: 1,
  reason_code: 'execution_failed', created_at: '2026-12-01T09:08:00Z', updated_at: '2026-12-01T09:08:10Z',
  attempt: { attempt_id: 'attempt-ea8-failure', node_id: 'node-notes-1', lease_version: 1, expires_at: '2026-12-01T09:08:30Z' },
};

function fixtureTask(item: (typeof identity.tasks)[number]): GatewayTask {
  const snapshot = versions.release_flow.tasks.find(task => task.task_id === item.task_id);
  return {
    ...item, user_id: '', agent_id: snapshot?.snapshot.agent_id, agent_revision: snapshot?.snapshot.agent_revision,
    assignment_revision: snapshot?.snapshot.assignment_revision, capability: 'summarize', status: snapshot ? 'succeeded' : 'queued',
    policy_version: snapshot?.snapshot.policy_version ?? 1, created_at: snapshot?.submitted_at ?? '2026-12-01T09:00:00Z',
    updated_at: snapshot?.finished_at ?? '2026-12-01T09:00:00Z', reason_code: snapshot ? undefined : 'model_not_ready',
  };
}

const tasks = [failureTask, ...identity.tasks.map(fixtureTask)];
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
    }, 90);
    signal.addEventListener('abort', cancel, { once: true });
  });
  signal.throwIfAborted();
  if (!navigator.onLine) throw new TypeError('offline');
}

function matchesScope(resource: AdminScope, filter: AdminScope) {
  return (!filter.project_id || resource.project_id === filter.project_id) &&
    (!filter.workspace_id || resource.workspace_id === filter.workspace_id);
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
    name: '筆記摘要', enabled: true, capability: 'summarize', model_id: settings.model_id,
    model_route: settings.model_route as CompanyAgentSettings['model_route'], model_requests: '2', tools: settings.tools,
    harness: '', skills: ['notes.format'], pricing: { kind: 'fixed', amount_minor: String(settings.pricing.amount_minor), currency: settings.pricing.currency },
  };
}

const scopeKey = (target: ReleaseTarget) => JSON.stringify([target.project_id, target.workspace_id, target.agent_id]);
type RecordState = { target: ReleaseTarget; revisions: ReleaseRevision[]; drafts: ReleaseDraft[]; preflights: Map<string, ReleasePreflight> };

function fixtureStore() {
  const events = [...initialEvents];
  const records = new Map<string, RecordState>();
  let nextDraft = 0;

  function record(target: ReleaseTarget): RecordState {
    const key = scopeKey(target);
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
      author_id: 'actor-admin-a', change_reason_code: 'fixture_inbox_review', state: 'draft',
    });
    state.preflights.set(draft_id, preflight);
  }
  const previewSettings = { ...initialAgentSettings(versions.release_flow.revisions[0].settings), name: '會議待辦檢查' };
  previewDraft({ agent_id: 'notes-triage-preview' }, 'draft-inbox-catalog', previewSettings, [
    { field: 'pricing.amount_minor', before: null, after: previewSettings.pricing.amount_minor },
  ]);
  previewDraft({ project_id: 'notes-project', workspace_id: 'demo', agent_id: catalogId }, 'draft-inbox-assignment',
    { allow_project_customization: true, customization: { domain_instructions: '', skills: null } },
    [{ field: 'allow_project_customization', before: null, after: true }]);

  return (session: ScopedSession): EnterpriseResources => {
    const actor = session.actor!.id;
    function readAllowed(roles: readonly AdminRole[], scope: AdminScope, list = false) {
      if (!session.grants.some(grant => roles.includes(grant.role))) fail(403, 'forbidden');
      if (!(list ? canList : hasGrant)(session.grants, roles, scope)) fail(404, 'not_found');
    }
    function roleScope(roles: readonly AdminRole[], scope: AdminScope) {
      return hasGrant(session.grants, roles, scope);
    }
    function statisticsAccess(scope: AdminScope) {
      if (scope.workspace_id && !scope.project_id) fail(400, 'invalid_request');
      readAllowed(managementRoles, scope, true);
      if (scope.project_id && !scopeOptions.some(option => matchesScope(option, scope))) fail(404, 'not_found');
    }
    const allowsStatistics = (target: AdminScope) => roleScope(managementRoles, target);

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
      if (roleScope(platformRoles, target)) return;
      readAllowed(target.project_id ? managementRoles : platformRoles, target);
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
        readAllowed(target.project_id ? managementRoles : platformRoles, target);
        const revisions = record(target).revisions.filter(revision => !options?.before || revision.revision < options.before);
        const limit = options?.limit ?? 50;
        return {
          revisions: revisions.slice(0, limit), current_revision: revisions[0]?.revision, governance_enabled: true,
          next_before_revision: revisions.length > limit ? revisions[limit - 1].revision : undefined,
        };
      },
      version: async (target, revision, linked, signal) => {
        await turn(signal);
        readAllowed(auditRoles, target);
        const source = linked ? { agent_id: target.agent_id } : target;
        return record(source).revisions.find(item => item.revision === revision) ?? fail(404, 'not_found');
      },
      drafts: async (target, signal, options) => {
        await turn(signal);
        readAllowed(target.project_id ? managementRoles : platformRoles, target);
        const drafts = record(target).drafts;
        const start = options?.before ? drafts.findIndex(draft => draft.draft_id === options.before) + 1 : 0;
        const page = drafts.slice(start, start + 50);
        return { drafts: page, next_before_draft_id: drafts.length > start + 50 ? page.at(-1)?.draft_id : undefined };
      },
      draft: async (target, id, signal) => {
        await turn(signal);
        readAllowed(target.project_id ? managementRoles : platformRoles, target);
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
          at: new Date().toISOString(),
          affected_workspaces: affected, changes,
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
        readAllowed(platformRoles, target);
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
      const selected = tasks.find(matchesTask) ?? overviewTasks.find(matchesTask) ?? fail(404, 'not_found');
      readAllowed(taskRoles, selected);
      return selected;
    };
    return {
      projects: async signal => {
        await turn(signal);
        return [...new Set(scopeOptions.map(scope => scope.project_id))]
          .filter(project_id => canList(session.grants, Object.values(actorsRole), { project_id }))
          .map(id => ({ id, name: projectNames[id] ?? id }));
      },
      workspaces: async (project, signal) => {
        await turn(signal);
        readAllowed(Object.values(actorsRole), { project_id: project }, true);
        return scopeOptions.filter(scope => scope.project_id === project && roleScope(Object.values(actorsRole), scope))
          .map(scope => ({ id: scope.workspace_id, name: scope.name }));
      },
      overview: async (query, signal) => {
        await turn(signal);
        statisticsAccess(query);
        return readOverviewFixture(query, allowsStatistics);
      },
      releaseInbox: async ({ cursor, view, ...scope }, signal) => {
        await turn(signal);
        statisticsAccess(scope);
        const pending: ReleaseInboxDraft[] = [];
        let assignmentCount = 0;
        for (const { target, revisions, drafts } of [...records.values()]) {
          if (!matchesScope(target, scope) || !roleScope(managementRoles, target)) continue;
          const active = revisions[0]?.settings;
          const assignment = active && 'customization' in active ? active : undefined;
          const catalog = records.get(scopeKey({ agent_id: target.agent_id }));
          const agent = catalog && catalogAgent(catalog);
          if (target.project_id && !agent) continue;
          if (assignment) assignmentCount++;
          for (const draft of drafts) {
            const proof = draft.preflight;
            const delegated = assignment?.allow_project_customization && draft.settings &&
              'customization' in draft.settings && draft.settings.allow_project_customization;
            if (!roleScope(platformRoles, target) && !delegated) continue;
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
        statisticsAccess(query);
        return readOverviewCostFixture(query, allowsStatistics);
      },
      tasks: async (query, signal) => {
        await turn(signal);
        const filter = { project_id: query.project || undefined, workspace_id: query.workspace };
        const statistics = query.view === 'statistics';
        if (statistics) statisticsAccess(filter);
        else readAllowed(taskRoles, filter, true);
        const records = statistics ? overviewTasks : tasks;
        const selected = records.filter(task => roleScope(statistics ? managementRoles : taskRoles, task) && matchesScope(task, filter) &&
          inFixtureTaskFilter(task, query) &&
          (!query.status || task.status === query.status) && (!query.reason || task.reason_code === query.reason) &&
          matches(query.query, [task.task_id, task.agent_id, task.capability, task.workspace_id, task.reason_code]));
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
        const statistics = overviewTasks.some(task => task.task_id === id);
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
          attempts: attempt ? [{ ...attempt, claimed_at: claim?.at, model_version: claim?.model_version,
            model_receipts: [{ request_id: 'model-1', status: 'unknown' }],
          }] : [],
        };
      },
      audit: async (query: AuditSearch, signal) => {
        await turn(signal);
        readAllowed(auditRoles, query, true);
        const filtered = events.filter(event => roleScope(auditRoles, event.scope) && matchesScope(event.scope, query) &&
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
        readAllowed(platformRoles, {});
        return [...records.values()].filter(state => !state.target.project_id).flatMap(state => catalogAgent(state) ?? []);
      },
      workspaceAgents: async (project_id, workspace_id, signal) => {
        await turn(signal);
        readAllowed(managementRoles, { project_id, workspace_id });
        return [...records.values()].flatMap((state): WorkspaceAgentAssignment[] => {
          if (state.target.project_id !== project_id || state.target.workspace_id !== workspace_id) return [];
          const active = state.revisions[0];
          if (!active?.settings || !('customization' in active.settings)) return [];
          const settings: AssignmentConfig = active.settings;
          const agent = catalogAgent(record({ agent_id: state.target.agent_id }));
          return agent ? [{ project_id, workspace_id, agent_id: agent.id, agent, revision: active.revision, ...settings }] : [];
        });
      },
      governance,
      lifecycleFixtures,
    };
  };
}

const actorsRole = {
  'actor-admin-a': 'platform_admin', 'actor-admin-b': 'platform_admin', 'actor-project-notes': 'project_admin',
  'actor-ops': 'operator', 'actor-audit': 'auditor',
} as const;

function initialActor(): FixtureActor {
  const saved = sessionStorage.getItem(fixtureSessionKey);
  return saved && Object.hasOwn(actors, saved) ? saved as FixtureActor : 'actor-admin-a';
}

export default function Fixtures() {
  const [actor, setActor] = useState(initialActor);
  const [readResources] = useState(fixtureStore);
  const [revoked, setRevoked] = useState(false);
  const session = useMemo<ScopedSession>(() => {
    const entry = identity.actors[actor];
    const role = actorsRole[actor];
    return {
      role, actor: { id: actor, kind: entry.kind, role },
      grants: revoked ? [{ role: 'operator', scope: { project_id: 'notes-project', workspace_id: 'demo' } }]
        : entry.scopes.map(scope => ({ role, scope })),
    };
  }, [actor, revoked]);
  const resources = useMemo(() => readResources(session), [readResources, session]);
  function switchActor(next: FixtureActor) {
    sessionStorage.setItem(fixtureSessionKey, next);
    setActor(next);
    setRevoked(false);
  }
  return <EnterpriseConsole key={sessionKey(session)} session={session} resources={resources} mode="本機 E0 預覽"
    onLogout={async () => { window.location.hash = '#scope'; switchActor('actor-admin-a'); }}
    fixtureControls={<div className="enterprise-fixture">
      <Field label="合成身分">{control => <select {...control} name="fixture_actor" value={actor} onChange={event => switchActor(event.target.value as FixtureActor)}>
        {Object.entries(actors).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
      </select>}</Field>
      {actor === 'actor-ops' ? <Button compact onClick={() => setRevoked(!revoked)}>{revoked ? '恢復 QA 授權' : '撤回 QA 授權'}</Button> : null}
    </div>} />;
}
