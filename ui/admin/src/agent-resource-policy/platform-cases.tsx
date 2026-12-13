import { Button, Field } from '@agent-gateway/ui';
import { idHint, identifier, isIdentifier, TextAreaField, TextField } from '../components';
import type { ResourceKind } from '../agent-resources/agent-resources-api';
import { configValueJSON } from '../agent-resources/agent-resource-config';
import type { PlatformAcceptanceCase, PolicyRule, PolicyRules } from './api';

const maxCases = 10;
const maxAssertions = 16;
const encoder = new TextEncoder();
const assertionLabels = { output_contains: '輸出包含', output_equals: '輸出等於' };

type AssertionFields = PlatformAcceptanceCase['assertions'][number] & { key: number };
export type PlatformCaseFields = Omit<PlatformAcceptanceCase, 'input' | 'assertions'> & {
  key: number;
  input: string;
  assertions: AssertionFields[];
};

export function platformCaseAvailability(kind: ResourceKind, rules: {
  baseline: Pick<PolicyRule, 'state'>;
  project_overrides: { rule: Pick<PolicyRule, 'state'> }[];
}) {
  if (kind !== 'harness') return '平台驗收案例只適用於 Harness。';
  if (rules.baseline.state !== 'required' && !rules.project_overrides.some(({ rule }) => rule.state === 'required')) {
    return '請將平台基準或至少一個 Project 例外設為「強制啟用」，以設定平台驗收案例。';
  }
  return undefined;
}

export function readPlatformCases(cases: PlatformAcceptanceCase[] = []): PlatformCaseFields[] {
  return cases.map((item, key) => ({ ...item, key, input: JSON.stringify(item.input, null, 2),
    assertions: item.assertions.map((assertion, index) => ({ ...assertion, key: index })),
  }));
}

function validLabel(value: string, bytes: number) {
  return /[^\p{White_Space}]/u.test(value) && !value.includes('\0') && encoder.encode(value).length <= bytes;
}

// Compare decimal values across the same parse/stringify round trip used by the request.
function decimalKey(token: string) {
  const [mantissa, exponent = '0'] = token.toLowerCase().split('e');
  const [integer, fraction = ''] = mantissa.replace('-', '').split('.');
  const digits = (integer + fraction).replace(/^0+/, '');
  const sign = mantissa.startsWith('-') ? '-' : '';
  if (!digits) return sign + '0';
  const coefficient = digits.replace(/0+$/, '');
  return sign + coefficient + 'e' + (Number(exponent) - fraction.length + digits.length - coefficient.length);
}

function hasLossyNumber(source: string) {
  // Consume whole JSON strings so numbers in keys and string values remain text.
  const tokens = /"(?:\\[\s\S]|[^"\\])*"|-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?/g;
  for (const [token] of source.matchAll(tokens)) {
    if (token.startsWith('"')) continue;
    const value = Number(token);
    if (!Number.isFinite(value) || decimalKey(token) !== decimalKey(String(value))) return true;
  }
  return false;
}

export function writePlatformCases(cases: PlatformCaseFields[]): PlatformAcceptanceCase[] | undefined {
  if (!cases.length) return undefined;
  if (cases.length > maxCases) throw new Error('平台驗收案例最多 10 項。');
  const ids = new Set<string>();
  return cases.map(({ case_id, title, input: source, assertions }, index) => {
    const label = `平台驗收案例第 ${index + 1} 項`;
    if (!isIdentifier(case_id) || ids.has(case_id)) throw new Error(`${label}的案例 ID 必須使用有效且不重複的代碼。`);
    ids.add(case_id);
    if (!validLabel(title, 256)) throw new Error(`${label}的標題必填，最多 256 位元組，且不可含空字元。`);
    if (hasLossyNumber(source)) throw new Error('合成輸入含無法無損儲存的數值，請修改後再儲存。');
    let input: unknown;
    try {
      input = JSON.parse(source);
    } catch {
      throw new Error(`${label}的合成輸入須是有效的 JSON 物件。`);
    }
    if (!input || typeof input !== 'object' || Array.isArray(input)) throw new Error(`${label}的合成輸入須是 JSON 物件。`);
    if (encoder.encode(JSON.stringify(input)).length > 16 * 1024) throw new Error(`${label}的合成輸入最多 16 KiB。`);
    if (!assertions.length || assertions.length > maxAssertions) throw new Error(`${label}須有 1 至 16 筆輸出斷言。`);
    return { case_id, title, input: input as Record<string, unknown>, assertions: assertions.map(({ kind, expected }, position) => {
      if (!Object.hasOwn(assertionLabels, kind) || !validLabel(expected, 2048)) {
        throw new Error(`${label}的第 ${position + 1} 筆斷言須指定輸出比對方式及預期文字，文字最多 2048 位元組且不可含空字元。`);
      }
      return { kind, expected };
    }) };
  });
}

function nextKey(items: { key: number }[]) {
  return (items.at(-1)?.key ?? -1) + 1;
}

