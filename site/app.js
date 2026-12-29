// Corgi Official Website — Interactive Preview, Responsive Drawer & Bilingual i18n (en default + zh-TW)

const LOCALE_KEY = 'corgi.site.locale';

const DICT = {
  en: {
    'doc.title': 'Corgi — Enterprise Agent Gateway (A2A v1.0 & MCP)',
    'a11y.skip': 'Skip to main content',
    'a11y.langSwitch': 'Language switcher',
    'nav.core': 'Core Value',
    'nav.workbench': 'Workbench',
    'nav.architecture': 'Architecture',
    'nav.quickstart': 'Quick Start',
    'nav.demo': 'Live Demo',
    'a11y.home': 'Corgi Home',
    'a11y.nav': 'Primary navigation',
    'a11y.tabs': 'Workbench preview views',
    'hero.title': 'Control which AI agents each app can use',
    'hero.lead': 'A support app and an internal review tool may share an AI gateway but need different agents. Platform teams set permissions per project in Corgi, which checks each request before routing it to an approved agent.',
    'hero.artAlt': 'Corgi checks access before routing requests to agents. Figures are illustrative.',
    'cv.title': 'From access to audit',
    'cv.c1Title': 'Limit access by project',
    'cv.c1Desc': 'An app with an API key limited to Document Analysis cannot read a Quality Check task, even if it knows the task ID.',
    'cv.c2Title': 'Review before release',
    'cv.c2Desc': 'When a new version of the summarization agent is ready, another administrator can approve or reject the release. Submitters cannot approve their own requests.',
    'cv.c3Title': 'Trace each task',
    'cv.c3Desc': 'If a task fails, look up its ID in Task history and check which agent handled each attempt and why it failed.',
    'wb.title': 'Workbench preview',
    'wb.desc': 'This preview uses synthetic data. Open Dual review, find the request from engineer.lin and select 核准 (Approve) to open the confirmation dialog.',
    'ar.title': 'Architecture',
    'ar.summary': 'Request routing and deployment modes',
    'ar.desc': 'Apps call Corgi via A2A v1.0 or MCP. Agents call your LLM gateway directly. Corgi never stores model API keys.',
    'ar.modesTitle': 'Deployment modes',
    'ar.mColRole': 'Responsibilities',
    'ar.m1Role': 'All three roles in one process',
    'ar.m2Role': 'Admin UI, REST API, catalog and outbound connections',
    'ar.m3Role': 'Agent Cards, A2A and project MCP',
    'ar.m4Role': 'Lease recovery, webhooks and monitoring rollups',
    'qs.title': 'Quick start',
    'qs.s1Title': '1. Configure',
    'qs.s1Desc': 'Set up PostgreSQL, Redis and keys.',
    'qs.s2Title': '2. Migrate',
    'qs.s2Desc': 'Apply the schema with Flyway.',
    'qs.s3Title': '3. Start',
    'qs.s3Desc': 'Run all roles together.',
    'qs.codeHead': 'From the repository root',
    'qs.setup': 'Export the variables in gateway.env.example first.',
    'qs.docsTitle': 'Guides and API',
    'qs.d1Title': 'Go, Node.js and Java SDKs',
    'qs.d2Title': 'Connect an agent',
    'qs.d3Title': 'OpenAPI 3.1 (v1)',
    'qs.d4Title': 'Deployment and configuration',
    'hero.ctaDemo': 'Launch Live Demo',
    'wb.openDemo': 'Open Live Demo',
    'wb.navOverview': 'Overview',
    'wb.navAgents': 'Upstream agents',
    'wb.navReviews': 'Dual review',
    'wb.navMonitor': 'Live monitoring',
    'wb.rvReset': 'Reset preview',
    'wb.history': 'Task history',
    'wb.frame': 'Interactive workbench with synthetic data',
    'ar.mColFlag': 'Flag',
    'ar.mDefault': 'Default',
    'common.copy': 'Copy',
    'footer.aria': 'Footer links',
  },
  'zh-TW': {
    'doc.title': 'Corgi — 企業級 Agent Gateway（A2A v1.0 & MCP）',
    'a11y.skip': '跳到主要內容',
    'a11y.langSwitch': '語言切換',
    'nav.core': '核心價值',
    'nav.workbench': '工作台預覽',
    'nav.architecture': '部署架構',
    'nav.quickstart': '快速開始',
    'nav.demo': '線上展示',
    'a11y.home': 'Corgi 首頁',
    'a11y.nav': '主導覽',
    'a11y.tabs': '工作台預覽分頁',
    'hero.title': '決定每個應用程式能用哪些 AI Agent',
    'hero.lead': '客服系統和內部審查工具共用 AI 服務，卻需要不同的 Agent。平台團隊可在 Corgi 依專案設定權限，讓每筆請求只送往獲准的 Agent。',
    'hero.artAlt': 'Corgi 確認權限後將請求送往 Agent，圖中數字僅供示意。',
    'cv.title': '從授權到稽核',
    'cv.c1Title': '限制專案存取',
    'cv.c1Desc': '若系統的 API 金鑰僅限「文件分析」專案使用，即使知道「品質檢查」的任務 ID，也無法讀取該任務。',
    'cv.c2Title': '發布前雙人覆核',
    'cv.c2Desc': '新版摘要 Agent 送審後，另一位管理者可核准上線或退回申請，送審人不能自行核准。',
    'cv.c3Title': '追蹤任務結果',
    'cv.c3Desc': '任務失敗時，用任務 ID 查詢「任務歷程」，逐次核對負責執行的 Agent 和失敗原因。',
    'wb.title': '工作台預覽',
    'wb.desc': '預覽使用合成資料。切到「雙人覆核」，找到 engineer.lin 的申請，點選「核准」開啟確認視窗。',
    'ar.title': '系統架構',
    'ar.summary': '請求路由與部署模式',
    'ar.desc': '應用程式透過 A2A v1.0 或 MCP 呼叫 Corgi。Agent 直接連線至企業的 LLM Gateway，Corgi 不保存模型 API 金鑰。',
    'ar.modesTitle': '部署模式',
    'ar.mColRole': '職責',
    'ar.m1Role': '同一程序執行以下三種角色',
    'ar.m2Role': '管理台、REST API、目錄與外連通道',
    'ar.m3Role': 'Agent Card、A2A 與專案 MCP',
    'ar.m4Role': '租約回收、Webhook 投遞與監控彙總',
    'qs.title': '快速開始',
    'qs.s1Title': '1. 準備環境',
    'qs.s1Desc': '設定 PostgreSQL、Redis 與金鑰。',
    'qs.s2Title': '2. 遷移資料庫',
    'qs.s2Desc': '用 Flyway 建立資料表。',
    'qs.s3Title': '3. 啟動服務',
    'qs.s3Desc': '一次啟動所有角色。',
    'qs.codeHead': '在儲存庫根目錄執行',
    'qs.setup': '先依 gateway.env.example 設定並匯出環境變數。',
    'qs.docsTitle': '指南與 API',
    'qs.d1Title': 'Go、Node.js 與 Java SDK',
    'qs.d2Title': '接入上游 Agent',
    'qs.d3Title': 'OpenAPI 3.1 契約（v1）',
    'qs.d4Title': '部署與設定',
    'hero.ctaDemo': '開啟線上展示',
    'wb.openDemo': '開啟線上展示',
    'wb.navOverview': '總覽',
    'wb.navAgents': '上游 Agent',
    'wb.navReviews': '雙人覆核',
    'wb.navMonitor': '即時監控',
    'wb.rvReset': '重設預覽',
    'wb.history': '任務歷程',
    'wb.frame': '合成資料互動工作台',
    'ar.mColFlag': '參數',
    'ar.mDefault': '預設',
    'common.copy': '複製',
    'footer.aria': '頁尾連結',
  },
};

