import { schemas } from './generated/admin-forms';

export interface Schema {
  $ref?: string;
  type?: string | string[];
  properties?: Record<string, Schema>;
  required?: string[];
  items?: Schema;
  enum?: unknown[];
  const?: unknown;
  default?: unknown;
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

/** API 以百萬分之一收發金額，畫面換算成與 Agent 回報費用相同的單位。 */
export const microsPerUnit = 1_000_000;
export const isMoney = (name: string) => name.endsWith('Micros');

export function primaryType(type?: string | string[]): string | undefined {
  if (Array.isArray(type)) return type.find((t) => t !== 'null');
  return type;
}

export function isNullable(schema: Schema, seen = new Set<Schema>()): boolean {
  if (seen.has(schema)) return false;
  seen.add(schema);
  if (Array.isArray(schema.type) && schema.type.includes('null')) return true;
  if (schema.type === 'null') return true;
  if (schema.$ref) {
    const target = schemas[schema.$ref.split('/').pop() as keyof typeof schemas] as Schema | undefined;
    if (target && isNullable(target, seen)) return true;
  }
  return !!(schema.anyOf ?? schema.oneOf)?.some((s) => isNullable(s, seen));
}

export function resolve(schema: Schema): Schema {
  if (schema.$ref) return resolve(schemas[schema.$ref.split('/').pop() as keyof typeof schemas] as Schema);
  const choice = (schema.anyOf ?? schema.oneOf)?.find((s) => primaryType(s.type) !== undefined || s.$ref);
  return choice && !schema.properties ? resolve(choice) : schema;
}
