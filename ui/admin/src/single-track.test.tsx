import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { renderToStaticMarkup } from 'react-dom/server';
import { agentResourceOperationsAPI } from './agent-resources/agent-resource-operations-api';
import { projectResourcePolicyAPI, readPolicyProjects, resourcePolicyAPI } from './agent-resource-policy/api';
import { changedPolicyScope } from './agent-resource-policy/scope';
import type { PolicyRules } from './agent-resource-policy/api';
import { readResourceInventory, requestResourcePreview } from './agent-resources/agent-resource-reads';
import { agentResourcesAPI } from './agent-resources/agent-resources-api';
import { LoginForm } from './admin-login';
import { adminResources, createAdminClient } from './api';
import type { AdminConnection, AdminRequest, AdminSession } from './api';
import { evaluationAPI } from './enterprise/evaluation-api';
import { gatewayEnterprise } from './enterprise/scoped-client';
import { ProjectNodeAvailability } from './nodes';
import { ProjectPage, ProjectsPage } from './projects/projects';
import { agentResourcesHref, agentSelectionHref, projectHref, scopedHref } from './routes';
import { rudyChatAPI } from './rudy/rudy-chat-api';
import { rudyGatewayAPI } from './rudy/rudy-gateway-api';
import { rudyHistoryAPI } from './rudy/rudy-history-api';
import { rudySandboxAPI } from './rudy/rudy-sandbox-api';
import { entryHref, homeHref, pageAllowed, resourceLibraryAccess } from './workbench/workbench-access';
import { providerAPI, publicationAPI } from './workbench/workbench-api';
import { workbenchAction } from './workbench/workbench-auth';
import type { WorkbenchRole, WorkbenchWorkspace } from './workbench/workbench-auth';
import { adminNavigation } from './workbench/workbench-shell';

interface RbacFixture {
  workspaces: Record<string, { name: string; project_ids: string[] }>;
  groups_by_actor: Record<string, string[]>;
  role_actions: Record<string, string[]>;
  assignments: { id: string; group_id?: string; actor_id?: string; role: WorkbenchRole; scope: { workspace_id?: string }; permissions?: ('audit.export' | 'key.leak.report')[] }[];
}

const rbac = JSON.parse(readFileSync('../../contracts/fixtures/project-workbench/rbac/workbench.json', 'utf8')) as RbacFixture;
const scopeFixture = JSON.parse(readFileSync('../../contracts/fixtures/single-track/scope.json', 'utf8'));
const dispatchFixture = JSON.parse(readFileSync('../../contracts/fixtures/single-track/dispatch.json', 'utf8'));

const fixtureWorkspaces: WorkbenchWorkspace[] = Object.entries(rbac.workspaces).map(([id, value]) => ({
  id, project_ids: value.project_ids,
}));

function fixtureSession(actorId: string): AdminSession {
  const groups = rbac.groups_by_actor[actorId] ?? [];
  const assignments = rbac.assignments
    .filter(item => item.actor_id === actorId || (item.group_id ? groups.includes(item.group_id) : false))
    .map(item => ({
      id: item.id,
      role: item.role,
      scope: item.scope,
      permissions: item.permissions,
      revision: 1,
      actions: [...new Set([...(rbac.role_actions[item.role] ?? []), ...(item.permissions ?? [])])],
    }));
  const workspaces = assignments.some(item => !item.scope.workspace_id)
    ? fixtureWorkspaces
    : fixtureWorkspaces.filter(ws => assignments.some(item => item.scope.workspace_id === ws.id));
  return {
    actor: { kind: 'human', id: actorId, role: assignments[0]?.role ?? 'audit' },
    assignments,
    workspaces,
  };
}

