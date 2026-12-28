// Corgi 官方網站互動腳本（零外部依賴，遵循 Modern Web Guidance）

// 1. Live region toast 通知（沿用管理台右上 3 秒通知語彙）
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

// 2. 響應式導覽列（Modern Web Guidance navbar 模式：無固定斷點，依實際寬度量測）
function initNavbar() {
  const header = document.querySelector('[data-site-header]');
  const inner = header?.querySelector('.header-inner');
  const menu = document.getElementById('site-menu');
  if (!header || !inner || !menu) return;

  let lastCollapsedWidth = 0;

  function syncLayout(force = false) {
    const isWide = header.classList.contains('is-wide');
    const currentWidth = header.clientWidth;
    if (!force && !isWide && currentWidth <= lastCollapsedWidth) {
      return;
    }

    const wasOpen = !isWide && typeof menu.matches === 'function' && menu.matches(':popover-open');
    header.classList.add('is-measuring', 'is-wide');
    menu.removeAttribute('popover');

    const fits = inner.scrollWidth <= inner.clientWidth;

    if (!fits) {
      header.classList.remove('is-wide');
      menu.setAttribute('popover', 'auto');
      lastCollapsedWidth = currentWidth;
      if (wasOpen && typeof menu.showPopover === 'function') {
        try {
          menu.showPopover();
        } catch {
          // 忽略瀏覽器不支援 popover 時的例外
        }
      }
    } else {
      lastCollapsedWidth = 0;
    }

    requestAnimationFrame(() => {
      header.classList.remove('is-measuring');
    });
  }

  // 點擊窄版 popover 內的錨點連結後自動關閉選單
  menu.addEventListener('click', (event) => {
    const link = event.target instanceof Element ? event.target.closest('a') : null;
    if (!link) return;
    if (!header.classList.contains('is-wide') && typeof menu.hidePopover === 'function') {
      try {
        menu.hidePopover();
      } catch {
        // 已關閉時略過
      }
    }
  });

  if (typeof ResizeObserver !== 'undefined') {
    const ro = new ResizeObserver(() => syncLayout(false));
    ro.observe(header);
    ro.observe(menu);
  }
  syncLayout(true);
}

// 3. 互動式管理台預覽（總覽 / 上游 Agent / 雙人覆核 / 即時監控 + 專案範圍切換）
const DEMO_SCOPES = {
  alpha: {
    caption: '範圍：平台營運部 / 文件分析（alpha） · 以下為合成示範資料',
    tasks: '1,428',
    rate: '99.4%',
    p95: '4.82 秒',
    slots: '18 / 24',
    catalog: 'https://gateway.example.com/v1/projects/alpha/agents',
    mcp: 'https://gateway.example.com/v1/projects/alpha/mcp',
  },
  qa: {
    caption: '範圍：平台營運部 / 品質檢查（qa-suite） · 以下為合成示範資料',
    tasks: '612',
    rate: '98.7%',
    p95: '3.15 秒',
    slots: '9 / 12',
    catalog: 'https://gateway.example.com/v1/projects/qa-suite/agents',
    mcp: 'https://gateway.example.com/v1/projects/qa-suite/mcp',
  },
};

function initWorkbench() {
  const wb = document.querySelector('[data-workbench]');
  if (!wb) return;

  const tabs = Array.from(wb.querySelectorAll('[data-wb-view]'));
  const panels = Array.from(wb.querySelectorAll('[data-wb-panel]'));

  function selectView(viewName) {
    for (const tab of tabs) {
      const selected = tab.dataset.wbView === viewName;
      tab.setAttribute('aria-selected', String(selected));
    }
    for (const panel of panels) {
      panel.hidden = panel.dataset.wbPanel !== viewName;
    }
  }

  for (const tab of tabs) {
    tab.addEventListener('click', () => {
      if (tab.dataset.wbView) selectView(tab.dataset.wbView);
    });
  }

  // 專案範圍切換
  const projectSelect = wb.querySelector('[data-wb-project]');
  if (projectSelect) {
    projectSelect.addEventListener('change', () => {
      const scope = DEMO_SCOPES[projectSelect.value] || DEMO_SCOPES.alpha;
      const caption = wb.querySelector('[data-scope-caption]');
      if (caption) caption.textContent = scope.caption;

      for (const [key, value] of Object.entries({
        tasks: scope.tasks,
        rate: scope.rate,
        p95: scope.p95,
        slots: scope.slots,
      })) {
        const el = wb.querySelector(`[data-kpi="${key}"]`);
        if (el) el.textContent = value;
      }

      const catalogEl = wb.querySelector('[data-endpoint="catalog"]');
      const mcpEl = wb.querySelector('[data-endpoint="mcp"]');
      if (catalogEl) catalogEl.textContent = scope.catalog;
      if (mcpEl) mcpEl.textContent = scope.mcp;

      showToast(`已切換示範範圍：${projectSelect.options[projectSelect.selectedIndex].text}`);
    });
  }

  // 雙人覆核示範互動
  const reviewList = wb.querySelector('[data-review-list]');
  const resetBtn = wb.querySelector('[data-reset-reviews]');

  function updatePendingCount() {
    if (!reviewList) return;
    const pending = reviewList.querySelectorAll('[data-review-status].badge-warn').length;
    const pill = wb.querySelector('[data-pending-count]');
    const badge = wb.querySelector('[data-pending-badge]');
    if (pill) {
      pill.textContent = String(pending);
      pill.hidden = pending === 0;
    }
    if (badge) {
      badge.textContent = String(pending);
      badge.className = pending > 0 ? 'badge badge-warn' : 'badge badge-good';
    }
  }

  if (reviewList) {
    reviewList.addEventListener('click', (event) => {
      const btn = event.target instanceof Element ? event.target.closest('[data-review-action]') : null;
      if (!btn) return;
      const item = btn.closest('[data-review-id]');
      const statusEl = item?.querySelector('[data-review-status]');
      if (!item || !statusEl) return;

      const decision = btn.getAttribute('data-review-action');
      if (decision === 'approved') {
        statusEl.textContent = '已核准';
        statusEl.className = 'badge badge-good';
        showToast('示範覆核已核准：已模擬原子更新消費端探索目錄。');
      } else {
        statusEl.textContent = '已退回';
        statusEl.className = 'badge badge-bad';
        showToast('示範覆核已退回：已保留草稿供申請人修正。');
      }
      for (const actionBtn of item.querySelectorAll('[data-review-action]')) {
        actionBtn.setAttribute('disabled', 'true');
      }
      updatePendingCount();
    });
  }

  if (resetBtn && reviewList) {
    resetBtn.addEventListener('click', () => {
      for (const item of reviewList.querySelectorAll('[data-review-id]')) {
        const statusEl = item.querySelector('[data-review-status]');
        if (statusEl) {
          statusEl.textContent = '待覆核';
          statusEl.className = 'badge badge-warn';
        }
        for (const actionBtn of item.querySelectorAll('[data-review-action]')) {
          actionBtn.removeAttribute('disabled');
        }
      }
      updatePendingCount();
      showToast('已重設雙人覆核示範狀態。');
    });
  }
}

