import { useState } from 'react';
import type { Fields, Operation } from './api';
import { routes, schemas } from './generated/admin-routes';

interface Schema {
  $ref?: string;
  type?: string | string[];
  properties?: Record<string, Schema>;
  required?: string[];
  items?: Schema;
  enum?: unknown[];
  const?: unknown;
  anyOf?: Schema[];
  oneOf?: Schema[];
  description?: string;
  format?: string;
  minimum?: number;
  maximum?: number;
  minLength?: number;
  maxLength?: number;
  minItems?: number;
  writeOnly?: boolean;
}
type Route = {
  body?: Schema;
  parameters: { name: string; required: boolean; schema: Schema; location: string }[];
};
const dictionary: Record<string, string> = {
  name: '名稱',
  id: '識別碼',
  alias: '發布別名',
  reason: '原因',
  revision: '版本',
  expectedRevision: '預期版本',
  enabled: '啟用',
  available: '可用',
  status: '狀態',
  description: '說明',
  kind: '類型',
  environment: '環境',
  agentIds: '成員 Agent',
  targetType: '目標類型',
  targetId: '目標 ID',
  action: '操作',
  requestedBy: '送審人',
  request: '覆核內容',
  workspaceId: '工作區 ID',
  projectId: '專案 ID',
  nodeId: '節點 ID',
  modelId: '模型 ID',
  cardUrl: '上游 Agent Card 網址',
  availableSlots: '可用槽位',
  capacity: '總容量',
  lastHeartbeatAt: '最近心跳',
  settings: '設定',
  textBody: '技能內容',
  draft: '草稿',
  latestRevision: '最新版本',
  changeReasonCode: '變更原因代碼',
  requiredTools: '必要工具',
  expectedDraftVersion: '預期草稿版本',
  preflightId: '預檢 ID',
  baseRevision: '基礎版本',
  grants: '專案授權',
  actions: '允許操作',
  targets: '發布目標',
  createSubproject: '允許建立子專案',
  owner: '持有人',
  owningTeam: '負責團隊',
  expiresAt: '到期時間',
  maskedKey: '遮罩 Key',
  background: '專案背景',
  limits: '限制',
  policy: '政策',
  eventTypes: '事件類型',
  url: '接收網址',
  currency: '幣別',
  period: '週期',
  at: '時間',
  outcome: '結果',
  userId: '使用者',
  estimatedCostMicros: '預估成本（微單位）',
  accessClient: '用戶端 ID',
  credential: '憑證',
  lineage: 'Key 譜系 ID',
};
export const label = (name: string) => dictionary[name] ?? name;
function resolve(schema: Schema): Schema {
  if (schema.$ref) return resolve(schemas[schema.$ref.split('/').pop() as keyof typeof schemas] as Schema);
  const choice = (schema.anyOf ?? schema.oneOf)?.find((s) => s.type !== 'null');
  return choice && !schema.properties ? resolve(choice) : schema;
}

function ObjectList({
  name,
  item,
  initial,
  required,
}: {
  name: string;
  item: Schema;
  initial: Fields[];
  required: boolean;
}) {
  const [rows, setRows] = useState(() => initial.map((value, i) => ({ value, key: String(i) })));
  return (
    <fieldset>
      <legend>{label(name.split('.').pop()!)}</legend>
      {rows.map(({ value, key }, i) => (
        <div key={key}>
          <input type="hidden" name={name} value={i} />
          <Field name={name + '.' + i} schema={item} initial={value} required />
          <button type="button" onClick={() => setRows(rows.filter((r) => r.key !== key))}>
            移除第 {i + 1} 筆
          </button>
        </div>
      ))}
      {!required && !rows.length && (
        <label>
          <input type="checkbox" name={name + '.clear'} />
          清空所有項目
        </label>
      )}
      <button type="button" onClick={() => setRows([...rows, { value: {}, key: crypto.randomUUID() }])}>
        新增一筆
      </button>
    </fieldset>
  );
}

