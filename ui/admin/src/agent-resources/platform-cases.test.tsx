import assert from 'node:assert/strict';
import test from 'node:test';
import { renderToStaticMarkup } from 'react-dom/server';
import type { PlatformAcceptanceCase, PolicyRules } from '../agent-resource-policy/api';
import { PlatformCaseEditor, platformCaseAvailability, platformCaseChanges, readPlatformCases, writePlatformCases } from '../agent-resource-policy/platform-cases';
import { PlatformCaseDiff } from '../agent-resource-policy/reviews';
import { describeResourceError, resourceProblemText } from './agent-resources-api';
import { AdminError } from '../api';
import { PlatformCaseMountLinks, platformCaseProblem, platformEvidenceHref } from './platform-case-links';
import { platformCaseAt, platformCasePosition } from './platform-case-problems';
import { RudyPlatformComparison } from '../rudy/rudy-resource-evidence';
import type { PlatformCaseResults, ResourceComparison } from '../rudy/rudy-sandbox-api';

const example: PlatformAcceptanceCase = {
  case_id: 'handoff',
  title: '合成摘要',
  input: { prompt: '整理合成文件', metadata: { example: true } },
  assertions: [{ kind: 'output_contains', expected: ' 範例\n摘要 ' }, { kind: 'output_equals', expected: '合成摘要' }],
};

function policy(platform_cases?: PlatformAcceptanceCase[]): PolicyRules {
  return {
    baseline: { state: 'optional' },
    project_overrides: [{ workspace_id: 'notes', project_id: 'summary', rule: { state: 'required' } }],
    clear_emergency_disable_ids: [],
    platform_cases,
  };
}

test('平台案例編輯支援強制基準或 Project 例外，移除最後一案時省略案例集', () => {
  const requiredBaseline = { ...policy(), baseline: { state: 'required' } as const, project_overrides: [] };
  assert.equal(platformCaseAvailability('harness', requiredBaseline), undefined);
  assert.equal(platformCaseAvailability('harness', policy()), undefined);
  const unavailable = platformCaseAvailability('harness', { ...policy(), project_overrides: [] });
  assert.match(unavailable ?? '', /強制啟用/);
  const hidden = renderToStaticMarkup(<PlatformCaseEditor cases={readPlatformCases([example])}
    onChange={() => {}} unavailable={platformCaseAvailability('skill', requiredBaseline)} />);
  assert.match(hidden, /只適用於 Harness/);
  assert.doesNotMatch(hidden, /新增平台驗收案例|合成輸入/);
  assert.deepEqual(writePlatformCases(readPlatformCases([example])), [example]);
  assert.equal(writePlatformCases([]), undefined);
  const [row] = readPlatformCases([example]);
  for (const token of ['9007199254740993', '1e400', '1e-400', '0.10000000000000001', '-0']) {
    assert.throws(() => writePlatformCases([{ ...row, input: '{"values":[' + token + ']}' }]), /無法無損/);
  }
  assert.deepEqual(writePlatformCases([{ ...row, input: '{"1e400":["9007199254740993",1.2300e2]}' }])?.[0].input,
    { '1e400': ['9007199254740993', 123] });
});

