import test from 'node:test';
import assert from 'node:assert/strict';
import { renderToStaticMarkup } from 'react-dom/server';
import { FormFields, isNullable, parseForm, primaryType } from './form';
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
  assert.match(projHtml, /name="body\.limits\.rateLimitRps\.clear"/);
  assert.match(projHtml, /type="number"[^>]*name="body\.limits\.maxConcurrency"/);
  assert.match(projHtml, /name="body\.slug\.clear"/);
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
  assert.match(html, /multiple/);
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
