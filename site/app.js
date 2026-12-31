// Corgi Official Website — Interactive Preview, Responsive Drawer & language packs

import { createI18n } from './dogstack-i18n.js';

const LOCALE_KEY = 'corgi.site.locale';

// Language packs share the console's format. The build adds the runtime and the switcher buttons.
const readJSON = async (path) => {
  const response = await fetch(path, { cache: 'no-cache' });
  if (!response.ok) throw new Error(`${path}: HTTP ${response.status}`);
  return response.json();
};
// Same interface as the console's theme.js, which the website does not load.
window.dogstackLocale = {
  get value() {
    try {
      return localStorage.getItem(LOCALE_KEY) ?? undefined;
    } catch {
      return undefined;
    }
  },
  set(tag) {
    try {
      localStorage.setItem(LOCALE_KEY, tag);
    } catch {
      // The choice is not remembered.
    }
  },
};
initNavbar();
// Without the list or a pack the page stays as delivered, in the default language.
const manifest = await readJSON('./locales/manifest.json').catch(() => ({ default: document.documentElement.lang, locales: [] }));
const i18n = createI18n({ manifest, load: async (tag) => ({ site: await readJSON(`./locales/${tag}/site.json`) }) });
const t = (key) => i18n.t(`site.${key}`);

// 1. Toast Notification
const toastEl = document.querySelector('[data-toast]');
let toastTimer = null;

function showToast(message) {
  if (!toastEl) return;
  toastEl.textContent = message;
  toastEl.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = window.setTimeout(() => {
    toastEl.hidden = true;
  }, 3000);
}

// 2. Responsive navigation
function initNavbar() {
  const toggle = document.getElementById('nav-toggle');
  const bar = toggle.closest('.frame-bar');
  const narrow = window.matchMedia('(max-width: 1279px)');
  const isOpen = () => toggle.getAttribute('aria-expanded') === 'true';
  const close = () => toggle.setAttribute('aria-expanded', 'false');

  narrow.addEventListener('change', close);
  toggle.addEventListener('click', () => {
    toggle.setAttribute('aria-expanded', String(!isOpen()));
    if (isOpen()) bar.querySelector('.frame-links a').focus();
  });

  document.addEventListener('keydown', (event) => {
    if (event.key === 'Escape' && isOpen()) {
      close();
      toggle.focus();
    }
  });

  document.addEventListener('click', (event) => {
    if (isOpen() && (!bar.contains(event.target) || event.target.closest('a'))) close();
  });
}

// 3. Languages
const targets = { i18n: 'textContent', 'i18n-aria': 'ariaLabel', 'i18n-alt': 'alt', 'i18n-title': 'title', 'i18n-href': 'href' };

function applyLocale() {
  document.documentElement.lang = i18n.locale;
  document.title = t('doc.title');
  document.querySelector('meta[name="description"]').content = t('hero.lead');
  for (const [name, property] of Object.entries(targets)) {
    document.querySelectorAll(`[data-${name}]`).forEach((el) => {
      el[property] = t(el.getAttribute(`data-${name}`));
    });
  }
  document.querySelectorAll('[data-i18n-label]').forEach((el) => {
    el.dataset.label = t(el.dataset.i18nLabel);
  });
  document.querySelectorAll('.locale-btn').forEach((btn) => {
    const active = btn.dataset.locale === i18n.locale;
    btn.classList.toggle('active', active);
    btn.setAttribute('aria-pressed', String(active));
  });
  syncPreviewLocale();
}

// The preview pins its language in the URL. Later switches apply in place, so its state is kept.
function syncPreviewLocale() {
  document.querySelector('#preview iframe').contentWindow.dogstackLocale?.set(i18n.locale);
}

// The page itself holds this text, so it is available before any pack has loaded.
const reportFailure = () => showToast(document.querySelector('[data-locale-failed]').textContent);

function initLocaleSwitcher() {
  document.querySelector('.locale-switch').addEventListener('click', async (event) => {
    const tag = event.target.closest('[data-locale]')?.dataset.locale;
    if (!tag) return;
    await i18n.set(tag).catch(reportFailure);
  });
}

