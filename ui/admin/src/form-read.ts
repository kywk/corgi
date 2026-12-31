import type { Fields, Operation } from './api';
import { rules } from './action-rules';
import { isMoney, isNullable, microsPerUnit, primaryType, resolve, type Schema } from './form-schema';
import { forms } from './generated/admin-forms';
import { routes } from './generated/admin-routes';
import { label } from './labels';
import { scope } from './i18n';

const t = scope('form');

export interface Form {
  parameters: Record<string, Schema>;
  body?: Schema;
}
export const formOf = (id: Operation): Form => (forms as Record<string, Form>)[id] ?? { parameters: {} };

function readList(data: FormData, name: string, schema: Schema, required: boolean): unknown {
  const item = resolve(schema.items!);
  const isObject = primaryType(item.type) === 'object';
  const all = data.getAll(name).map(String);
  const filled = all.some((value) => value !== '');
  if (!required && !filled) {
    if (!data.has(`${name}.clear`)) return;
    return !isObject && isNullable(schema) ? null : [];
  }
  if (isObject) return all.map((index) => read(data, `${name}.${index}`, item, true));
  const list = all
    .flatMap((value) => value.split('\n'))
    .map((value) => value.trim())
    .filter(Boolean);
  if (schema.minItems && list.length < schema.minItems)
    throw Error(t('minItems', { name: label(name.split('.').pop()!), count: schema.minItems }));
  return list;
}

function readObject(data: FormData, name: string, schema: Schema, required: boolean, nullable: boolean): unknown {
  if (!required && data.has(`${name}.clear`) && nullable) return null;
  if (!required && !data.has(name)) return;
  const result: Fields = {};
  for (const [key, child] of Object.entries(schema.properties ?? {})) {
    const value = read(data, `${name}.${key}`, child, !!schema.required?.includes(key));
    if (value !== undefined) result[key] = value;
  }
  return result;
}

function read(data: FormData, name: string, schema: Schema, required: boolean): unknown {
  const s = resolve(schema);
  const type = primaryType(s.type);
  const nullable = isNullable(schema) || isNullable(s);
  if (s.const != null) return s.const;
  if (type === 'object') return readObject(data, name, s, required, nullable);
  if (s.items) return readList(data, name, s, required);
  if (!required && data.has(`${name}.clear`)) return nullable ? null : '';
  const raw = String(data.get(name) ?? '');
  if (!required && !raw) return;
  if (isMoney(name)) {
    const micros = Math.round(Number(raw) * microsPerUnit);
    return type === 'string' ? String(micros) : micros;
  }
  if (type === 'integer' || type === 'number') return Number(raw);
  if (type === 'boolean') return raw === 'true';
  // datetime-local 是本地時間，API 只收 UTC。
  if (s.format === 'date-time') return new Date(raw).toISOString();
  return raw;
}

export function parseForm(id: Operation, data: FormData) {
  const form = formOf(id);
  const fixed = rules[id]?.fixed;
  const values: Fields = {};
  for (const { name, required } of routes[id].parameters)
    values[name] = read(data, name, form.parameters[name] ?? {}, required);
  const body = form.body && (read(data, 'body', form.body, true) as Fields);
  return { values, body: body && fixed ? { ...body, ...fixed } : body };
}
