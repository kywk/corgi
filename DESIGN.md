---
design-version: 1.6.1
navigation-pattern: sidebar
---

# Corgi 管理台設計

> **共用設計以 [DogStack](https://github.com/kywk/DogStack) 為準。** 任何介面、版型或樣式工作開始前，必須先讀 DogStack 的 [DESIGN.md](https://github.com/kywk/DogStack/blob/main/DESIGN.md)（本機位於 `~/workspace/DogStack`）。嚴格共用層與本檔衝突時，以 DogStack 為準。本專案的 `ui/admin/src/styles/dogstack.css` 、`ui/admin/public/theme.js`、`ui/admin/src/i18n/dogstack-i18n.*` 與 `ui/admin/scripts/dogstack-i18n-check.mjs` 由 DogStack 同步，禁止直接修改；共用元件的異動先改 DogStack，再同步回來。主色由本專案的 `--color-brand-*` 覆寫。

本檔只記 Corgi 的規則、保留差異與官網規格。

Corgi 是企業 Agent Gateway。管理者在工作區內切換專案，查看待覆核申請、即將到期的 API Key、離線的上游 Agent 與呼叫網址。入口以 Gateway 工作階段和現有頁面清單為準，實際授權由後端判定。[工作台規範](ui/admin/DESIGN.md)列出各頁操作與驗收條件。重建時先完成登入、外框和範圍切換，再以同一份合成資料核對總覽、清單、抽屜與權限。

## 品牌與登入

登入頁與 README 使用同一幅 HERO。[登入插畫](ui/admin/src/assets/brand/hero.webp)由[原圖](docs/assets/brand/hero.png)縮為寬 1280px 的 WebP，更換 HERO 時一併重新產生。[導覽 mark](ui/admin/public/brand/mark.svg) 與 [favicon](ui/admin/public/brand/favicon.svg) 都直接使用核准的 corgi.svg，不加白色外框。

桌面左側 55% 為 `.ds-art`，兩種主題都用淡品牌底色與深色字，置中完整顯示插畫、Corgi 與 Agent Gateway 管理台。右側隨主題使用面板底色，表單最大 400px，欄位與按鈕至少 48px。800px 以下上下排列，窄版高度不足 741px 時收起插畫，保留品牌與表單。依部署設定提供企業帳號或管理權杖，錯誤在表單內說明。右上角「顯示設定」開啟主題選單，窄版在插畫上方預留按鈕位置。登入保留可用深連結。

## 色票與密度

[樣式來源](ui/admin/src/styles/base.css)限管理台使用，避免影響獨立樣板與嵌入套件的宿主主題。

| CSS 變數 | 淺色 | 深色 |
| --- | --- | --- |
| --color-brand-primary、--color-brand-hover、--color-brand-subtle | #176B83、#10546A、#ECF3F5 | #6FC0D8、混 30% 白、16% 混面板底色 |
| --color-surface、--color-background | #FFFFFF、#F5F7FA | DogStack 深色底盤 |
| --color-text-primary、--color-text-secondary、--color-border | #1C293B、#58677A、#DFE5EC | DogStack 深色底盤 |
| --rail | 34% 品牌色與 66% #091629 混色 | #0C1B24，右側加分隔線 |
| --sidebar-width、--sidebar-collapsed-width、--header-height | 248、68、64px | 相同 |
| --control | #8291A3 | --ds-dark-field |
| --ds-art-ground | #ECF3F5 | 相同 |

狀態色、焦點、字型、字級、圓角與控制項高度取自 DogStack。桌面內容外距 24px，760px 以下 16px。導覽圖示 20px，清單列至少 40px，多行資訊可增高。字型不從 CDN 下載。

### 深色主題

- 顏色寫成 `light-dark(淺色, 深色)`，集中在 `base.css`，元件只引用變數。主色實心按鈕的文字用 `--ds-on-accent`。
- `index.html` 與 `demo.html` 在 `<head>` 載入 `public/theme.js`（由 DogStack 同步，禁止直接修改）。它不帶雜湊檔名，Gateway 以 `no-cache` 提供。
- [顯示設定](ui/admin/src/preferences.tsx)由登入頁與「更多功能」共用，主題在第一列，語言在第二列。
- 收合側欄的名稱提示與成功通知在深色下改用中性底色，避免與頁面底混在一起。
- 趨勢圖與熱力圖用 `--action`、`--surface` 混色，切換時由 CSS 直接換色。
- 官網與可嵌入的 `ui/packages/design-system`、`ui/starter` 維持淺色。官網內嵌預覽以 `?theme=light` 固定。

### 介面語言

- 管理台提供繁體中文與英文，規則見 DogStack 的語言章節。語言狀態只讀寫 `window.dogstackLocale`，切換立即套用，選單保持開啟，未送出的輸入保留。
- 文字放在 `ui/admin/locales/<語言>/<功能>.json`，由 DogStack 的 `dogstack-i18n.js` 讀取。原文與預設語言是繁體中文。畫面以 `scope('功能')` 取得 `t()`，鍵先查該功能，再查 `common.json`。條件判斷與送出值只用代碼，不用譯文。
- 新增語言時建立同名的檔案、加進 `manifest.json`，並在 `index.html` 與 `demo.html` 的 `data-locales` 列出，不必改程式。月份寫法、列舉分隔與句中名稱的大小寫由各語言包的 `common.json` 以 `format.` 開頭的鍵決定。`npm run check:locales` 核對鍵、參數與清單，已納入建置。
- 預設語言隨主程式載入，其他語言各一個檔案，選用後才下載，載入完成才換畫面。失敗時維持目前語言並提供重試。
- 契約的列舉值集中在 `terms.json`，欄位名稱在 `labels.json`。沒有收錄的代碼照原文顯示。
- Gateway 的錯誤附 `code` 與 `params` 時，由 `server.json` 顯示譯文。沒有代碼或譯文時照原文顯示，中文介面一律用原文。代碼與原文定義在 `internal/platform/explain`，測試確保與契約的 `x-messages` 一致。Demo 的錯誤使用 `demo.json`。
- 官網連到文件時，網址放在 `site/locales/<語言>/site.json` 的 `link.` 鍵，讀者會開到同語言的版本。沒有該語言的文件時填英文版。文件本身的雙語規則見[開發與驗證](docs/guides/development.md#文件)。
- 使用者資料、Agent 產出、JSON 與 Demo 合成資料不翻譯。CSV 欄名維持契約欄位，不隨語言改變。

| 中文 | English | 中文 | English |
|---|---|---|---|
| 管理台 | console | 企業帳號 | Company account |
| 專案／子專案 | Project／Subproject | 雙人覆核 | Dual review |
| 上游 Agent | Upstream Agent | 群組 | Group |
| 工頭／工班 | Manager／Worker | 直連／外連 | Direct／Outbound |
| 技能 | Skill | 掛載 | Mount |
| 認領／暫停（Key） | Claim／Pause | 輪替／撤銷 | Rotate／Revoke |
| 改派 | Reassigned | 執行嘗試 | Attempt |

### 與 DogStack 的差異

| 保留項目 | 理由 |
| --- | --- |
| 資料表 `.table` 與表格面板 `.panel` | 跨列比較需要密集列高、排序、分頁與窄版卡片。表格貼齊面板兩側，首欄對齊標題 |
| 監控查詢列 `.mon-query` | 條件要標出單位與時區，欄名放在欄位上方，按「套用查詢」才送出 |
| 統計列 `.mon-grid`、趨勢圖與熱力圖 | 監控專屬。以分欄線區隔，不疊卡片 |
| 詳情抽屜 | 查看單筆後要回到原清單位置，不改成 `.ds-detail` 整頁版面。內部任務用 `.ds-tabs` |
| 即時監控維持單頁 | 佇列、槽位與任務要同時觀看 |
| 列動作 `.menu`、快速選單 `.palette`、勾選清單 | 需要動作、搜尋或多選。外觀比照 DogStack 下拉選單 |

## 導覽與工作台

- 1280px 起預設展開，961–1279px 預設收合。頂列最左按鈕切換，180ms 過渡，依減少動態效果設定停用。桌面選擇以 corgi.sidebar 保存，禁用儲存時保留當次選擇。收合後以滑鼠或鍵盤焦點查看名稱，標誌返回目前範圍的總覽。
- 960px 以下使用模態抽屜，點背景、選頁或按 Esc 關閉。左下更多功能向上展開，收合時向右上展開。工作區及管理捷徑共用 pagesFor，個人區顯示登入身分與登出。目前頁面的項目自動捲入導覽可視範圍，上下緣以陰影提示還有內容。登出處理中避免重複送出，失敗後重新開啟抽屜或更多功能仍可查看錯誤並重試。Esc 回到觸發鈕。工作區與專案影響查詢和授權，因此保留在頂列，搜尋保留 ⌘K／Ctrl+K。手機觸控時導覽開關與搜尋按鈕至少 44 × 44px。
- 保留原生表格、窄版卡片、詳情抽屜與確認對話框。雙人覆核保留核准及退回，憑證僅顯示一次，維持未儲存變更防護。狀態搭配文字，成功通知在右上約三秒，錯誤就地呈現，保留重試與進度。

「監控與分析」在成本之後依序放即時監控、Agent 效能、專案使用分析與任務歷程。沿用頂列範圍與搜尋，總覽保留原有管理提醒。比較數值時並列統計單位、分母與期間，缺資料和零值須可區分。這是 Corgi 專屬流程，詳見[監控工作台](ui/admin/DESIGN.md#監控與分析)。

### 產品側欄共用規則 / Product sidebar

- 桌面頂列高 64px。收合鈕位於主內容頂列首位，距側欄右緣 20px，垂直置中。36×36px 按鈕，1px 分隔色框、8px 圓角、表面底色。正式版與完整 Demo 使用 Pointer 原版雙態箭頭。展開時用 `panel-close` 左箭頭「收合側欄」，收合時用 `panel-open` 右箭頭「展開側欄」。SVG 22×22px、viewBox 0 0 24 24、無填色、currentColor 1.8 圓端圓角。切換時同步更新可讀名稱與 aria-expanded。
- 展開寬 248px，收合寬 68px。保留品牌、主要導覽與底部功能的圖示、目前位置、鍵盤操作及可讀名稱，滑鼠或鍵盤聚焦時顯示提示。手機保留抽屜。
- 產品品牌圖用品牌底色與側欄區隔，無常駐邊框、白底外框或外圈陰影。保留鍵盤焦點環。
- 展開時底部功能選單彈層左右各內縮 14px（248px 側欄內為 220px），對齊觸發鈕，長內容可捲動。收合時在圖示旁開啟可讀寬度選單，限制在視窗內。支援 Escape 與外部點擊關閉。

Desktop uses a 64px header and a 248px or 68px sidebar. Center the first 36px square button 20px from the sidebar edge. Use the original 22px Pointer SVG in the product and full Demo. Show the left arrow (`panel-close`) when expanded and the right arrow (`panel-open`) when collapsed. Update the accessible name and aria-expanded together. Keep the brand mark unframed, preserve keyboard focus and show compact labels on hover or focus. Align the scrollable menu with its trigger at 14px insets, or open beside the compact rail. Keep the mobile drawer.

## 重建工作台

主內容單欄靠左，依序為頁首、分頁、工具列與內容，間距由 DogStack 元件提供。桌面含內距最大 1228px，扣除左右各 24px 後可用 1180px。表單、明細和一次性憑證使用對話框或抽屜，保留原清單位置。

依下表由上到下排列。括號內為網址頁面鍵。總覽不帶頁面鍵。[頁面定義](ui/admin/src/pages.ts)列出欄位順序、篩選、列動作及對應的 REST operationId。

| 群組 | 入口順序 |
| --- | --- |
| 專案管理 | 工作區（workspaces）、專案（projects）、子專案（subprojects）、Access Client（clients）、API Key（keys） |
| AI 管理 | 上游 Agent（agents）、群組（groups）、技能與 Harness（resources）、雙人覆核（reviews） |
| 監控與分析 | 預算（budgets）、成本（costs）、即時監控（monitor-live）、Agent 效能（agent-performance）、專案使用分析（project-usage）、任務歷程（task-history） |
| 系統管理 | 事件訂閱（events）、成員（members）、管理者帳號（users）、稽核（audit） |

- 以 `#agents?ws=demo&project=alpha&q=reader&filter=status%3Doffline&item=a1` 核對深連結。搜尋與篩選取代目前歷史紀錄，換頁只帶範圍。開啟詳情後按上一頁應回到原清單。表格的頁碼與排序只留在元件內。監控分頁以 `filter` 內的 `tab` 保存，預設分頁省略。
- 一般清單的工具列左側是筆數，右側依序為搜尋、篩選、重新整理，下方接表格與頁碼。沒有資料時以空狀態取代表格面板。桌面點欄名依序升冪、降冪、原始順序，標示 `aria-sort`。容器寬度小於 640px 時，改用欄名在左的卡片及「排序」選單。只列可排序欄，切換方向回第一頁，數字依值、文字依台灣中文自然排序，同值保留原順序。監控報表另依其查詢條件排序。
- 清單每頁 50 筆，監控的比較與即時表 25 筆，分布表 10 筆。每個導覽項目使用不同圖示，圖形定義在[品牌元件](ui/admin/src/brand.tsx)。
- 專案清單用「文件分析」「品質檢查」驗收三種順序，開啟第一筆、關閉、切換專案。再以快速選單搜尋上游 Agent，驗證無結果、中文狀態與英文別名。登出失敗要能重試，換成受限帳號後確認成員與管理者帳號入口消失。

## 前端結構

React 與 TypeScript 以 Vite 建置，不使用路由、狀態或圖表套件。重建時保留以下分工。

| 位置（ui/admin/src） | 職責 |
| --- | --- |
| `pages.ts`、`resource-page.tsx` | 以資料定義一般清單頁，新增頁面優先擴充定義 |
| `router.ts`、`scope.ts` | hash 網址與工作區、專案範圍 |
| `resources.ts`、`api.ts` | 共用讀取快取、取消請求、CSRF 與錯誤 |
| `form-schema.ts`、`form.tsx` | 由 OpenAPI 產生的表單結構 |
| `components/` | 表格、對話框、選單與分頁。`Tabs` 輸出 `ds-tabs`，`Switch` 輸出 `ds-switch` |
| `styles/` | 管理台樣式，最後載入 `dogstack.css` |
| `upstream/`、`monitoring/` | 上游 Agent 與監控的專屬畫面 |
| `demo/`、`demoFetch.ts` | Demo 的合成資料與請求攔截。回應型別取自契約，每個讀取操作都要有資料，缺漏時編譯失敗 |
| `i18n/`、`../locales/` | 語言包的讀取與各語言的文字 |
| `generated/` | 由契約產生，不手改 |

## 驗收與聯動

以 WCAG 2.2 AA 為目標，檢查一般文字對比 4.5:1、鍵盤順序、焦點回復、200% 縮放與頁面水平溢位。於 ui 執行 npm run build、npm test。備妥 Playwright 及 Chromium 後執行 node admin/scripts/alignment.cjs。CHROME 指定執行檔，SCREENS 指向既有截圖目錄。使用合成資料檢查 1920、1440、1280、1024、390px 及低高度、窄版，並在 1440 與 390px 核對主題切換、記住選擇、跟隨系統與深色文字對比，以及語言切換、下載失敗重試與逐頁英文介面（殘留中文、截斷），另行驗證實際 Gateway 授權。

登入與未收錄於 DogStack 的共用規則異動須核對 Airedale、Collie、Bloodhound、Charlotte、Corgi、Husky、Pointer、Whippet。側欄異動核對 Whippet、Husky、Corgi、Charlotte、Collie。品牌資產及專屬流程由產品維護。同步修改受影響實作、規格與回歸，記錄例外原因。重大架構或視覺語言變更升主版，新增規範升次版，一致性修正升修訂版。

## 官網設計規範 / Website Design Specification

### 1. 原始碼與建置入口 / Source & Build Entrypoint
- **繁體中文**：官方網站原始碼位於 `site/`（`index.html`、`styles.css`、`frame.css`、`app.js`、`locales/`、`assets/brand/`），建置入口為 `node scripts/build-site.mjs --out _site`，會一併建置 `ui/admin` 合成資料示範版（`ui/admin/vite.demo.config.ts`）至 `_site/demo/`；靜態檢查執行 `node scripts/verify-site.mjs --dir _site`。
- **English**: The official website source lives in `site/` (`index.html`, `styles.css`, `frame.css`, `app.js`, `locales/`, `assets/brand/`). `node scripts/build-site.mjs --out _site` assembles the static site and bundles the isolated synthetic Admin Demo (`ui/admin/vite.demo.config.ts`) into `_site/demo/`; `node scripts/verify-site.mjs --dir _site` validates the built artifact.

- 使用 Playwright 與 Chrome，從本機伺服器驗證建置結果。With Playwright and Chrome, serve the build locally and run `node scripts/verify-site-browser.mjs http://127.0.0.1:8080/`.

### 官網排版與預覽 / Website typography and preview

官網共用規格（產品工作台及其預覽內容沿用產品規格）。Shared website rules. Product screens retain their own typography.

- 頂列 / Header: 64px. Mark 34×34px, radius 10px, shadow `0 0 0 1.5px rgb(255 255 255 / 0.70)`, no padding, background or version badge. Brand 20px/700, gap 10px.
- 內文 / Main content: centered, max-width 1280px, 24px minimum gutter per side.
- 字型 / Fonts: `"Inter", "Noto Sans TC", "PingFang TC", "Microsoft JhengHei", system-ui, sans-serif`. Code: `ui-monospace, "SFMono-Regular", Menlo, Consolas, monospace`. Local fonts only. Root 100% (16px default).
- 正文 / Body: 14px/1.6, weight 400. H1: `clamp(1.75rem, 1.2rem + 2vw, 2.65rem)`/1.24, 700, tracking -0.025em. Lead: 0.98rem/1.75, 400. H2: `clamp(1.3rem, 1.05rem + 0.9vw, 1.7rem)`/1.32, 700, tracking -0.02em. H3: 16px/1.4, 700.
- 導覽與按鈕 / Nav and actions: 14px/600. Language switch: 12px/600. Caption 12px/400. Code 13px/1.6.
- 功能分頁 / Feature tabs: horizontal scrolling, 0.35rem gap, 44px minimum height, 0.55rem 0.95rem padding, 0.9rem/600, 3px brand underline on selection. Arrow keys, Home/End and visible focus. Synthetic data only.

### 2. 頂部導覽列契約（參照 Bloodhound 與 Pointer）/ Top Navigation Bar Contract
- **繁體中文**：
  - 採用 64px 黏性頂列（`.site-header`），背景使用產品主色 `--color-brand-primary`（`#176B83`）、文字為 `#FFFFFF`，提供至少 4.5:1 對比度（實測超過 5.9:1）。
  - 左側品牌區依共用規格顯示 mark.svg 與 Corgi。
  - 每個主要章節導覽連結前皆配置 18px 內嵌線性 `<svg>` 圖示；右側依序配置分段式語言切換器（`role="group"`，`EN` / `繁中`，參照 Pointer）、`Live Demo`（`./demo/`，`data-nav-demo="true"`）與 `GitHub`（`https://github.com/kywk/corgi`）。
  - 低於 1280px 收合為漢堡選單（`#nav-toggle`），支援點擊與 `Escape` 關閉並回復焦點至觸發鈕；桌機 `1440x900` 與行動版 `390x844` 皆不得出現水平溢位。
- **English**:
  - Sticky `64px` topbar (`.site-header`) modeled on Bloodhound using `--color-brand-primary` (`#176B83`) background and `#FFFFFF` foreground text.
  - The brand anchor uses mark.svg and Corgi as specified above.
  - Every primary `<nav>` link places an inline 18px stroke `<svg>` icon before its text label. Right-aligned controls (`margin-inline-start: auto`) render the segmented `EN` / `繁中` language switcher (modeled on Pointer), `Live Demo` (`./demo/`, `data-nav-demo="true"`), and `GitHub` (`https://github.com/kywk/corgi`).
  - Viewports `< 1280px` collapse into a responsive menu (`#nav-toggle`) supporting click-outside and `Escape` dismissal with focus restoration and zero horizontal overflow at `1440x900` and `390x844`.

### 3. 首頁內容與順序 / Homepage content and order
- **繁體中文**：保留五段錨點。首屏 `#top` 用短標題說明能控制哪些應用程式可用哪些 Agent，一句說明如何依專案授權路由。保留品牌插畫，主按鈕開啟 Demo，次按鈕前往快速開始。`#core-value` 最多三個短例，涵蓋專案隔離、雙人覆核與任務追蹤。省略重複徽章和痛點清單。`#workbench` 以雙語功能分頁切換同一個 iframe 內的管理台 Demo，Demo 語言跟著官網，隱藏側欄，保留專案切換、覆核與重設，預覽角色與完整 Demo 分開。`#architecture` 用預設收合的原生 `<details>` 說明路由、模型責任邊界與部署模式。`#quickstart` 提供三步驟、可複製指令與指南。初始 HTML 與英文語言包一致，繁中切換保留互動狀態。
- **English**: Keep five anchors in order. At `#top`, state which agents an app can use and explain project authorization in one sentence. Keep the illustration, lead with Live Demo and offer Quick Start as the only secondary action. Limit `#core-value` to three short examples covering project isolation, peer approval and task tracing. Omit duplicate badges and pain lists. At `#workbench`, bilingual tabs switch views in one Demo iframe that follows the website language. Hide the sidebar, keep project selection, reviews and reset, and isolate the preview role from the full Demo. Put routing, model responsibilities and deployment modes in a closed native `<details>` at `#architecture`. End with three steps, copyable commands and guides at `#quickstart`. Initial HTML matches the English dictionary. Language changes preserve interaction state.

### 4. 雙語範圍、零外部 CDN 與多角色 Demo 登入 / Bilingual Scope, Zero CDN & Role-Selector Demo
- **繁體中文**：
  - 官網預設以英文載入（`<html lang="en">`），點擊頂列 `繁中` 即時切換全頁至繁體中文（`<html lang="zh-TW">`），雙語範圍涵蓋官網與本 `DESIGN.md`。內嵌 Demo 以 `?lang=` 固定語言並在切換時同步，不改動管理台自己的語言選擇。官網文字放在 `site/locales/`，格式與管理台相同，語言按鈕由建置腳本依 `manifest.json` 產生（按鈕文字取 `short`），只下載目前語言。
  - 嚴禁載入任何外部 CDN 字體或腳本（`Inter`、`Noto Sans TC` 與系統字體依序備援）。
  - `Live Demo`（`./demo/`）採純前端合成資料攔截（`ui/admin/src/demoFetch.ts`），僅在傳入 `demoIdentities` 時於登入頁顯示 `<select id="demo-identity">`，提供 `Super Admin`（`superadmin`）、`Workspace Admin`（`workspace admin`）與 `Auditor (Read-Only)`（`audit`）三種 `WorkspaceRole` 登入體驗，不影響正式生產建置與其他管理台頁面。
- **English**:
  - The homepage loads in English (`<html lang="en">`) by default and switches all website sections, preview controls and website aria labels to Traditional Chinese (`zh-TW`) in-place when clicking `繁中`. Bilingual alignment is scoped to the homepage and `DESIGN.md`; the embedded Demo pins its language with `?lang=` and follows later switches without changing the console's saved choice. Website text lives in `site/locales/` in the console's pack format. The build script generates the language buttons from `manifest.json`, using `short` as the label, and only the current language is downloaded.
  - Zero external CDN fonts or scripts are allowed.
  - `Live Demo` (`./demo/`) runs an isolated synthetic-data build (`ui/admin/src/demoFetch.ts`). Only when `demoIdentities` is supplied does `login.tsx` render `<select id="demo-identity">` for `superadmin`, `workspace admin`, and `audit` (`WorkspaceRole`), preserving production login and core admin pages untouched.

[Demo 入口](ui/admin/src/demoMain.tsx)先安裝合成請求攔截，再載入正式管理台的 main.tsx。[建置腳本](scripts/build-site.mjs)用同一份 Demo 產生 preview.html，僅加入 [preview.js](site/preview.js) 的獨立記憶體 superadmin 工作階段與 [preview.css](site/preview.css) 的隱藏側欄、開關及內容置中規則。官網分頁依 hash 換頁。側欄驗收使用完整 Demo，官網品牌圖維持頂列規範。

The Demo installs synthetic fetch before loading the production admin entry. Its iframe shares the built bundle, starts with a private in-memory superadmin session and uses website tabs in place of sidebar controls. Test the sidebar in the full Demo. Website branding follows the header rules above.

### 5. 跨專案同步治理要求 / Cross-Project Synchronization Requirement
- **繁體中文**：任何重大設計異動（包含字體、間距、色彩語意、頂部導覽列／側欄結構、登入框架、雙語切換契約與共用元件），皆須同步檢視並更新關聯七個專案（`airedale` 含 Collie、`bloodhound`、`charlotte`、`corgi`、`husky`、`pointer`、`whippet`）之官網、`DESIGN.md` 與驗證測試。
- **English**: Major design changes—including typography, spacing, semantic colors, navbar/shell architecture, login framework, bilingual switching contract, and shared components—MUST be synchronized across all seven related projects (`airedale` incl. Collie, `bloodhound`, `charlotte`, `corgi`, `husky`, `pointer`, `whippet`), their `DESIGN.md` specifications, and regression checks.

### 官網共用版心 / Shared website frame v1

- 七站共用同一份 `frame.css`，最後載入。頂列、首屏、各節（含預覽）及頁尾各使用一層 `.site-frame`，背景可滿版。以可用頁寬減 48px，上限 1280px，水平置中，不再加左右內距。1440px 時左右界為 80 / 1360，1280px 時為 24 / 1256。
- 頂列高 64px，34px 品牌圖靠左，導覽與品牌間隔 24px，操作列靠右。低於 1280px 改為右側選單。首屏欄寬 11:9，間隔 48px，900px 以下含 900px 改單欄。產品預覽內部保留原生版型。
- Load the identical frame.css last across all seven sites. Use one centered frame per header, hero, section, preview and footer. Cap content at 1280px with 24px minimum gutters. Align the brand left and controls right in a 64px bar. Collapse navigation below 1280px and stack the 11:9 hero at 900px or narrower. Keep product layouts inside previews.

### 官網文字渲染 / Website text rendering

七站沿用 Husky 的原生文字渲染。共用 frame.css 管理字型、合成字重、平滑方式、字距與行高。品牌 20px/700、字距 -0.025em，導覽和操作連結 14px/600，語系 12px/600，行高均為 1.6。導覽圖示 18px，操作列高 36px，語系按鈕高 30px。不得在個站另設字型平滑或合成策略。驗收須比對最終渲染和相同文字的筆畫。
Use native rasterization and the shared frame.css typography across all seven sites. Check rendered glyphs and computed styles in both languages, including navigation and controls.