test('single-track routes build canonical scoped hashes without legacy prefixes', () => {
  const scope = dispatchFixture.scope as { workspace_id: string; project_id: string };
  assert.equal(projectHref(scope, 'agents', { agent_id: 'summary' }), '#projects/pr-notes/agents?workspace_id=ws-notes&agent_id=summary');
  assert.equal(scopedHref('overview', scope), '#overview?workspace_id=ws-notes&project_id=pr-notes');
  assert.equal(agentResourcesHref(scope), '#projects/pr-notes/agent-resources?workspace_id=ws-notes');
  assert.equal(agentResourcesHref(), '#agent-resources');
  assert.equal(agentSelectionHref('summary', scope), '#projects/pr-notes/agents?workspace_id=ws-notes&agent_id=summary');
  assert.equal(agentSelectionHref('summary'), '#company-agents/summary');
  assert.equal(entryHref('providers', { workspace_id: 'ws-notes' }), '#providers?workspace_id=ws-notes');
  assert.equal(adminNavigation.flatMap(g => g.pages).some(([page]) => (page as string) === 'workbench'), false);
  assert.equal(adminNavigation.flatMap(g => g.pages).some(([page]) => page === 'projects'), true);
});

test('single-track RBAC fixtures control actions, workspace isolation, and resource library access', () => {
  const notesScope = { workspace_id: 'ws-notes', project_id: 'pr-notes' };
  const recordsScope = { workspace_id: 'ws-records', project_id: 'pr-records' };

  const owner = fixtureSession('pw01-owner');
  const providerMgr = fixtureSession('pw01-provider');
  const wsAdmin = fixtureSession('pw01-admin');
  const wsManager = fixtureSession('pw01-builder');
  const bizMgr = fixtureSession('pw01-finance');
  const reviewer = fixtureSession('pw01-reviewer');

  assert.equal(workbenchAction(owner, 'roles.assign', {}), true);
  assert.equal(workbenchAction(owner, 'release.publish', recordsScope), true);
  assert.equal(resourceLibraryAccess(owner), 'manage');
  assert.equal(homeHref(owner), '#overview');
  assert.equal(homeHref(owner, notesScope), '#projects/pr-notes?workspace_id=ws-notes');
  assert.equal(homeHref(wsAdmin), '#projects');

  assert.equal(pageAllowed('providers', providerMgr, {}), true);
  assert.equal(pageAllowed('projects', providerMgr, notesScope), false);
  assert.equal(homeHref(providerMgr, {}), '#providers');

  assert.equal(pageAllowed('projects', wsAdmin, notesScope), true);
  assert.equal(pageAllowed('projects', wsAdmin, recordsScope), false);
  assert.equal(workbenchAction(wsAdmin, 'key.issue', notesScope), true);
  assert.equal(workbenchAction(wsAdmin, 'key.issue', recordsScope), false);
  assert.equal(resourceLibraryAccess(wsAdmin, notesScope), 'manage');
  assert.equal(resourceLibraryAccess(wsAdmin), undefined);

  assert.equal(workbenchAction(wsManager, 'agent.write', notesScope), true);
  assert.equal(workbenchAction(wsManager, 'project.write', notesScope), false);
  assert.equal(pageAllowed('projects', wsManager, notesScope, 'pr-notes', 'rehearsal', true), true);

  assert.equal(pageAllowed('overview', bizMgr, {}), true);
  assert.equal(pageAllowed('costs', bizMgr, {}), true);
  assert.equal(pageAllowed('providers', bizMgr, {}), false);

  assert.equal(pageAllowed('audit', reviewer, notesScope, '', 'export', true), true);
  assert.equal(pageAllowed('audit', reviewer, recordsScope, '', 'export', true), false);
  assert.equal(pageAllowed('audit', reviewer, recordsScope), true);
  assert.equal(pageAllowed('audit', reviewer, { workspace_id: 'ws-other' }), false);
  assert.equal(resourceLibraryAccess(reviewer, notesScope), 'read');
});

