import { createHash } from 'node:crypto';
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');

function parseArgs(argv) {
  let out = '_site';
  for (let i = 0; i < argv.length; i += 1) {
    if (argv[i] === '--out' && argv[i + 1]) {
      out = argv[i + 1];
      i += 1;
    } else if (argv[i].startsWith('--out=')) {
      out = argv[i].slice('--out='.length);
    }
  }
  return path.resolve(process.cwd(), out);
}

const outDir = parseArgs(process.argv.slice(2));
const siteDir = path.join(root, 'site');
const uiDir = path.join(root, 'ui');
const adminDir = path.join(uiDir, 'admin');
const demoOutDir = path.join(outDir, 'demo');

fs.rmSync(outDir, { recursive: true, force: true });
fs.mkdirSync(outDir, { recursive: true });
fs.cpSync(siteDir, outDir, { recursive: true });

// The website uses the same language pack runtime as the console.
fs.copyFileSync(path.join(adminDir, 'src/i18n/dogstack-i18n.js'), path.join(outDir, 'dogstack-i18n.js'));
const manifest = JSON.parse(fs.readFileSync(path.join(siteDir, 'locales/manifest.json'), 'utf8'));
const switcher = manifest.locales.map(({ tag, short }) => {
  const active = tag === manifest.default;
  return `<button type="button" class="locale-btn${active ? ' active' : ''}" data-locale="${tag}" aria-pressed="${active}">${short}</button>`;
}).join('\n          ');

// Keep stable filenames for direct links and version each homepage asset by its bytes.
const homepage = path.join(outDir, 'index.html');
const html = fs.readFileSync(homepage, 'utf8').replace(/<!-- locales:.*?-->/, switcher).replace(
  /(?:href|src)="\.\/([^"?#]+\.(?:css|js))"/g,
  (attribute, file) => {
    const hash = createHash('sha256').update(fs.readFileSync(path.join(outDir, file))).digest('hex');
    return attribute.slice(0, -1) + `?v=${hash.slice(0, 12)}"`;
  },
);
fs.writeFileSync(homepage, html);

// Ensure workspace package @agent-gateway/ui is built, then build synthetic demo directly into <out>/demo
execFileSync('npm', ['run', 'build:ui'], { cwd: uiDir, stdio: 'inherit' });
execFileSync(
  'npx',
  ['vite', 'build', '--config', 'vite.demo.config.ts', '--outDir', demoOutDir, '--emptyOutDir'],
  { cwd: adminDir, stdio: 'inherit' },
);

const demoHtml = path.join(demoOutDir, 'demo.html');
const demoIndex = path.join(demoOutDir, 'index.html');
if (fs.existsSync(demoHtml)) {
  fs.renameSync(demoHtml, demoIndex);
}

// Share the exact Demo bundle. Only the embedded document starts signed in.
const preview = fs.readFileSync(demoIndex, 'utf8').replace(
  '<head>',
  '<head>\n    <script src="../preview.js"></script>\n    <link rel="stylesheet" href="../preview.css" />',
);
fs.writeFileSync(path.join(demoOutDir, 'preview.html'), preview);

// Ensure public/brand assets are present in <out>/demo/brand/
const publicBrandDir = path.join(adminDir, 'public', 'brand');
const demoBrandDir = path.join(demoOutDir, 'brand');
if (fs.existsSync(publicBrandDir)) {
  fs.mkdirSync(demoBrandDir, { recursive: true });
  fs.cpSync(publicBrandDir, demoBrandDir, { recursive: true });
}

console.log(`Built Corgi site and synthetic demo into ${outDir}`);