const emptyAssertion = (key: number): AssertionFields => ({ key, kind: 'output_contains', expected: '' });

export function PlatformCaseEditor({ cases, onChange, unavailable }: {
  cases: PlatformCaseFields[]; onChange: (cases: PlatformCaseFields[]) => void; unavailable?: string;
}) {
  return <fieldset className="policy-rule-editor">
    <legend>平台驗收案例</legend>
    {unavailable ? <p className="ag-hint">{unavailable}{cases.length ? ' 儲存草稿時會移除這組案例。' : ''}</p> : <>
      <p className="ag-hint">可設定 1 至 10 項案例，每項需有 1 至 16 筆輸出斷言。請使用合成資料。{idHint}</p>
      {cases.map((item, index) => {
        const label = `平台驗收案例第 ${index + 1} 項`;
        const name = `platform-case-${item.key}`;
        const update = (change: Partial<PlatformCaseFields>) => onChange(cases.map(value =>
          value.key === item.key ? { ...value, ...change } : value));
        return <fieldset key={item.key} className="policy-rule-editor">
          <legend>{label}</legend>
          <div className="policy-fields">
            <TextField label="案例 ID" name={`${name}-id`} required {...identifier} value={item.case_id}
              onChange={event => update({ case_id: event.currentTarget.value })} />
            <TextField label="案例標題" name={`${name}-title`} required value={item.title}
              onChange={event => update({ title: event.currentTarget.value })} />
          </div>
          <TextAreaField label="合成輸入（JSON 物件）" name={`${name}-input`} rows={3} required spellCheck={false} value={item.input}
            onChange={event => update({ input: event.currentTarget.value })} />
          {item.assertions.map((assertion, position) => {
            const assertionName = `${name}-assertion-${assertion.key}`;
            return <fieldset className="policy-rule-editor" key={assertion.key}>
              <legend>輸出斷言第 {position + 1} 筆</legend>
              <div className="policy-fields">
                <Field label="比對方式">{control => <select {...control} className="ag-input admin-native-select"
                  name={`${assertionName}-kind`} value={assertion.kind} onChange={event => {
                    const kind = event.currentTarget.value as AssertionFields['kind'];
                    update({ assertions: item.assertions.map(value => value.key === assertion.key ? { ...value, kind } : value) });
                  }}>
                  {Object.entries(assertionLabels).map(([kind, text]) => <option key={kind} value={kind}>{text}</option>)}
                </select>}</Field>
                <div className="ag-actions">
                  <Button variant="quiet" disabled={item.assertions.length === 1} aria-label={`移除${label}的第 ${position + 1} 筆斷言`}
                    onClick={() => update({ assertions: item.assertions.filter(value => value.key !== assertion.key) })}>移除斷言</Button>
                </div>
              </div>
              <TextAreaField label="預期輸出文字" name={`${assertionName}-expected`} rows={2} required value={assertion.expected}
                onChange={event => {
                  const expected = event.currentTarget.value;
                  update({ assertions: item.assertions.map(value => value.key === assertion.key ? { ...value, expected } : value) });
                }} />
            </fieldset>;
          })}
          <div className="ag-actions">
            <Button disabled={item.assertions.length >= maxAssertions}
              onClick={() => update({ assertions: [...item.assertions, emptyAssertion(nextKey(item.assertions))] })}>新增輸出斷言</Button>
            <Button variant="danger-outline" aria-label={`移除${label}`}
              onClick={() => onChange(cases.filter(value => value.key !== item.key))}>移除案例</Button>
          </div>
        </fieldset>;
      })}
      <div className="ag-actions"><Button disabled={cases.length >= maxCases} onClick={() => onChange([...cases, {
        key: nextKey(cases), case_id: '', title: '', input: '{}', assertions: [emptyAssertion(0)],
      }])}>新增平台驗收案例</Button></div>
    </>}
  </fieldset>;
}

export function PlatformCaseDetails({ item }: { item: PlatformAcceptanceCase }) {
  return <div className="ag-stack">
    <div><strong>{item.title}</strong> · <code>{item.case_id}</code></div>
    <div><span className="ag-hint">合成輸入</span><pre className="resource-text">{JSON.stringify(item.input, null, 2)}</pre></div>
    <ul className="policy-issues">{item.assertions.map(({ kind, expected }, index) => <li key={index}>
      {assertionLabels[kind]} <code className="resource-preserve">{expected}</code>
    </li>)}</ul>
  </div>;
}

export function platformCaseChanges(before: PolicyRules, after: PolicyRules) {
  const previous = new Map(before.platform_cases?.map(item => [item.case_id, item]));
  const candidate = new Map(after.platform_cases?.map(item => [item.case_id, item]));
  return [...new Set([...previous.keys(), ...candidate.keys()])].flatMap(id => {
    const earlier = previous.get(id);
    const next = candidate.get(id);
    return configValueJSON(earlier) === configValueJSON(next) ? [] : [{ id, earlier, next }];
  });
}