test('single-track API clients send unified /workspaces/... paths and single-track login payload', async () => {
  const seen: { path: string; method?: string; body?: unknown }[] = [];
  const fakeRequest: AdminRequest = async <T,>(path: string, init?: RequestInit): Promise<T> => {
    seen.push({ path, method: init?.method, body: init?.body ? JSON.parse(String(init.body)) : undefined });
    if (path === '/workspaces?view=menu') {
      return { workspaces: [{ id: 'ws-notes', name: 'Notes' }] } as T;
    }
    if (path.endsWith('/projects?view=menu')) {
      return { projects: [{ workspace_id: 'ws-notes', id: 'pr-notes', name: 'Notes' }] } as T;
    }
    return {
      items: [], revision: 1, workspaces: [], projects: [], resources: [], revisions: [], enabled: false, assignments: [], effective: true,
    } as unknown as T;
  };

  const prevFetch = globalThis.fetch;
  const fetchCalls: { url: string; method?: string; body?: unknown }[] = [];
  globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    fetchCalls.push({
      url: String(input),
      method: init?.method,
      body: init?.body ? JSON.parse(String(init.body)) : undefined,
    });
    return Response.json(fixtureSession('pw01-owner'));
  }) as typeof fetch;
  try {
    const client = createAdminClient(() => {});
    await client.login('emergency-secret', 'incident_response');
    assert.deepEqual(fetchCalls[0], {
      url: './v1/admin/session',
      method: 'POST',
      body: { admin_token: 'emergency-secret', reason: 'incident_response' },
    });
  } finally {
    globalThis.fetch = prevFetch;
  }

  const scope = dispatchFixture.scope as { workspace_id: string; project_id: string };
  const signal = new AbortController().signal;
  const resources = adminResources(fakeRequest);
  await resources.workspaces(signal);
  await resources.project(scope.workspace_id, scope.project_id, signal);
  await resources.keys(scope.workspace_id, signal);
  await resources.setProjectStatus(scope.workspace_id, scope.project_id, 'archived', 'cleanup');

  await providerAPI(fakeRequest).list(signal);
  await providerAPI(fakeRequest).grants(scope.workspace_id, signal);
  await publicationAPI(fakeRequest).versions({ ...scope, agent_id: '' }, signal);

  await agentResourcesAPI(fakeRequest, scope).list({}, signal);
  await agentResourceOperationsAPI(fakeRequest, 'harness-1', scope).usage(1, undefined, signal);
  await readResourceInventory(fakeRequest, scope, signal);
  await requestResourcePreview(fakeRequest, { workspace: scope.workspace_id, project: scope.project_id, agent: 'summary' }, {
    agent_revision: 1, assignment_revision: 1,
  }, signal);
  const policyProjects = await readPolicyProjects(fakeRequest, signal);
  assert.equal(policyProjects[0]?.workspace_id, 'ws-notes');
  await projectResourcePolicyAPI(fakeRequest, scope).list({}, signal);

  await rudyChatAPI(fakeRequest).read(scope, undefined, signal);
  await rudyGatewayAPI(fakeRequest).read(signal);
  await rudyHistoryAPI(fakeRequest, scope.workspace_id).list(undefined, signal);
  await rudySandboxAPI(fakeRequest, scope, 'harness-1').runs(signal);

  const paths = seen.map(item => item.path);
  assert.ok(paths.every(p => !p.startsWith('/workbench')));
  assert.ok(paths.includes('/workspaces/ws-notes/projects/pr-notes'));
  assert.ok(paths.includes('/workspaces/ws-notes/api-keys'));
  assert.ok(paths.includes('/workspaces/ws-notes/projects/pr-notes/status'));
  assert.ok(paths.includes('/providers'));
  assert.ok(paths.includes('/workspaces/ws-notes/provider-grants'));
  assert.ok(paths.includes('/workspaces/ws-notes/projects/pr-notes/publication/revisions'));
  assert.ok(paths.includes('/workspaces/ws-notes/projects/pr-notes/agent-resources'));
  assert.ok(paths.includes('/workspaces/ws-notes/projects/pr-notes/agent-resources/harness-1/usage?limit=12&revision=1'));
  assert.ok(paths.includes('/workspaces/ws-notes/projects/pr-notes/agents/summary/agent-resources/preview'));
  assert.ok(paths.includes('/workspaces/ws-notes/projects/pr-notes/effective-agent-resources'));
  assert.ok(paths.includes('/rudy/chat?workspace_id=ws-notes&project_id=pr-notes'));
  assert.ok(paths.includes('/rudy/gateway'));
  assert.ok(paths.includes('/workspaces/ws-notes/rudy/conversations'));
  assert.ok(paths.includes('/workspaces/ws-notes/projects/pr-notes/agent-resources/harness-1/sandbox/runs'));
});