let currentLocale = 'en';
try {
  if (localStorage.getItem(LOCALE_KEY) === 'zh-TW') currentLocale = 'zh-TW';
} catch {
  // ignore storage errors
}

const t = (key) => DICT[currentLocale][key] ?? DICT.en[key] ?? key;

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

// 2. Responsive Topbar Navigation (<= 960px drawer with Escape focus restore)
function initNavbar() {
  const toggle = document.getElementById('nav-toggle');
  const nav = document.getElementById('site-nav');
  if (!toggle || !nav) return;

  const narrow = window.matchMedia('(max-width: 960px)');

  function syncNav() {
    const isNarrow = narrow.matches;
    nav.hidden = isNarrow;
    toggle.setAttribute('aria-expanded', 'false');
    toggle.setAttribute('aria-label', currentLocale === 'zh-TW' ? '開啟主導覽' : 'Open navigation menu');
  }

  syncNav();
  narrow.addEventListener('change', syncNav);

  toggle.addEventListener('click', () => {
    const expanded = toggle.getAttribute('aria-expanded') === 'true';
    toggle.setAttribute('aria-expanded', String(!expanded));
    nav.hidden = expanded;
    if (!expanded) {
      nav.querySelector('a, button')?.focus();
    }
  });

  nav.addEventListener('click', (event) => {
    if (!narrow.matches) return;
    if (event.target instanceof Element && event.target.closest('a')) {
      nav.hidden = true;
      toggle.setAttribute('aria-expanded', 'false');
    }
  });

  document.addEventListener('keydown', (event) => {
    if (event.key === 'Escape' && narrow.matches && !nav.hidden) {
      nav.hidden = true;
      toggle.setAttribute('aria-expanded', 'false');
      toggle.focus();
    }
  });

  document.addEventListener('click', (event) => {
    if (!narrow.matches || nav.hidden) return;
    if (event.target instanceof Node && !toggle.contains(event.target) && !nav.contains(event.target)) {
      nav.hidden = true;
      toggle.setAttribute('aria-expanded', 'false');
    }
  });
}

