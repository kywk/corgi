import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const siteDir = path.join(root, 'site');

const errors = [];
const assert = (cond, msg) => {
  if (!cond) errors.push(msg);
};

// 1. 檢查必要檔案
for (const rel of [
  'index.html',
  'styles.css',
  'app.js',
  '.nojekyll',
  'assets/brand/mark.svg',
  'assets/brand/favicon.svg',
  'assets/brand/login-art-960.webp',
]) {
  assert(fs.existsSync(path.join(siteDir, rel)), `缺少檔案：site/${rel}`);
}

// 2. 核對品牌資產與 ui/admin 單一來源一致
const brandPairs = [
  ['site/assets/brand/mark.svg', 'ui/admin/public/brand/mark.svg'],
  ['site/assets/brand/favicon.svg', 'ui/admin/public/brand/favicon.svg'],
  ['site/assets/brand/login-art-960.webp', 'ui/admin/src/assets/brand/login-art-960.webp'],
];
for (const [siteFile, srcFile] of brandPairs) {
  const a = path.join(root, siteFile);
  const b = path.join(root, srcFile);
  if (fs.existsSync(a) && fs.existsSync(b)) {
    assert(fs.readFileSync(a).equals(fs.readFileSync(b)), `品牌資產與來源不一致：${siteFile} != ${srcFile}`);
  }
}

// 3. 檢查 HTML 語意、相對資源路徑與隱私紅線
const html = fs.readFileSync(path.join(siteDir, 'index.html'), 'utf8');
const css = fs.readFileSync(path.join(siteDir, 'styles.css'), 'utf8');
const js = fs.readFileSync(path.join(siteDir, 'app.js'), 'utf8');

assert(/<html\s+lang="zh-Hant-TW">/.test(html), 'index.html 必須宣告 lang="zh-Hant-TW"');
assert((html.match(/<main\b/g) || []).length === 1, 'index.html 必須恰有一個 <main> landmark');
assert((html.match(/<h1\b/g) || []).length === 1, 'index.html 必須恰有一個 <h1>');
assert(/<title>[^<]+<\/title>/.test(html), 'index.html 必須有非空的 <title>');
assert(/class="skip-link"/.test(html), 'index.html 必須提供 skip-link');

// 檢查所有相對 ./ 資源存在
for (const match of html.matchAll(/(?:href|src)="(\.\/[^"#?]+)"/g)) {
  const target = path.resolve(siteDir, match[1]);
  assert(target.startsWith(siteDir) && fs.existsSync(target), `找不到相對資源：${match[1]}`);
}

// 檢查 DESIGN.md 色票與禁止 CDN 字體下載
for (const token of ['#176b83', '#10546a', '#ecf3f5', '#f5f7fa', '#1c293b', '#58677a', '#dfe5ec', '#b46a00']) {
  assert(css.toLowerCase().includes(token), `styles.css 缺少 DESIGN.md 色票：${token}`);
}

const combined = `${html}\n${css}\n${js}`;
assert(!/fonts\.googleapis\.com|fonts\.gstatic\.com|cdn\.jsdelivr\.net|unpkg\.com/i.test(combined), '不得從外部 CDN 下載字體或腳本');
assert(!/(?:^|[\s"'(\[])local\/[a-z0-9_-]+/im.test(combined), '不得引用私有 local/ 路徑');

if (errors.length > 0) {
  console.error('Corgi GitHub Pages 驗證失敗：');
  for (const err of errors) console.error(`- ${err}`);
  process.exit(1);
}

console.log('Corgi GitHub Pages 靜態驗證通過（檔案、品牌資產、相對連結、DESIGN.md 色票與無障礙結構皆符合規範）。');