test('平台案例檢核識別碼、合成 JSON、斷言格式與 Gateway 大小上限', () => {
  const [row] = readPlatformCases([example]);
  assert.throws(() => writePlatformCases([row, { ...row, key: 1 }]), /不重複/);
  assert.throws(() => writePlatformCases([{ ...row, case_id: '/invalid' }]), /案例 ID/);
  assert.throws(() => writePlatformCases(Array.from({ length: 11 }, (_, key) => ({ ...row, key }))), /最多 10/);
  for (const input of ['{', '[]', 'null', 'true']) {
    assert.throws(() => writePlatformCases([{ ...row, input }]), /JSON 物件/);
  }
  assert.throws(() => writePlatformCases([{ ...row, input: JSON.stringify({ prompt: '測'.repeat(6000) }) }]), /16 KiB/);
  assert.throws(() => writePlatformCases([{ ...row, title: '測'.repeat(86) }]), /256 位元組/);
  assert.throws(() => writePlatformCases([{ ...row, assertions: [] }]), /1 至 16/);
  assert.throws(() => writePlatformCases([{ ...row, assertions: Array(17).fill(row.assertions[0]) }]), /1 至 16/);
  assert.throws(() => writePlatformCases([{ ...row, assertions: [{ key: 0, kind: 'output_equals', expected: '測'.repeat(683) }] }]), /2048 位元組/);
  assert.throws(() => writePlatformCases([{ ...row, assertions: [{ key: 0, kind: 'output_contains', expected: '\0' }] }]), /斷言/);
});

test('具名覆核可讀取新增、修改及移除的平台案例差異', () => {
  const removed = { ...example, case_id: 'removed' };
  const added = { ...example, case_id: 'added' };
  const changed = { ...example, title: '合成案例摘要已調整' };
  const diff = platformCaseChanges(policy([example, removed]), policy([changed, added]));
  assert.deepEqual(diff.map(change => change.id), ['handoff', 'removed', 'added']);
  const markup = renderToStaticMarkup(<PlatformCaseDiff changes={diff} />);
  assert.match(markup, /調整案例/);
  assert.match(markup, /合成案例摘要已調整/);
  assert.match(markup, /已移除此案例/);
  assert.match(markup, /新增案例/);
});

const suites: PlatformCaseResults[] = [{
  platform_policy: { resource_id: 'required-harness', revision: 3 },
  harness_revision: 4,
  required: true,
  cases: [
    { case_id: 'same-id', title: '第一項', candidate: { status: 'passed' } },
    { case_id: 'handoff', title: '合成案例轉接', candidate: { status: 'failed' } },
  ],
}];

test('預檢與 409 都可解析平台案例位置並產生試跑連結', () => {
  const scope = { project_id: 'summary', workspace_id: 'notes' };
  const blocker = { code: 'platform_cases_failed', field: '/platform_cases/0/cases/1' };
  const found = platformCaseAt(suites, blocker.field);
  assert.deepEqual(found?.item, suites[0].cases[1]);
  assert.match(resourceProblemText(blocker, suites), /^合成案例轉接（handoff）.*未通過/);
  const failure = new AdminError(409, 'platform_cases_required', { field: blocker.field });
  assert.deepEqual(platformCaseProblem(failure), { code: 'platform_cases_required', field: blocker.field });
  assert.match(describeResourceError(failure), /第 1 組平台驗收案例的第 2 項.*缺少/);
  assert.equal(platformCasePosition('/platform_cases/0/cases/-1'), undefined);
  assert.equal(platformCaseAt(suites, '/platform_cases/9/cases/0'), undefined);

  const target = (href: string) => new URLSearchParams(href.split('?')[1]);
  const match = target(platformEvidenceHref(scope, 'project-skill', { match: found, field: blocker.field }));
  assert.equal(match.get('platform_policy'), 'required-harness');
  assert.equal(match.get('platform_policy_revision'), '3');
  assert.equal(match.get('platform_case_id'), 'handoff');
  assert.equal(match.get('platform_case_field'), null);
  const mount = target(platformEvidenceHref(scope, 'project-skill', { field: blocker.field, revision: 2 }));
  assert.equal(mount.get('platform_case_field'), blocker.field);
  assert.equal(mount.get('sandbox_revision'), '2');
});