// 4. Interactive Workbench Preview
function initWorkbench() {
  const tabs = [...document.querySelectorAll('[data-wb-view]')];
  const panel = document.getElementById('preview');
  const frame = panel.querySelector('iframe');
  const source = new URL(frame.src);
  if (source.searchParams.get('lang') !== i18n.locale) {
    source.searchParams.set('lang', i18n.locale);
    frame.src = source.href;
  }

  function select(tab) {
    for (const item of tabs) {
      item.tabIndex = item === tab ? 0 : -1;
      item.setAttribute('aria-selected', String(item === tab));
    }
    panel.setAttribute('aria-labelledby', tab.id);
    const strip = tab.parentElement;
    const offset = tab.getBoundingClientRect().left - strip.getBoundingClientRect().left;
    if (offset < 0) strip.scrollLeft += offset;
    else if (offset + tab.offsetWidth > strip.clientWidth) strip.scrollLeft += offset + tab.offsetWidth - strip.clientWidth;
  }

  function activate(tab) {
    const view = frame.contentWindow;
    const url = new URL(frame.src);
    const params = new URLSearchParams(view.location.hash.split('?')[1] || url.hash.split('?')[1]);
    const scope = new URLSearchParams();
    for (const key of ['ws', 'project']) {
      const value = params.get(key);
      if (value && value !== 'all') scope.set(key, value);
    }
    url.hash = tab.dataset.wbView + '?' + scope;
    select(tab);
    if (panel.getBoundingClientRect().bottom > window.innerHeight) {
      tab.parentElement.scrollIntoView({ block: 'start' });
    }
    view.location.replace(url.href);
    view.scrollTo(0, 0);
  }

  tabs.forEach((tab, index) => {
    tab.addEventListener('click', () => activate(tab));
    tab.addEventListener('keydown', (event) => {
      const next = {
        ArrowRight: (index + 1) % tabs.length,
        ArrowLeft: (index + tabs.length - 1) % tabs.length,
        Home: 0,
        End: tabs.length - 1,
      }[event.key];
      if (next === undefined) return;
      event.preventDefault();
      tabs[next].focus({ preventScroll: true });
      activate(tabs[next]);
    });
  });

  // Overview links and the product search can also change the active page.
  frame.addEventListener('load', () => {
    syncPreviewLocale();
    const sync = () => {
      const page = frame.contentWindow.location.hash.slice(1).split('?')[0];
      const tab = tabs.find((item) => item.dataset.wbView === page);
      if (tab) select(tab);
    };
    sync();
    new MutationObserver(sync).observe(frame.contentDocument.querySelector('title'), { childList: true });
  });
  document.querySelector('[data-reset-preview]').addEventListener('click', () => {
    frame.contentWindow.location.reload();
  });
}

// 5. Copy Buttons
async function copyText(text) {
  if (navigator.clipboard?.writeText) {
    await navigator.clipboard.writeText(text);
    return true;
  }
  const ta = document.createElement('textarea');
  ta.value = text;
  ta.setAttribute('readonly', '');
  ta.style.position = 'fixed';
  ta.style.opacity = '0';
  document.body.append(ta);
  ta.select();
  const ok = document.execCommand('copy');
  ta.remove();
  return ok;
}

function initCopyButtons() {
  document.addEventListener('click', async (event) => {
    const btn = event.target instanceof Element ? event.target.closest('[data-copy-code]') : null;
    if (!btn) return;

    const text = document.getElementById(btn.dataset.copyCode)?.textContent?.trim();
    if (!text) return;
    try {
      await copyText(text);
      showToast(t('copy.done'));
    } catch {
      showToast(t('copy.failed'));
    }
  });
}

initCopyButtons();
initLocaleSwitcher();
i18n.subscribe(applyLocale);
i18n.onError = reportFailure;
await i18n.start().catch(reportFailure);
delete document.documentElement.dataset.localePending;
initWorkbench();
