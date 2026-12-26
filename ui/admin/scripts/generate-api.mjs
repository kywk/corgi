import { readdir, readFile, writeFile, mkdir } from 'node:fs/promises';
import openapiTS, { astToString } from 'openapi-typescript';

const url = new URL('../../../contracts/openapi-v1.json', import.meta.url);
const spec = JSON.parse(await readFile(url, 'utf8'));
const output = new URL('../src/generated/', import.meta.url);
await mkdir(output, { recursive: true });
const banner = '// Generated from contracts/openapi-v1.json by npm run generate:api.\n';
const types = astToString(await openapiTS(url, { defaultNonNullable: false }));
await writeFile(new URL('api-types.ts', output), banner + types);

// 路由表留在首屏；表單結構體積大，由編輯器開啟時才載入。
const schemas = {};
const hints = new Set(['pattern', 'example', 'examples', 'title']);
function slim(value) {
  if (Array.isArray(value)) return value.map(slim);
  if (!value || typeof value !== 'object') return value;
  return Object.fromEntries(
    Object.entries(value)
      .filter(([key, child]) => !hints.has(key) || (typeof child === 'object' && !Array.isArray(child)))
      .map(([key, child]) => [key, slim(child)]),
  );
}
function collect(value) {
  if (!value || typeof value !== 'object') return;
  if (value.$ref) {
    const key = value.$ref.split('/').pop();
    if (Object.hasOwn(schemas, key)) return;
    if (!spec.components.schemas[key]) throw Error(value.$ref);
    schemas[key] = slim(spec.components.schemas[key]);
    collect(schemas[key]);
  }
  Object.values(value).forEach(collect);
}
const sourceRoot = new URL('../src/', import.meta.url);
const pages = await readFile(new URL('pages.ts', sourceRoot), 'utf8');
const files = (await readdir(sourceRoot, { recursive: true })).filter(
  (name) => /\.tsx?$/.test(name) && !name.startsWith('generated'),
);
const source = (await Promise.all(files.map((name) => readFile(new URL(name, sourceRoot), 'utf8')))).join('\n');
const routes = {};
const forms = {};
for (const [path, item] of Object.entries(spec.paths)) {
  if (!path.startsWith('/v1/admin/')) continue;
  for (const [method, op] of Object.entries(item)) {
    // 監控路由整組登記，其餘只帶管理台已引用的操作。
    const monitoring = path.startsWith('/v1/admin/monitoring/');
    if (!op.operationId || (!monitoring && !source.includes(`'${op.operationId}'`))) continue;
    const parameters = [...(item.parameters ?? []), ...(op.parameters ?? [])]
      .map((p) => (p.$ref ? spec.components.parameters[p.$ref.split('/').pop()] : p))
      .filter((p) => p.in === 'path' || p.in === 'query');
    routes[op.operationId] = {
      path,
      method: method.toUpperCase(),
      parameters: parameters.map(({ name, required, in: location }) => ({ name, required: !!required, location })),
    };
    // 只有頁面清單列出的操作會開啟通用表單。
    if (!pages.includes(`'${op.operationId}'`)) continue;
    const form = {
      parameters: Object.fromEntries(parameters.map((p) => [p.name, slim(p.schema)])),
      body: slim(op.requestBody?.content['application/json']?.schema),
    };
    collect(form);
    forms[op.operationId] = form;
  }
}
const serialize = (value) => JSON.stringify(value, null, 2);
await writeFile(new URL('admin-routes.ts', output), `${banner}export const routes = ${serialize(routes)} as const;\n`);
await writeFile(
  new URL('admin-forms.ts', output),
  `${banner}export const forms = ${serialize(forms)};\nexport const schemas = ${serialize(schemas)};\n`,
);