test('掛載錯誤以資源、政策版號和案例 ID 產生單一證據連結', () => {
  const scope = { project_id: 'summary', workspace_id: 'notes' };
  const refs = [{ resource_id: 'unrelated-skill', revision: 1 }];
  const details = {
    field: '/customization/agent_resources/project_skill_refs/1',
    platform_case: {
      resource: { resource_id: 'project-skill', revision: 2 },
      platform_policy: { resource_id: 'required-harness', revision: 3 },
      case_ids: ['same-id', 'handoff'],
    },
  };
  const problem = platformCaseProblem(new AdminError(409, 'platform_cases_failed', details));
  assert.deepEqual(problem, { code: 'platform_cases_failed', ...details });
  const markup = renderToStaticMarkup(<PlatformCaseMountLinks scope={scope} refs={refs} problem={problem!} />);
  const href = markup.match(/href="([^"]+)"/)?.[1]?.replaceAll('&amp;', '&');
  assert.ok(href);
  const query = new URLSearchParams(href.split('?')[1]);
  assert.equal(query.get('resource_id'), 'project-skill');
  assert.equal(query.get('sandbox_revision'), '2');
  assert.equal(query.get('platform_policy'), 'required-harness');
  assert.equal(query.get('platform_policy_revision'), '3');
  assert.equal(query.get('platform_case_ids'), 'same-id,handoff');
  assert.match(markup, /same-id、handoff/);
  assert.doesNotMatch(markup, /unrelated-skill|資源庫選擇資源/);

  const fallback = renderToStaticMarkup(<PlatformCaseMountLinks scope={scope} refs={refs} problem={{ field: '/resources' }} />);
  assert.match(fallback, /resource_id=unrelated-skill/);
  assert.match(fallback, /資源庫選擇資源/);
});

test('掛載證據標示指定政策版號下的所有待處理案例', () => {
  const comparison: ResourceComparison = {
    plan: null,
    draft_version: 2,
    baseline_revision: 1,
    baseline_sha256: 'synthetic',
    cases: [],
    platform_cases: [{ ...suites[0], platform_policy: { resource_id: 'required-harness', revision: 4 } }, ...suites],
  };
  const markup = renderToStaticMarkup(<RudyPlatformComparison comparison={comparison} active draftAvailable
    focus={{ policy: 'required-harness', policyRevision: 3, revision: 1, caseIds: ['same-id', 'handoff'] }}
    href={() => '#sandbox'} releaseHref="#resource"
    prepare={async () => { throw new Error('unexpected preparation'); }} />);
  assert.equal(markup.match(/class="admin-row-selected"/g)?.length, 2);
  assert.equal(markup.match(/tabindex="-1" class="admin-row-selected"/g)?.length, 1);
  assert.match(markup, /v3[\s\S]*admin-row-selected[^>]*><th[^>]*>第一項[\s\S]*admin-row-selected[^>]*><th[^>]*>合成案例轉接/);
});

test('證據頁按發布預檢的必要案例集定位，不受可先行試跑案例集影響', () => {
  const comparison: ResourceComparison = {
    plan: null,
    draft_version: 2,
    baseline_revision: 1,
    cases: [{ case_id: 'handoff', title: 'Project 同名識別碼', candidate: { status: 'passed' } }],
    platform_cases: [{ ...suites[0], required: false, platform_policy: { resource_id: 'optional-harness', revision: 1 } }, ...suites],
  };
  const markup = renderToStaticMarkup(<RudyPlatformComparison comparison={comparison} active draftAvailable
    focus={{ field: '/platform_cases/0/cases/1' }} href={() => '#sandbox'} releaseHref="#resource"
    prepare={async () => { throw new Error('unexpected preparation'); }} />);
  assert.equal(markup.match(/tabindex="-1" class="admin-row-selected"/g)?.length, 1);
  assert.match(markup, /tabindex="-1" class="admin-row-selected"[^>]*><th[^>]*>合成案例轉接/);
  assert.match(markup, /平台政策.*required-harness.*Harness v4/);
  assert.match(markup, /發布必要/);
  assert.match(markup, /可先行試跑/);
  assert.doesNotMatch(markup, /Project 同名識別碼|預檢選取的平台案例/);
});
