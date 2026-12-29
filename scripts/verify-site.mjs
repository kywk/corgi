import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');

function parseDir(argv) {
  let dir = null;
  for (let i = 0; i < argv.length; i += 1) {
    if (argv[i] === '--dir' && argv[i + 1]) {
      dir = argv[i + 1];
      i += 1;
    } else if (argv[i].startsWith('--dir=')) {
      dir = argv[i].slice('--dir='.length);
    }
  }
  if (dir) return path.resolve(process.cwd(), dir);
  const builtDefault = path.join(root, '_site');
  return fs.existsSync(builtDefault) ? builtDefault : path.join(root, 'site');
}

const targetDir = parseDir(process.argv.slice(2));
const isRawSite = path.resolve(targetDir) === path.resolve(root, 'site');

const errors = [];
const assert = (cond, msg) => {
  if (!cond) errors.push(msg);
};

// 1. Check required static files
const requiredFiles = [
  'index.html',
  'styles.css',
  'app.js',
  '.nojekyll',
  'assets/brand/mark.svg',
  'assets/brand/favicon.svg',
  'assets/brand/login-art-960.webp',
];
if (!isRawSite) {
  requiredFiles.push(
    'demo/index.html',
    'demo/brand/mark.svg',
    'demo/brand/favicon.svg',
    'demo/brand/login-art.png',
  );
}

for (const rel of requiredFiles) {
  assert(fs.existsSync(path.join(targetDir, rel)), `Missing file: ${rel} in ${targetDir}`);
}

// 2. Verify brand assets match ui/admin source
const brandPairs = [
  ['assets/brand/mark.svg', 'ui/admin/public/brand/mark.svg'],
  ['assets/brand/favicon.svg', 'ui/admin/public/brand/favicon.svg'],
  ['assets/brand/login-art-960.webp', 'ui/admin/src/assets/brand/login-art-960.webp'],
];
for (const [siteFile, srcFile] of brandPairs) {
  const a = path.join(targetDir, siteFile);
  const b = path.join(root, srcFile);
  if (fs.existsSync(a) && fs.existsSync(b)) {
    assert(fs.readFileSync(a).equals(fs.readFileSync(b)), `Brand asset mismatch: ${siteFile} != ${srcFile}`);
  }
}

// 3. Verify HTML structure, English default, nav & section order
const indexPath = path.join(targetDir, 'index.html');
const cssPath = path.join(targetDir, 'styles.css');
const jsPath = path.join(targetDir, 'app.js');

if (fs.existsSync(indexPath) && fs.existsSync(cssPath) && fs.existsSync(jsPath)) {
  const html = fs.readFileSync(indexPath, 'utf8');
  const css = fs.readFileSync(cssPath, 'utf8');
  const js = fs.readFileSync(jsPath, 'utf8');

  assert(/<html\s+lang="en">/i.test(html), 'index.html must default to <html lang="en">');
  assert((html.match(/<main\b/g) || []).length === 1, 'index.html must contain exactly one <main> landmark');
  assert((html.match(/<h1\b/g) || []).length === 1, 'index.html must contain exactly one <h1>');
  assert(/<title>Corgi\s+—/i.test(html), 'index.html <title> must default to English');
  assert(/class="skip-link"/.test(html), 'index.html must provide a skip-link');
  assert(/data-locale="en"/.test(html) && /data-locale="zh-TW"/.test(html), 'Navbar must include EN and zh-TW switcher buttons');
  assert(/data-nav-demo="true"/.test(html), 'Navbar must include Live Demo link with data-nav-demo="true"');

  // Verify 5-section order: Hero -> Core Value -> Workbench -> Architecture -> Quick Start
  const sectionIds = ['id="top"', 'id="core-value"', 'id="workbench"', 'id="architecture"', 'id="quickstart"'];
  let lastIdx = -1;
  for (const idAttr of sectionIds) {
    const idx = html.indexOf(idAttr);
    assert(idx > lastIdx, `Section order violation around ${idAttr}`);
    lastIdx = idx;
  }
  const painIdx = html.indexOf('id="pain-heading"');
  const solIdx = html.indexOf('id="solution-heading"');
  assert(painIdx > html.indexOf('id="core-value"') && solIdx > painIdx, 'Core Value must present pain points before solution');

  // Verify relative ./ references resolve
  for (const match of html.matchAll(/(?:href|src)="(\.\/[^"#?]+)"/g)) {
    const rel = match[1];
    if (isRawSite && rel.startsWith('./demo/')) continue;
    const target = path.resolve(targetDir, rel);
    const exists = fs.existsSync(target) || (rel.endsWith('/') && fs.existsSync(path.join(target, 'index.html')));
    assert(target.startsWith(targetDir) && exists, `Missing relative asset: ${rel}`);
  }

  // Verify DESIGN.md color tokens & primary header background
  for (const token of ['#176b83', '#10546a', '#ecf3f5', '#f5f7fa', '#1c293b', '#58677a', '#dfe5ec', '#b46a00']) {
    assert(css.toLowerCase().includes(token), `styles.css missing DESIGN.md token: ${token}`);
  }
  assert(/\.site-header\s*\{[^}]*background:\s*var\(--color-brand-primary\)/s.test(css), '.site-header must use --color-brand-primary background');

  const combined = `${html}\n${css}\n${js}`;
  assert(!/fonts\.googleapis\.com|fonts\.gstatic\.com|cdn\.jsdelivr\.net|unpkg\.com/i.test(combined), 'External CDN fonts or scripts are prohibited');
  assert(!/(?:^|[\s"'(\[])local\/[a-z0-9_-]+/im.test(combined), 'Private local/ paths must not be referenced');
}

if (errors.length > 0) {
  console.error('Corgi site verification failed:');
  for (const err of errors) console.error(`- ${err}`);
  process.exit(1);
}

console.log(`Corgi site verification passed (${targetDir}).`);