function Field({
  name,
  schema,
  initial,
  required,
  locked,
}: {
  name: string;
  schema: Schema;
  initial?: unknown;
  required: boolean;
  locked?: boolean;
}) {
  const [active, setActive] = useState(required || initial != null);
  const s = resolve(schema);
  const title = label(name.split('.').pop()!);
  const children = Object.entries(s.properties ?? {});
  const value = String(s.const ?? initial ?? '');
  const shared = {
    name,
    defaultValue: value,
    required,
    readOnly: locked,
    title: schema.description ?? s.description,
  };
  if (locked || s.const != null)
    return (
      <label>
        {title}
        <input {...shared} readOnly />
      </label>
    );
  if (s.type === 'object' && children.length)
    return (
      <fieldset>
        <legend>
          {required ? (
            title
          ) : (
            <label>
              <input
                type="checkbox"
                name={name}
                checked={active}
                onChange={(e) => setActive(e.target.checked)}
              />{' '}
              {title}
            </label>
          )}
        </legend>
        {active &&
          children.map(([key, child]) => (
            <Field
              key={key}
              name={name + '.' + key}
              schema={child}
              initial={(initial as Fields)?.[key]}
              required={!!s.required?.includes(key)}
            />
          ))}
      </fieldset>
    );
  const item = s.items && resolve(s.items);
  if (item?.type === 'object')
    return <ObjectList name={name} item={item} initial={(initial ?? []) as Fields[]} required={required} />;
  const choices = s.enum ?? (s.type === 'boolean' ? [true, false] : undefined);
  return (
    <label>
      {title}
      {required && ' *'}
      {choices ? (
        <select name={name} required={required} defaultValue={value}>
          <option value="">請選擇</option>
          {choices.map((v) => (
            <option key={String(v)} value={String(v)}>
              {v === true ? '是' : v === false ? '否' : String(v)}
            </option>
          ))}
        </select>
      ) : item?.enum ? (
        <select name={name} multiple defaultValue={(initial ?? []) as string[]} required={!!s.minItems}>
          {item.enum.map((v) => (
            <option key={String(v)}>{String(v)}</option>
          ))}
        </select>
      ) : item || name.endsWith('textBody') || name.endsWith('background') ? (
        <textarea
          name={name}
          rows={3}
          required={item ? !!s.minItems : required}
          placeholder={item ? '每行一項' : undefined}
          defaultValue={item ? (initial as string[])?.join('\n') : value}
        />
      ) : (
        <input
          {...shared}
          min={s.minimum}
          max={s.maximum}
          minLength={s.minLength}
          maxLength={s.maxLength}
          placeholder={s.format === 'date-time' ? 'YYYY-MM-DDThh:mm:ssZ' : undefined}
          type={
            s.type === 'integer'
              ? 'number'
              : s.writeOnly || name.endsWith('credential')
                ? 'password'
                : s.format === 'uri'
                  ? 'url'
                  : 'text'
          }
        />
      )}
    </label>
  );
}

function read(data: FormData, name: string, schema: Schema, required: boolean): unknown {
  const s = resolve(schema);
  if (s.const != null) return s.const;
  if (s.type === 'object') {
    if (!required && !data.has(name)) return;
    const result: Fields = {};
    for (const [key, child] of Object.entries(s.properties ?? {})) {
      const v = read(data, name + '.' + key, child, !!s.required?.includes(key));
      if (v !== undefined) result[key] = v;
    }
    return result;
  }
  const raw = String(data.get(name) ?? '');
  if (s.items) {
    const item = resolve(s.items);
    if (!required && !raw && !data.has(name + '.clear')) return;
    if (s.minItems && data.getAll(name).filter(Boolean).length < s.minItems)
      throw Error(label(name) + ' 項目不足');
    if (item.enum) return data.getAll(name);
    if (item.type === 'object') return data.getAll(name).map((i) => read(data, name + '.' + i, item, true));
    return raw
      .split('\n')
      .map((v) => v.trim())
      .filter(Boolean);
  }
  if (!required && !raw) return;
  if (s.type === 'integer' || s.type === 'number') return Number(raw);
  if (s.type === 'boolean') return raw === 'true';
  return raw;
}

export function parseForm(id: Operation, data: FormData) {
  const route: Route = routes[id];
  const values: Fields = {};
  for (const p of route.parameters) values[p.name] = read(data, p.name, p.schema, p.required);
  return { values, body: route.body && read(data, 'body', route.body, true) };
}

export function FormFields({ id, initial }: { id: Operation; initial: Fields }) {
  const route: Route = routes[id];
  const [key] = useState(() => crypto.randomUUID());
  const body = route.body && resolve(route.body);
  return (
    <>
      {route.parameters.map((p) => (
        <Field
          key={p.name}
          {...p}
          initial={initial[p.name]}
          locked={p.location === 'path' && !!initial[p.name]}
        />
      ))}
      {Object.entries(body?.properties ?? {}).map(([name, schema]) => (
        <Field
          key={name}
          schema={schema}
          name={'body.' + name}
          required={!!body?.required?.includes(name)}
          locked={
            initial[name] != null &&
            ['targetType', 'targetId', 'revision', 'expectedRevision', 'kind'].includes(name)
          }
          initial={name === 'idempotencyKey' ? key : initial[name]}
        />
      ))}
    </>
  );
}
