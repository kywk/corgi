import { readFile, writeFile, mkdir } from 'node:fs/promises';
import openapiTS, { astToString } from 'openapi-typescript';

const url = new URL('../../../contracts/openapi-v1.json', import.meta.url);
const spec = JSON.parse(await readFile(url, 'utf8'));
const output = new URL('../src/generated/', import.meta.url);
await mkdir(output, { recursive: true });
const banner = '// Generated from contracts/openapi-v1.json by npm run generate:api.\n';
const types = astToString(await openapiTS(url, { defaultNonNullable: false }));
await writeFile(new URL('api-types.ts', output), banner + types);

// Keep only the request schemas reachable from admin forms.
const schemas = {};
function collect(value) {
  if (!value || typeof value !== 'object') return;
  if (value.$ref) {
    const key = value.$ref.split('/').pop();
    if (Object.hasOwn(schemas, key)) return;
    schemas[key] = spec.components.schemas[key];
    if (!schemas[key]) throw Error(value.$ref);
    collect(schemas[key]);
  }
  Object.values(value).forEach(collect);
}
const routes = {};
for (const [path, item] of Object.entries(spec.paths)) {
  if (!path.startsWith('/v1/admin/')) continue;
  for (const [method, op] of Object.entries(item)) {
    if (!op.operationId) continue;
    const parameters = [...(item.parameters ?? []), ...(op.parameters ?? [])]
      .map((p) => (p.$ref ? spec.components.parameters[p.$ref.split('/').pop()] : p))
      .filter((p) => p.in === 'path' || p.in === 'query')
      .map(({ name, required, schema, in: location }) => ({ name, required: !!required, schema, location }));
    const body = op.requestBody?.content['application/json']?.schema;
    const route = { path, method: method.toUpperCase(), parameters, body };
    collect(route);
    routes[op.operationId] = route;
  }
}
const serialize = (value) => JSON.stringify(value, null, 2);
await writeFile(
  new URL('admin-routes.ts', output),
  banner +
    'export const routes = ' +
    serialize(routes) +
    ';\nexport const schemas = ' +
    serialize(schemas) +
    ';\n',
);
