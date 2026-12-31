// 檢查語言包。Gateway 的代碼與原文取自契約的 x-messages，由 Go 測試保證與程式一致。
import { spawnSync } from 'node:child_process';
import { mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

const admin = fileURLToPath(new URL('..', import.meta.url));
const root = join(admin, '../..');
const json = (path) => JSON.parse(readFileSync(path, 'utf8'));
const messages = json(join(root, 'contracts/openapi-v1.json')).components.schemas.ProblemDetail.properties.code['x-messages'];
const names = (text) => [...new Set([...text.matchAll(/\{(\w+)/g)].map(([, name]) => name))].sort().join();

const temp = mkdtempSync(join(tmpdir(), 'corgi-codes-'));
let failed = false;
try {
  const codes = join(temp, 'codes.json');
  writeFileSync(codes, JSON.stringify(Object.keys(messages)));
  const check = (...args) => {
    const result = spawnSync(process.execPath, [join(admin, 'scripts/dogstack-i18n-check.mjs'), ...args], { stdio: 'inherit' });
    failed ||= result.status !== 0;
  };
  check(join(admin, 'locales'), '--html', join(admin, 'index.html'), '--html', join(admin, 'demo.html'), '--codes', codes);
  check(join(root, 'site/locales'));
} finally {
  rmSync(temp, { recursive: true, force: true });
}

// 共用工具只核對代碼，這裡再核對參數。
const { source } = json(join(admin, 'locales/manifest.json'));
for (const tag of readdirSync(join(admin, 'locales')).filter((name) => !name.endsWith('.json') && name !== source)) {
  for (const [code, text] of Object.entries(json(join(admin, 'locales', tag, 'server.json')))) {
    if (typeof text !== 'string' || !(code in messages) || names(text) === names(messages[code])) continue;
    console.error(`${tag}/server.json ${code}: placeholders are ${names(text)}, expected ${names(messages[code])}`);
    failed = true;
  }
}
process.exitCode = failed ? 1 : 0;
