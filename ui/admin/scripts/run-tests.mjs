// 以 esbuild 打包 src/**/*.test.ts(x) 後交給 node:test 執行；不新增依賴（esbuild 隨 vite 安裝）。
import { build } from 'esbuild';
import { mkdtemp, readdir, readFile, rm } from 'node:fs/promises';
import { spawnSync } from 'node:child_process';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

async function collect(dir) {
  const out = [];
  for (const entry of await readdir(dir, { withFileTypes: true })) {
    const path = join(dir, entry.name);
    if (entry.isDirectory()) out.push(...await collect(path));
    else if (/\.test\.tsx?$/.test(entry.name)) out.push(path);
  }
  return out;
}

// import.meta.glob 由 Vite 展開，測試改用同樣的路徑列出語言包。
const packs = {
  name: 'locale-packs',
  setup(build) {
    build.onLoad({ filter: /src\/i18n\/packs\.ts$/ }, async ({ path }) => {
      const files = (await readdir('locales', { recursive: true })).filter((file) => /\/.+\.json$/.test(file)).sort();
      const imports = files.map((file, i) => `import pack${i} from '../../locales/${file}';`).join('\n');
      const table = (eager) => `{${files.map((file, i) => [file, i]).filter(([file]) => file.startsWith('zh-TW/') === eager)
        .map(([file, i]) => `'../../locales/${file}': ${eager ? '' : 'async () => '}pack${i}`).join(',')}}`;
      const source = (await readFile(path, 'utf8')).replace(/import\.meta\.glob<Entries>\(([\s\S]*?)\);/g, (_, options) => table(options.includes('eager')) + ';');
      return { contents: imports + '\n' + source, loader: 'ts' };
    });
  },
};

const entries = await collect('src');
if (!entries.length) { console.error('找不到測試檔'); process.exit(1); }
const outdir = await mkdtemp(join(tmpdir(), 'admin-tests-'));
try {
  await build({
    entryPoints: entries, outdir, bundle: true, platform: 'node', format: 'esm', target: 'node22',
    jsx: 'automatic', loader: { '.css': 'empty' }, logLevel: 'error', plugins: [packs],
    banner: { js: "import { createRequire as __cr } from 'node:module'; const require = __cr(import.meta.url);" },
    define: { 'import.meta.env': '{}' },
  });
  const files = (await readdir(outdir, { recursive: true })).filter(file => file.endsWith('.js')).map(file => join(outdir, file));
  const result = spawnSync(process.execPath, ['--test', ...files], { stdio: 'inherit' });
  process.exitCode = result.status ?? 1;
} finally {
  await rm(outdir, { recursive: true, force: true });
}
