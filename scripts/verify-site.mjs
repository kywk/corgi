import { createHash } from 'node:crypto';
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
  'frame.css',
  'app.js',
  'preview.js',
  'preview.css',
  'locales/manifest.json',
  '.nojekyll',
  'assets/brand/mark.svg',
  'assets/brand/favicon.svg',
  'assets/brand/login-art-960.webp',
];
if (!isRawSite) {
  requiredFiles.push(
    'dogstack-i18n.js',
    'demo/index.html',
    'demo/preview.html',
    'demo/theme.js',
    'demo/brand/mark.svg',
    'demo/brand/favicon.svg',
  );
}

for (const rel of requiredFiles) {
  assert(fs.existsSync(path.join(targetDir, rel)), `Missing file: ${rel} in ${targetDir}`);
}

// 2. Verify brand assets match ui/admin source
const brandPairs = [
  ['assets/brand/mark.svg', 'ui/admin/public/brand/mark.svg'],
  ['assets/brand/favicon.svg', 'ui/admin/public/brand/favicon.svg'],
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

  for (const file of fs.readdirSync(targetDir).filter(name => name.endsWith('.css') && name !== 'frame.css')) {
    const styles = fs.readFileSync(path.join(targetDir, file), 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    assert(!/\b(?:font-smoothing|font-synthesis(?:-[\w-]+)?|text-rendering)\s*:/i.test(styles),
      `${file}: leave text rendering to frame.css`);
    assert(!/(?:\bhtml|:root|\bbody|\bbutton|\binput|\bselect|\btextarea)\b[^{}]*\{[^{}]*\bfont(?:-family|-variant[\w-]*)?\s*:/i.test(styles),
      `${file}: root and controls must use the shared font defaults`);
  }

  assert(/<html\s+lang="en">/i.test(html), 'index.html must default to <html lang="en">');
  assert((html.match(/<main\b/g) || []).length === 1, 'index.html must contain exactly one <main> landmark');
  assert((html.match(/<h1\b/g) || []).length === 1, 'index.html must contain exactly one <h1>');
  assert(/<title>Corgi\s+—/i.test(html), 'index.html <title> must default to English');
  assert(/class="skip-link"/.test(html), 'index.html must provide a skip-link');
  const readJSON = (file) => JSON.parse(fs.readFileSync(path.join(targetDir, file), 'utf8'));
  const manifest = readJSON('locales/manifest.json');
  const buttons = [...html.matchAll(/data-locale="([^"]+)"/g)].map(([, tag]) => tag);
  assert(isRawSite ? html.includes('<!-- locales:') : buttons.join() === manifest.locales.map(({ tag }) => tag).join(),
    'Navbar must list every language of locales/manifest.json');
  assert(manifest.default === 'en', 'The website must default to English');
  assert(/data-nav-demo="true"/.test(html), 'Navbar must include Live Demo link with data-nav-demo="true"');

  // Verify 5-section order: Hero -> Core Value -> Workbench -> Architecture -> Quick Start
  const sectionIds = ['id="top"', 'id="core-value"', 'id="workbench"', 'id="architecture"', 'id="quickstart"'];
  let lastIdx = -1;
  for (const idAttr of sectionIds) {
    const idx = html.indexOf(idAttr);
    assert(idx > lastIdx, `Section order violation around ${idAttr}`);
    lastIdx = idx;
  }
  const section = (id) => html.split(`<section id="${id}"`)[1]?.split('</section>')[0] ?? '';
  const hero = section('top');
  const actions = hero.match(/<a\b[^>]*>/g) ?? [];
  assert(actions.length <= 2 && actions[0]?.includes('primary') && actions[0].includes('href="./demo/"'),
    'Lead with Demo and offer at most one secondary action');
  const cards = section('core-value').match(/<article\b/g) ?? [];
  assert(cards.length > 0 && cards.length <= 3, 'Show one to three core examples');
  assert(!/hero-metrics|eyebrow-row|pain-block|class="tags"/.test(hero + section('core-value')), 'Remove repeated feature lists');
  assert(/<details\b(?![^>]*\bopen\b)[^>]*>\s*<summary\b[\s\S]*?--mode=all[\s\S]*?<\/details>/.test(section('architecture')),
    'Deployment modes must be collapsed by default');
  assert(section('workbench').includes('data-workbench') && section('quickstart').includes('data-copy-code'),
    'Keep the interactive preview and copyable quick start');

  const preview = section('workbench');
  assert(!html.includes('brand-version'), 'Show the brand without a release badge');
  assert(preview.includes('role="tablist"') && preview.indexOf('role="tablist"') < preview.indexOf('<iframe'),
    'Place the horizontal feature tabs before the embedded Demo');
  const routes = [...preview.matchAll(/data-wb-view="([^"]*)"/g)].map((match) => match[1]);
  assert(['', 'agents', 'reviews', 'monitor-live', 'task-history'].every((route) => routes.includes(route)),
    'Keep all five functional Demo routes');
  assert(preview.includes('src="./demo/preview.html?theme=light&amp;lang=en#') && preview.includes('href="./demo/"'),
    'Keep both the embedded and standalone Demo');
  if (!isRawSite && !errors.length) {
    const demo = fs.readFileSync(path.join(targetDir, 'demo/index.html'), 'utf8');
    const embed = fs.readFileSync(path.join(targetDir, 'demo/preview.html'), 'utf8');
    const entry = demo.match(/src="(\.\/assets\/[^"]+\.js)"/)?.[1];
    assert(entry && embed.includes(entry), 'Preview must share the actual Demo bundle');
    const styled = /<meta name="color-scheme" content="light dark" \/>\s*<script src="\.\/theme\.js" data-locales="[^"]+"><\/script>/;
    assert(styled.test(demo) && styled.test(embed), 'Apply the theme before the Demo renders');
    assert(!demo.includes('preview.js') && embed.includes('../preview.js'), 'Isolate the preview role');
  }

  // Compare the static page with the packs without running browser code.
  const packs = Object.fromEntries(manifest.locales.map(({ tag }) => [tag, readJSON(`locales/${tag}/site.json`)]));
  const en = packs[manifest.default];
  for (const [, key] of html.matchAll(/data-i18n(?:-\w+)?="([^"]+)"/g)) {
    for (const [tag, pack] of Object.entries(packs)) assert(pack[key], `Missing ${tag} translation for ${key}`);
  }
  for (const [, key, value] of html.matchAll(/data-i18n="([^"]+)"[^>]*>([^<]*)</g)) {
    assert(value.trim().replaceAll('&amp;', '&') === en[key], `Initial copy differs from English for ${key}`);
  }

  const assets = [...html.matchAll(/(?:href|src)="\.\/([^"?#]+\.(?:css|js))([^"]*)"/g)];
  assert(assets.map(([, file]) => file).join(',') === 'styles.css,frame.css,app.js',
    'Load frame.css after product styles and retain the homepage script');
  for (const [, file, query] of assets) {
    const source = fs.readFileSync(path.join(root, 'site', file));
    const hash = createHash('sha256').update(source).digest('hex').slice(0, 12);
    assert(query === (isRawSite ? '' : `?v=${hash}`), `Incorrect asset version for ${file}`);
    assert(source.equals(fs.readFileSync(path.join(targetDir, file))), `Unexpected changes to ${file}`);
  }

  // Verify relative ./ references resolve
  for (const match of html.matchAll(/(?:href|src)="(\.\/[^"#?]+)(?:[?#][^"]*)?"/g)) {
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