test('政策覆寫與緊急停用保留同名 Project 各自的 Workspace', async () => {
  const notes = { workspace_id: 'ws-notes', project_id: 'shared' };
  const records = { workspace_id: 'ws-records', project_id: 'shared' };
  const baseline: PolicyRules = { baseline: { state: 'blocked' }, project_overrides: [], clear_emergency_disable_ids: [] };
  const draft: PolicyRules = {
    ...baseline, project_overrides: [
      { ...notes, rule: { state: 'default_on', resource_revision: 1 } },
      { ...records, rule: { state: 'required', resource_revision: 2 } },
    ],
  };
  const changes = changedPolicyScope(baseline, draft);
  assert.deepEqual([...changes.candidate.values()], draft.project_overrides);
  assert.equal(changes.ids.length, 2);

  const request: AdminRequest = async <T,>(path: string, init?: RequestInit): Promise<T> => {
    assert.equal(path, '/agent-resources/harness-1/policy/emergency-disable');
    assert.deepEqual(JSON.parse(String(init?.body)).scope, { kind: 'projects', projects: [notes, records] });
    return {} as T;
  };
  await resourcePolicyAPI(request, 'harness-1').emergency({ kind: 'projects', projects: [notes, records] }, 'contain', 'unique');
});

test('公司 Agent 試跑以 Project 發布版本及目標取得預估', async () => {
  const request: AdminRequest = async <T,>(path: string, init?: RequestInit): Promise<T> => {
    assert.equal(path, '/workspaces/ws-notes/projects/pr-notes/publication/agents/summary/evaluation/quotes');
    assert.deepEqual(JSON.parse(String(init?.body)), {
      suite_revision: 1, baseline: { revision: 2 }, candidate: { draft_id: 'draft', draft_version: 1 },
      workbench_target: { type: 'agent', id: 'summary' },
    });
    return {} as T;
  };
  const api = evaluationAPI(request).forScope('summary', {
    workspace_id: 'ws-notes', project_id: 'pr-notes', workspace_name: 'Notes', project_name: 'Summary', can_run: true,
  });
  await api.quote(1, { revision: 2 }, { draft_id: 'draft', draft_version: 1 });
});

test('single-track UI components render without legacy role selectors or /workbench routes', () => {
  const prevWindow = globalThis.window;
  (globalThis as unknown as { window: { location: { hash: string; search: string } } }).window = {
    location: { hash: '#scope', search: '' },
  };
  try {
    const stubConnection = { request: async () => ({}) } as unknown as AdminConnection;
    const loginHtml = renderToStaticMarkup(<LoginForm client={stubConnection} onAuthenticated={() => {}} />);
    assert.doesNotMatch(loginHtml, /platform_admin|project_admin/);
    assert.match(loginHtml, /name="token"/);
    assert.match(loginHtml, /name="reason"/);

    const session = fixtureSession('pw01-owner');
    const stubClient = adminResources(async () => ({}) as never);
    const enterprise = gatewayEnterprise(stubClient, stubClient.request);
    const projectsHtml = renderToStaticMarkup(<ProjectsPage client={stubClient} session={session} scope={{ workspace_id: 'ws-notes' }} />);
    assert.match(projectsHtml, /Projects · ws-notes/);
    assert.match(projectsHtml, /新增 Project/);
    assert.match(projectsHtml, /新增 Workspace/);

    const project = scopeFixture.projects[0];
    const projectHtml = renderToStaticMarkup(
      <ProjectPage
        client={stubClient}
        resources={enterprise}
        route={{
          page: 'projects', id: project.id, detail: 'tasks', isEntry: false, notFound: false,
          scope: { workspace_id: project.workspace_id, project_id: project.id }, query: new URLSearchParams('workspace_id=ws-notes'),
        }}
        scope={{ workspace_id: project.workspace_id, project_id: project.id }}
        session={session}
        onAccessLost={() => {}}
      />,
    );
    assert.ok(projectHtml.includes(`href="#api-keys?workspace_id=${project.workspace_id}&amp;project_id=${project.id}"`));
    assert.ok(projectHtml.includes(`href="#projects/${project.id}/rehearsal?workspace_id=${project.workspace_id}"`));
    assert.doesNotMatch(projectHtml, /#workbench/);

    const nodesHtml = renderToStaticMarkup(
      <ProjectNodeAvailability embedded request={stubClient.request} scope={{ workspace_id: project.workspace_id, project_id: project.id }} />,
    );
    assert.match(nodesHtml, /節點席位/);
  } finally {
    globalThis.window = prevWindow;
  }
});