// 4. 快速開始與 SDK 分頁（Modern Web Guidance tabs 模式：selection follows focus + hidden="until-found"）
function initCodeTabs() {
  const containers = document.querySelectorAll('[data-tabs]');
  for (const root of containers) {
    const tablist = root.querySelector('[role="tablist"]');
    const tabs = Array.from(root.querySelectorAll('[role="tab"]'));
    const panels = Array.from(root.querySelectorAll('[role="tabpanel"]'));
    if (!tablist || !tabs.length) continue;

    function activateTab(selectedTab, focusTab = false) {
      for (let i = 0; i < tabs.length; i += 1) {
        const tab = tabs[i];
        const panel = panels[i];
        const isSelected = tab === selectedTab;
        tab.setAttribute('aria-selected', String(isSelected));
        tab.toggleAttribute('focusgroupstart', isSelected);
        tab.tabIndex = isSelected ? 0 : -1;

        if (panel) {
          if (isSelected) {
            panel.removeAttribute('hidden');
            panel.tabIndex = 0;
          } else {
            panel.setAttribute('hidden', 'until-found');
            panel.removeAttribute('tabindex');
          }
        }
      }
      selectedTab.scrollIntoView({ block: 'nearest', inline: 'nearest' });
      if (focusTab) selectedTab.focus();
    }

    // 初始化 tabindex 以支援未實作 focusgroup 的瀏覽器
    const initial = tabs.find((t) => t.getAttribute('aria-selected') === 'true') || tabs[0];
    activateTab(initial, false);

    tabs.forEach((tab, index) => {
      tab.addEventListener('click', () => activateTab(tab, false));
      tab.addEventListener('keydown', (event) => {
        if (event.key === 'ArrowRight') {
          event.preventDefault();
          activateTab(tabs[(index + 1) % tabs.length], true);
        } else if (event.key === 'ArrowLeft') {
          event.preventDefault();
          activateTab(tabs[(index - 1 + tabs.length) % tabs.length], true);
        } else if (event.key === 'Home') {
          event.preventDefault();
          activateTab(tabs[0], true);
        } else if (event.key === 'End') {
          event.preventDefault();
          activateTab(tabs[tabs.length - 1], true);
        }
      });
    });

    // 支援瀏覽器 Ctrl+F 搜尋 hidden="until-found" 內容時自動切換分頁
    panels.forEach((panel, index) => {
      panel.addEventListener('beforematch', () => {
        activateTab(tabs[index], false);
      });
    });
  }
}

// 5. 複製按鈕（端點與程式碼區塊）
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
    const btn = event.target instanceof Element ? event.target.closest('[data-copy-target], [data-copy-code]') : null;
    if (!btn) return;

    let text = '';
    const endpointKey = btn.getAttribute('data-copy-target');
    const codeId = btn.getAttribute('data-copy-code');

    if (endpointKey) {
      text = document.querySelector(`[data-endpoint="${endpointKey}"]`)?.textContent?.trim() || '';
    } else if (codeId) {
      text = document.getElementById(codeId)?.textContent?.trim() || '';
    }

    if (!text) return;
    try {
      await copyText(text);
      showToast('已複製到剪貼簿。');
    } catch {
      showToast('無法存取剪貼簿，請手動選取複製。');
    }
  });
}

initNavbar();
initWorkbench();
initCodeTabs();
initCopyButtons();