// 3. Bilingual Switcher (en default + zh-TW)
function applyLocale(locale) {
  currentLocale = locale === 'zh-TW' ? 'zh-TW' : 'en';
  document.documentElement.lang = currentLocale === 'zh-TW' ? 'zh-Hant-TW' : 'en';
  document.title = t('doc.title');
  document.querySelector('meta[name="description"]').content = t('hero.lead');

  try {
    localStorage.setItem(LOCALE_KEY, currentLocale);
  } catch {
    // ignore storage errors
  }

  document.querySelectorAll('[data-i18n]').forEach((el) => {
    const key = el.getAttribute('data-i18n');
    if (key && DICT[currentLocale][key]) {
      el.textContent = DICT[currentLocale][key];
    }
  });

  document.querySelectorAll('[data-i18n-aria]').forEach((el) => {
    const key = el.getAttribute('data-i18n-aria');
    if (key && DICT[currentLocale][key]) {
      el.setAttribute('aria-label', DICT[currentLocale][key]);
    }
  });

  document.querySelectorAll('[data-i18n-alt]').forEach((el) => {
    const key = el.getAttribute('data-i18n-alt');
    if (key && DICT[currentLocale][key]) {
      el.setAttribute('alt', DICT[currentLocale][key]);
    }
  });

  document.querySelectorAll('[data-i18n-label]').forEach((el) => {
    const key = el.getAttribute('data-i18n-label');
    if (key && DICT[currentLocale][key]) {
      el.setAttribute('data-label', DICT[currentLocale][key]);
    }
  });

  document.querySelectorAll('.locale-btn').forEach((btn) => {
    const active = btn.getAttribute('data-locale') === currentLocale;
    btn.classList.toggle('active', active);
    btn.setAttribute('aria-pressed', String(active));
  });

  const toggle = document.getElementById('nav-toggle');
  if (toggle) {
    toggle.setAttribute('aria-label', currentLocale === 'zh-TW' ? '開啟主導覽' : 'Open navigation menu');
  }

  document.querySelector('[data-i18n-title]').title = t('wb.frame');
}

function initLocaleSwitcher() {
  document.querySelectorAll('.locale-btn').forEach((btn) => {
    btn.addEventListener('click', () => {
      applyLocale(btn.getAttribute('data-locale'));
    });
  });
}

// 4. Interactive Workbench Preview
function initWorkbench() {
  const tabs = [...document.querySelectorAll('[data-wb-view]')];
  const panel = document.getElementById('preview');
  const frame = panel.querySelector('iframe');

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
      showToast(currentLocale === 'zh-TW' ? '已複製到剪貼簿。' : 'Copied to clipboard.');
    } catch {
      showToast(currentLocale === 'zh-TW' ? '無法存取剪貼簿，請手動選取複製。' : 'Clipboard unavailable; please copy manually.');
    }
  });
}

initNavbar();
initLocaleSwitcher();
initWorkbench();
initCopyButtons();
applyLocale(currentLocale);
