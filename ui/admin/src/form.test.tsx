import test from 'node:test';
import { rules } from './action-rules';
import type { Client } from './api';
import assert from 'node:assert/strict';
import { renderToStaticMarkup } from 'react-dom/server';
import { FormFields } from './form';
import { parseForm } from './form-read';
import { isNullable, primaryType } from './form-schema';
import { ResourceSelect } from './components/ResourceSelect';

test('primaryType and isNullable handle OpenAPI 3.1 type arrays and $ref unions', () => {
  assert.equal(primaryType(['boolean', 'null']), 'boolean');
  assert.equal(primaryType(['integer', 'null']), 'integer');
  assert.equal(primaryType(['string', 'null']), 'string');
  assert.equal(primaryType('object'), 'object');

  assert.equal(isNullable({ type: ['boolean', 'null'] }), true);
  assert.equal(isNullable({ $ref: '#/components/schemas/NullableTimestamp' }), true);
  assert.equal(isNullable({ anyOf: [{ type: 'string' }, { type: 'null' }] }), true);
  assert.equal(isNullable({ type: 'boolean' }), false);
});

test('FormFields renders OpenAPI 3.1 nullable union fields with clear toggles', () => {
  const html = renderToStaticMarkup(
    <FormFields
      id="updateUpstreamAgent"
      initial={{ agentId: 'agt_1', expectedRevision: 2, enabled: true }}
    />,
  );
  assert.match(html, /name="body\.enabled"/);
  assert.match(html, /name="body\.enabled\.clear"/);
  assert.match(html, /type="password"[^>]*name="body\.credential"/);
  assert.match(html, /name="body\.credential\.clear"/);

  const projHtml = renderToStaticMarkup(
    <FormFields id="createProject" initial={{ workspaceId: 'ws_1', limits: {} }} />,
  );
  assert.match(projHtml, /type="number"[^>]*name="body\.limits\.rateLimitRps"/);
  assert.match(projHtml, /type="number"[^>]*name="body\.limits\.maxConcurrency"/);
  assert.doesNotMatch(projHtml, /\.clear"/, '新增時沒有可清除的既有值');
});

test('parseForm handles nullable boolean, integer and explicit clear on updateUpstreamAgent & create/updateProject', () => {
  const keepData = new FormData();
  keepData.set('workspaceId', 'ws_1');
  keepData.set('projectId', 'prj_1');
  keepData.set('agentId', 'agt_1');
  keepData.set('body.expectedRevision', '4');
  keepData.set('body.enabled', 'false');
  assert.deepEqual(parseForm('updateUpstreamAgent', keepData).body, {
    expectedRevision: 4,
    enabled: false,
  });

  const clearData = new FormData();
  clearData.set('workspaceId', 'ws_1');
  clearData.set('projectId', 'prj_1');
  clearData.set('agentId', 'agt_1');
  clearData.set('body.expectedRevision', '4');
  clearData.set('body.credential.clear', 'on');
  clearData.set('body.enabled.clear', 'on');
  assert.deepEqual(parseForm('updateUpstreamAgent', clearData).body, {
    expectedRevision: 4,
    credential: null,
    enabled: null,
  });

  const limitsData = new FormData();
  limitsData.set('workspaceId', 'ws_1');
  limitsData.set('body.name', 'alpha');
  limitsData.set('body.limits', 'on');
  limitsData.set('body.limits.maxConcurrency', '0');
  limitsData.set('body.limits.rateLimitRps.clear', 'on');
  assert.deepEqual(parseForm('createProject', limitsData).body, {
    name: 'alpha',
    limits: {
      maxConcurrency: 0,
      rateLimitRps: null,
    },
  });

  const patchProjectData = new FormData();
  patchProjectData.set('workspaceId', 'ws_1');
  patchProjectData.set('projectId', 'prj_1');
  patchProjectData.set('body.slug.clear', 'on');
  patchProjectData.set('body.background.clear', 'on');
  assert.deepEqual(parseForm('updateProject', patchProjectData).body, {
    slug: null,
    background: null,
  });

  // Unchecked ["boolean", "null"] with empty selection omits enabled; non-nullable credential clear emits "".
  const omittedEnabledData = new FormData();
  omittedEnabledData.set('workspaceId', 'ws_1');
  omittedEnabledData.set('projectId', 'prj_1');
  omittedEnabledData.set('agentId', 'agt_1');
  omittedEnabledData.set('body.expectedRevision', '5');
  omittedEnabledData.set('body.enabled', '');
  const omittedBody = parseForm('updateUpstreamAgent', omittedEnabledData).body as Record<string, unknown>;
  assert.equal('enabled' in omittedBody, false);
  assert.deepEqual(omittedBody, { expectedRevision: 5 });

  const createClearCred = new FormData();
  createClearCred.set('workspaceId', 'ws_1');
  createClearCred.set('projectId', 'prj_1');
  createClearCred.set('body.alias', 'a1');
  createClearCred.set('body.name', 'Agent 1');
  createClearCred.set('body.connectionMode', 'outbound');
  createClearCred.set('body.role', 'worker');
  createClearCred.set('body.credential.clear', 'on');
  assert.equal(
    (parseForm('createUpstreamAgent', createClearCred).body as Record<string, unknown>).credential,
    '',
  );
});

test('ResourceSelect renders multi-select options and parseForm reads multiple selected agentIds', () => {
  const html = renderToStaticMarkup(
    <ResourceSelect
      kind="upstreamAgents"
      name="body.agentIds"
      multiple
      defaultValue={['agt_1']}
      options={[
        { id: 'agt_1', label: '摘要工班（summary · outbound/worker · online）' },
        { id: 'agt_2', label: '審核工班（review · direct/worker · online）' },
      ]}
    />,
  );
  assert.match(html, /type="hidden" name="body\.agentIds" value="agt_1"/);
  assert.doesNotMatch(html, /type="hidden"[^>]*value="agt_2"/);
  assert.match(html, /摘要工班/);
  assert.match(html, /審核工班/);

  const groupData = new FormData();
  groupData.set('workspaceId', 'ws_1');
  groupData.set('projectId', 'prj_1');
  groupData.set('body.alias', 'writers');
  groupData.set('body.name', '寫作群組');
  groupData.append('body.agentIds', 'agt_1');
  groupData.append('body.agentIds', 'agt_2');
  assert.deepEqual(parseForm('createAgentGroup', groupData).body, {
    alias: 'writers',
    name: '寫作群組',
    agentIds: ['agt_1', 'agt_2'],
  });
});

test('forms hide version and identity fields, and never let fixed values be edited', () => {
  const html = renderToStaticMarkup(
    <FormFields id="requestReleaseReview" initial={{ workspaceId: 'ws', projectId: 'p', targetId: 'agt_1', targetType: 'upstreamAgent', revision: 3, action: 'publish' }} />,
  );
  for (const name of ['workspaceId', 'projectId', 'body.targetId', 'body.targetType', 'body.revision'])
    assert.match(html, new RegExp(`<input type="hidden" name="${name.replace('.', '\\.')}"`));
  assert.match(html, /<textarea[^>]*name="body\.reason"/);

  const archive = new FormData();
  archive.set('workspaceId', 'ws');
  archive.set('projectId', 'p');
  archive.set('body.status', 'active');
  archive.set('body.reason', '結束合作');
  assert.deepEqual(parseForm('putConsumerProjectStatus', archive).body, { reason: '結束合作', status: 'archived' });
});

test('local date input is sent as UTC and round-trips into the form', () => {
  const data = new FormData();
  const local = '2027-01-02T03:04';
  data.set('body.name', 'n');
  data.set('body.expiresAt', local);
  const body = parseForm('issueWorkspaceKey', data).body as Record<string, unknown>;
  assert.equal(body.expiresAt, new Date(local).toISOString());
  const html = renderToStaticMarkup(<FormFields id="issueWorkspaceKey" initial={{ expiresAt: body.expiresAt }} />);
  assert.match(html, /type="datetime-local"[^>]*value="2027-01-02T03:04"/);
});

test('required lists report the field that is missing', () => {
  const group = new FormData();
  group.set('body.expectedRevision', '1');
  assert.throws(() => parseForm('updateAgentGroup', group), /成員 Agent.*至少要有 1 項/);
});

test('money is entered in currency units and sent in micros', () => {
  const html = renderToStaticMarkup(<FormFields id="putCostBudget" initial={{ limitMicros: '1250000', expectedVersion: 3 }} />);
  assert.match(html, /name="body\.limitMicros"[^>]*value="1\.25"/);
  assert.match(html, /type="hidden" name="body\.expectedVersion" value="3"/);
  const data = new FormData();
  data.set('body.limitMicros', '0.29');
  assert.equal((parseForm('putCostBudget', data).body as { limitMicros: string }).limitMicros, '290000');
});

test('a cost budget keeps one version per period and currency', () => {
  const budgets = [{ period: 'month', currency: 'TWD', version: 4 }];
  const finish = (period: string) => {
    const request = { values: { currency: 'TWD' }, body: { period, expectedVersion: 4 } };
    rules.putCostBudget?.finish?.(request, { budgets }, {} as Client);
    return request.body.expectedVersion;
  };
  assert.equal(finish('month'), 4);
  assert.equal(finish('day'), 0);
});

test('an event subscription picks its project once', () => {
  const fresh = renderToStaticMarkup(<FormFields id="putConsumerEventSubscription" initial={{}} />);
  assert.match(fresh, /<select name="body\.projectId" required=""/);
  const existing = renderToStaticMarkup(
    <FormFields id="putConsumerEventSubscription" initial={{ id: 's1', workspaceId: 'w', projectId: 'p' }} />,
  );
  assert.match(existing, /type="hidden" name="body\.projectId" value="p"/);
  assert.doesNotMatch(existing, /projectId\.clear/);
});
