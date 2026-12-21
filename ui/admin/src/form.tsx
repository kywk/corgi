import { useState } from 'react';
import type { Client, Fields, Operation } from './api';
import { ResourceSelect, resourceKindForTarget, type ResourceKind } from './components/ResourceSelect';
import { isNullable, label, primaryType, resolve, type Schema } from './form-schema';
import { routes } from './generated/admin-routes';

export { isNullable, label, primaryType, resolve, type Schema };

type Route = {
  body?: Schema;
  parameters: { name: string; required: boolean; schema: Schema; location: string }[];
};
interface FormContext {
  workspaceId: string;
  projectId: string;
  targetType: string;
  onFieldChange: (leaf: string, value: string) => void;
}

function resourceKindForField(
  leaf: string,
  s: Schema,
  ctx?: FormContext,
): { kind: ResourceKind; multiple: boolean } | null {
  const type = primaryType(s.type);
  if (leaf === 'workspaceId' || leaf === 'sourceWorkspaceId') return { kind: 'workspaces', multiple: false };
  if (leaf === 'projectId') return { kind: 'projects', multiple: false };
  if (leaf === 'agentIds' && type === 'array') return { kind: 'upstreamAgents', multiple: true };
  if (leaf === 'agentId') return { kind: 'upstreamAgents', multiple: false };
  if (leaf === 'groupId') return { kind: 'groups', multiple: false };
  if (leaf === 'accessClient') return { kind: 'accessClients', multiple: false };
  if (leaf === 'targetId') {
    const targetKind = resourceKindForTarget(ctx?.targetType);
    if (targetKind) return { kind: targetKind, multiple: false };
  }
  return null;
}

function ObjectList({
  name,
  item,
  initial,
  required,
  client,
  ctx,
}: {
  name: string;
  item: Schema;
  initial: Fields[];
  required: boolean;
  client?: Client;
  ctx?: FormContext;
}) {
  const [rows, setRows] = useState(() => initial.map((value, i) => ({ value, key: String(i) })));
  return (
    <fieldset>
      <legend>{label(name.split('.').pop()!)}</legend>
      {rows.map(({ value, key }, i) => (
        <div key={key}>
          <input type="hidden" name={name} value={i} />
          <Field name={name + '.' + i} schema={item} initial={value} required client={client} ctx={ctx} />
          <button type="button" onClick={() => setRows(rows.filter((r) => r.key !== key))}>
            移除第 {i + 1} 筆
          </button>
        </div>
      ))}
      {!required && !rows.length && (
        <label className="clear-toggle">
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
  client,
  ctx,
}: {
  name: string;
  schema: Schema;
  initial?: unknown;
  required: boolean;
  locked?: boolean;
  client?: Client;
  ctx?: FormContext;
}) {
  const [active, setActive] = useState(required || initial != null);
  const [cleared, setCleared] = useState(false);
  const s = resolve(schema);
  const type = primaryType(s.type);
  const nullable = isNullable(schema) || isNullable(s);
  const leaf = name.split('.').pop()!;
  const title = label(leaf);
  const children = Object.entries(s.properties ?? {});
  const value = String(s.const ?? initial ?? '');
  const shared = {
    name,
    defaultValue: value,
    required: required && !cleared,
    readOnly: locked,
    disabled: cleared,
    title: schema.description ?? s.description,
  };
  if (locked || s.const != null)
    return (
      <label>
        {title}
        <input {...shared} disabled={false} readOnly />
      </label>
    );
  if (type === 'object' && children.length)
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
              client={client}
              ctx={ctx}
            />
          ))}
      </fieldset>
    );
  const item = s.items && resolve(s.items);
  const itemType = item ? primaryType(item.type) : undefined;
  if (itemType === 'object')
    return (
      <ObjectList
        name={name}
        item={item!}
        initial={(initial ?? []) as Fields[]}
        required={required}
        client={client}
        ctx={ctx}
      />
    );
  const choices = s.enum ?? (type === 'boolean' ? [true, false] : undefined);
  const resource = !choices && !item?.enum ? resourceKindForField(leaf, s, ctx) : null;
  const clearable = !required && (nullable || !!s.writeOnly || leaf === 'credential');

  const control = resource ? (
    <ResourceSelect
      kind={resource.kind}
      name={name}
      client={client}
      workspaceId={ctx?.workspaceId}
      projectId={ctx?.projectId}
      multiple={resource.multiple}
      required={required && !cleared}
      disabled={cleared}
      defaultValue={resource.multiple ? ((initial ?? []) as string[]) : value}
      onValueChange={(next) => {
        if (!Array.isArray(next)) ctx?.onFieldChange(leaf, next);
      }}
    />
  ) : choices ? (
    <select
      name={name}
      required={required && !cleared}
      disabled={cleared}
      defaultValue={value}
      onChange={(e) => ctx?.onFieldChange(leaf, e.currentTarget.value)}
    >
      <option value="">請選擇</option>
      {choices.map((v) => (
        <option key={String(v)} value={String(v)}>
          {v === true ? '是' : v === false ? '否' : String(v)}
        </option>
      ))}
    </select>
  ) : item?.enum ? (
    <select
      name={name}
      multiple
      disabled={cleared}
      defaultValue={(initial ?? []) as string[]}
      required={!!s.minItems && !cleared}
    >
      {item.enum.map((v) => (
        <option key={String(v)}>{String(v)}</option>
      ))}
    </select>
  ) : item || name.endsWith('textBody') || name.endsWith('background') ? (
    <textarea
      name={name}
      rows={3}
      disabled={cleared}
      required={(item ? !!s.minItems : required) && !cleared}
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
        type === 'integer' || type === 'number'
          ? 'number'
          : s.writeOnly || leaf === 'credential'
            ? 'password'
            : s.format === 'uri'
              ? 'url'
              : 'text'
      }
    />
  );

  if (!clearable) {
    return (
      <label>
        {title}
        {required && ' *'}
        {control}
      </label>
    );
  }
  return (
    <div className="field-group">
      <label>
        {title}
        {control}
      </label>
      <label className="clear-toggle">
        <input
          type="checkbox"
          name={name + '.clear'}
          checked={cleared}
          onChange={(e) => setCleared(e.target.checked)}
        />
        清空{nullable ? '（送出 null）' : '（送出空字串）'}
      </label>
    </div>
  );
}

