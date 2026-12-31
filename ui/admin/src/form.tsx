import { useState } from 'react';
import { internalFields, rules } from './action-rules';
import type { Client, Fields, Operation } from './api';
import { ResourceSelect, resourceKindForTarget, type ResourceKind } from './components/ResourceSelect';
import { CheckboxGroup, Labelled, RepeatedGroup } from './form-controls';
import { formOf } from './form-read';
import { isMoney, isNullable, microsPerUnit, primaryType, resolve, type Schema } from './form-schema';
import { term } from './format';
import { routes } from './generated/admin-routes';
import { label } from './labels';
import { scope } from './i18n';

const t = scope('form');

interface FormContext {
  id: Operation;
  client?: Client;
  workspaceId: string;
  projectId: string;
  targetType: string;
  onFieldChange: (leaf: string, value: string) => void;
}
interface FieldProps {
  name: string;
  schema: Schema;
  initial?: unknown;
  required: boolean;
  ctx: FormContext;
}

const resourceFields: Record<string, ResourceKind> = {
  workspaceId: 'workspaces',
  sourceWorkspaceId: 'workspaces',
  projectId: 'projects',
  agentIds: 'upstreamAgents',
  agentId: 'upstreamAgents',
  groupId: 'groups',
  accessClient: 'accessClients',
};
function resourceKind(leaf: string, ctx: FormContext): ResourceKind | undefined {
  // 新增用戶端時這一欄是自訂代號，不是選擇既有用戶端。
  if (ctx.id === 'putAccessClient' && leaf === 'accessClient') return;
  return leaf === 'targetId' ? resourceKindForTarget(ctx.targetType) : resourceFields[leaf];
}

const isSecret = (leaf: string, s: Schema) => !!s.writeOnly || leaf === 'credential';
const isLongText = (leaf: string) => ['textBody', 'reason', 'description'].includes(leaf);

/** ISO 時間轉成 datetime-local 需要的本地時間。 */
function localDateTime(iso: unknown): string {
  const time = typeof iso === 'string' ? Date.parse(iso) : NaN;
  if (Number.isNaN(time)) return '';
  return new Date(time - new Date(time).getTimezoneOffset() * 60_000).toISOString().slice(0, 16);
}

function inputType(leaf: string, s: Schema): string {
  const type = primaryType(s.type);
  if (type === 'integer' || type === 'number' || isMoney(leaf)) return 'number';
  if (isSecret(leaf, s)) return 'password';
  if (s.format === 'date-time') return 'datetime-local';
  return s.format === 'uri' ? 'url' : 'text';
}

function ObjectField({ name, schema: s, initial, required, ctx }: FieldProps) {
  const [active, setActive] = useState(required || initial != null);
  const title = label(name.split('.').pop()!);
  return (
    <fieldset>
      <legend>
        {required ? (
          title
        ) : (
          <label className="check">
            <input type="checkbox" name={name} checked={active} onChange={(e) => setActive(e.target.checked)} />
            {title}
          </label>
        )}
      </legend>
      {active && <Properties prefix={name} schema={s} initial={(initial ?? {}) as Fields} ctx={ctx} />}
    </fieldset>
  );
}

function Properties({ prefix, schema, initial, ctx }: { prefix: string; schema: Schema; initial: Fields; ctx: FormContext }) {
  const omitted = rules[ctx.id]?.omit;
  return Object.entries(schema.properties ?? {}).map(([key, child]) => {
    const name = `${prefix}.${key}`;
    if (omitted?.includes(name.slice('body.'.length))) return null;
    return (
      <Field
        key={key}
        name={name}
        schema={child}
        initial={initial[key]}
        required={!!schema.required?.includes(key)}
        ctx={ctx}
      />
    );
  });
}

/** 單一值的控制項：清單來源、列舉、長文字或一般輸入。 */
function Control({
  name,
  schema: s,
  initial,
  required,
  disabled,
  ctx,
  'aria-describedby': describedBy,
}: FieldProps & { disabled: boolean; 'aria-describedby'?: string }) {
  const leaf = name.split('.').pop()!;
  // 必填欄位帶入契約預設值；只有一個選項的列舉不必再選。
  const preset = required ? (s.default ?? (s.enum?.length === 1 ? s.enum[0] : '')) : '';
  const value = String(initial ?? preset);
  const shared = { name, required: required && !disabled, disabled, 'aria-describedby': describedBy };
  const kind = s.enum ? undefined : resourceKind(leaf, ctx);
  if (kind)
    return (
      <ResourceSelect
        {...shared}
        kind={kind}
        client={ctx.client}
        workspaceId={ctx.workspaceId}
        projectId={ctx.projectId}
        defaultValue={value}
        onValueChange={(next) => ctx.onFieldChange(leaf, String(next))}
      />
    );
  const choices = s.enum ?? (primaryType(s.type) === 'boolean' ? [true, false] : undefined);
  if (choices)
    return (
      <select {...shared} defaultValue={value} onChange={(e) => ctx.onFieldChange(leaf, e.currentTarget.value)}>
        <option value="">{required ? t('choose') : t('unchanged')}</option>
        {choices.map((choice) => (
          <option key={String(choice)} value={String(choice)}>
            {choice === true ? t('yes') : choice === false ? t('no') : term(choice)}
          </option>
        ))}
      </select>
    );
  if (s.items) return <textarea {...shared} required={!!s.minItems && !disabled} rows={3} placeholder={t('onePerLine')} defaultValue={((initial ?? []) as string[]).join('\n')} />;
  if (isLongText(leaf)) return <textarea {...shared} rows={leaf === 'textBody' ? 12 : 3} maxLength={s.maxLength} defaultValue={value} />;
  const type = inputType(leaf, s);
  const scale = isMoney(leaf) ? microsPerUnit : 1;
  const shown = type === 'datetime-local' ? localDateTime(initial) : scale > 1 && value ? String(Number(value) / scale) : value;
  return (
    <input
      type={type}
      {...shared}
      min={s.minimum ?? (scale > 1 ? 0 : undefined)}
      max={s.maximum && s.maximum / scale}
      step={scale > 1 ? 'any' : undefined}
      minLength={s.minLength}
      maxLength={s.maxLength}
      autoComplete={type === 'password' ? 'new-password' : 'off'}
      defaultValue={shown}
    />
  );
}