function read(data: FormData, name: string, schema: Schema, required: boolean): unknown {
  const s = resolve(schema);
  const type = primaryType(s.type);
  const nullable = isNullable(schema) || isNullable(s);
  if (s.const != null) return s.const;
  if (type === 'object') {
    if (!required && data.has(name + '.clear') && nullable) return null;
    if (!required && !data.has(name)) return;
    const result: Fields = {};
    for (const [key, child] of Object.entries(s.properties ?? {})) {
      const v = read(data, name + '.' + key, child, !!s.required?.includes(key));
      if (v !== undefined) result[key] = v;
    }
    return result;
  }
  if (s.items) {
    const item = resolve(s.items);
    const itemType = primaryType(item.type);
    const all = data.getAll(name).map((v) => String(v));
    const hasRaw = all.some((v) => v !== '');
    if (!required && !hasRaw && !data.has(name + '.clear')) return;
    if (!required && data.has(name + '.clear') && !hasRaw) {
      return itemType === 'object' ? [] : nullable ? null : [];
    }
    const list = all
      .flatMap((v) => v.split('\n'))
      .map((v) => v.trim())
      .filter(Boolean);
    if (s.minItems && list.length < s.minItems) throw Error(label(name) + ' 項目不足');
    if (item.enum) return all;
    if (itemType === 'object') return all.map((i) => read(data, name + '.' + i, item, true));
    return list;
  }
  if (!required && data.has(name + '.clear')) return nullable ? null : '';
  const raw = String(data.get(name) ?? '');
  if (!required && !raw) return;
  if (type === 'integer' || type === 'number') return Number(raw);
  if (type === 'boolean') return raw === 'true';
  return raw;
}

export function parseForm(id: Operation, data: FormData) {
  const route: Route = routes[id];
  const values: Fields = {};
  for (const p of route.parameters) values[p.name] = read(data, p.name, p.schema, p.required);
  return { values, body: route.body && read(data, 'body', route.body, true) };
}

export function FormFields({
  id,
  initial,
  client,
  scope,
}: {
  id: Operation;
  initial: Fields;
  client?: Client;
  scope?: Fields;
}) {
  const route: Route = routes[id];
  const [key] = useState(() => crypto.randomUUID());
  const [workspaceId, setWorkspaceId] = useState(() => String(initial.workspaceId ?? scope?.workspaceId ?? ''));
  const [projectId, setProjectId] = useState(() => String(initial.projectId ?? scope?.projectId ?? ''));
  const [targetType, setTargetType] = useState(() => String(initial.targetType ?? ''));
  const body = route.body && resolve(route.body);
  const ctx: FormContext = {
    workspaceId,
    projectId,
    targetType,
    onFieldChange: (leaf, val) => {
      if (leaf === 'workspaceId' || leaf === 'sourceWorkspaceId') {
        setWorkspaceId(val);
        setProjectId('');
      } else if (leaf === 'projectId') {
        setProjectId(val);
      } else if (leaf === 'targetType') {
        setTargetType(val);
      }
    },
  };
  return (
    <>
      {route.parameters.map((p) => (
        <Field
          key={p.name}
          {...p}
          initial={initial[p.name]}
          locked={p.location === 'path' && !!initial[p.name]}
          client={client}
          ctx={ctx}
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
          client={client}
          ctx={ctx}
        />
      ))}
    </>
  );
}