function ValueField(props: FieldProps) {
  const { name, schema, initial, required, ctx } = props;
  const [cleared, setCleared] = useState(false);
  const leaf = name.split('.').pop()!;
  const s = resolve(schema);
  const secret = isSecret(leaf, s);
  // 沒有既有值時留白就是空白，不需要另外清除；已存的機密不會回傳，只有更新時提供清除。
  const stored = secret ? routes[ctx.id].method !== 'POST' : initial != null && initial !== '';
  const clearable = !required && stored && (isNullable(schema) || isNullable(s) || secret);
  const field = (
    <Labelled title={label(leaf)} required={required} help={rules[ctx.id]?.help?.[leaf]}>
      <Control {...props} schema={s} disabled={cleared} />
    </Labelled>
  );
  if (!clearable) return field;
  return (
    <div className="field-group">
      {field}
      <label className="check minor">
        <input type="checkbox" name={`${name}.clear`} checked={cleared} onChange={(e) => setCleared(e.target.checked)} />
        {t('clearCurrent')}
      </label>
    </div>
  );
}

function Field(props: FieldProps) {
  const { name, schema, initial, required, ctx } = props;
  const s = resolve(schema);
  const leaf = name.split('.').pop()!;
  if (s.const != null) return <input type="hidden" name={name} value={String(s.const)} />;
  if (primaryType(s.type) === 'object' && s.properties) return <ObjectField {...props} schema={s} />;
  if (!s.items) return <ValueField {...props} />;
  const item = resolve(s.items);
  const kind = item.enum ? undefined : resourceKind(leaf, ctx);
  const help = rules[ctx.id]?.help?.[leaf];
  if (primaryType(item.type) === 'object')
    return (
      <RepeatedGroup name={name} initial={(initial ?? []) as Fields[]} required={required}>
        {(index, value) => <Properties prefix={`${name}.${index}`} schema={item} initial={value ?? {}} ctx={ctx} />}
      </RepeatedGroup>
    );
  if (item.enum)
    return (
      <CheckboxGroup
        name={name}
        title={label(leaf)}
        options={item.enum.map(String)}
        initial={(initial ?? []) as string[]}
        required={required}
        help={help}
      />
    );
  if (!kind) return <ValueField {...props} />;
  return (
    <fieldset className="plain">
      <legend>{label(leaf)}</legend>
      <ResourceSelect
        kind={kind}
        name={name}
        multiple
        client={ctx.client}
        workspaceId={ctx.workspaceId}
        projectId={ctx.projectId}
        required={required}
        defaultValue={(initial ?? []) as string[]}
      />
    </fieldset>
  );
}

/** 工作區、專案與對象類型會影響其他欄位的選項。 */
function useFormContext(id: Operation, initial: Fields, scope?: Fields, client?: Client): FormContext {
  const [target, setTarget] = useState(() => ({
    workspaceId: String(initial.workspaceId ?? scope?.workspaceId ?? ''),
    projectId: String(initial.projectId ?? scope?.projectId ?? ''),
    targetType: String(initial.targetType ?? ''),
  }));
  function onFieldChange(leaf: string, value: string) {
    if (leaf === 'workspaceId' || leaf === 'sourceWorkspaceId') setTarget((now) => ({ ...now, workspaceId: value, projectId: '' }));
    else if (leaf === 'projectId' || leaf === 'targetType') setTarget((now) => ({ ...now, [leaf]: value }));
  }
  return { id, client, ...target, onFieldChange };
}

export function FormFields({
  id,
  initial: given,
  client,
  scope,
}: {
  id: Operation;
  initial: Fields;
  client?: Client;
  scope?: Fields;
}) {
  const rule = rules[id];
  const [initial] = useState<Fields>(() => {
    const defaults = typeof rule?.defaults === 'function' ? rule.defaults(scope ?? {}) : rule?.defaults;
    return { idempotencyKey: crypto.randomUUID(), ...defaults, ...given };
  });
  const ctx = useFormContext(id, initial, scope, client);
  const form = formOf(id);
  const body = form.body && resolve(form.body);
  const known = (name: string) => initial[name] != null && initial[name] !== '';
  return (
    <>
      {routes[id].parameters.map(({ name, required, location }) =>
        location === 'path' && known(name) ? (
          <input key={name} type="hidden" name={name} value={String(initial[name])} />
        ) : (
          <Field key={name} name={name} schema={form.parameters[name] ?? {}} initial={initial[name]} required={required} ctx={ctx} />
        ),
      )}
      {Object.entries(body?.properties ?? {}).map(([key, schema]) => {
        const name = `body.${key}`;
        if (rule?.omit?.includes(key) || rule?.fixed?.[key] !== undefined) return null;
        if ((internalFields.has(key) || rule?.internal?.includes(key)) && known(key))
          return <input key={key} type="hidden" name={name} value={String(initial[key])} />;
        return (
          <Field
            key={key}
            name={name}
            schema={schema}
            initial={initial[key]}
            required={!!(body?.required?.includes(key) || rule?.required?.includes(key))}
            ctx={ctx}
          />
        );
      })}
    </>
  );
}
