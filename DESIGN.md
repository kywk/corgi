---
design-version: 1.0.0
navigation-pattern: sidebar
---

# Corgi 管理台設計

Corgi 是企業 Agent Gateway。管理者在工作區內切換專案，查看待覆核申請、即將到期的 API Key、離線的上游 Agent 與呼叫網址。入口以 Gateway 工作階段和現有頁面清單為準，實際授權由後端判定。[工作台規範](ui/admin/DESIGN.md)列出各頁操作與驗收條件。重建時先完成登入、外框和範圍切換，再以同一份合成資料核對總覽、清單、抽屜與權限。

## 品牌與登入

[完整 logo](ui/admin/src/assets/brand/logo.webp) 與[登入原圖](ui/admin/public/brand/login-art.png)沿用同一幅正式插畫。圖上的數字僅屬插畫，總覽展示實際資料。[導覽 mark](ui/admin/public/brand/mark.svg) 與 [favicon](ui/admin/public/brand/favicon.svg) 都直接使用核准的 corgi.svg，不加白色外框。

桌面左側 55% 淡品牌底色，完整顯示插畫、Corgi 與 Agent Gateway 管理台。右側白底，表單最大 400px，欄位與按鈕至少 48px。800px 以下上下排列，窄版高度不足 741px 時收起插畫，保留品牌與表單。依部署設定提供企業帳號或管理權杖，錯誤在表單內說明。登入保留可用深連結。

## 色票與密度

[樣式來源](ui/admin/src/styles/base.css)限管理台使用，避免影響獨立樣板與嵌入套件的宿主主題。

| CSS 變數 | 數值 |
| --- | --- |
| --color-brand-primary、--color-brand-hover、--color-brand-subtle | #176B83、#10546A、#ECF3F5 |
| --color-surface、--color-background | #FFFFFF、#F5F7FA |
| --color-text-primary、--color-text-secondary、--color-border | #1C293B、#58677A、#DFE5EC |
| --rail | 34% 品牌色與 66% #091629 混色 |
| --sidebar-width、--sidebar-collapsed-width、--header-height | 248、68、64px |
| --good、--warn、--bad（淡底加 -soft） | #14603B／#DFF3E7、#7A4A00／#FDF0D5、#96301F／#FBE9E5 |
| --control、--focus | #8291A3、#B46A00 |
| --radius-sm、--radius-md、--radius-lg | 8、12、16px |
| --spacing-unit、--font-size-body | 4、14px |

Inter、Noto Sans TC 及系統字體依序備援，等寬字用 --mono，不從 CDN 下載。頁名 24、區塊 18、導覽 15、分組 12px。桌面內容外距 24px，760px 以下外距及區塊間距皆為 16px。線性圖示 20px。一般按鈕至少 36px，欄位及清單列以 40px 為基準，多行資訊可增高。觸控主要操作至少 44px。

## 導覽與工作台

- 1280px 起預設展開，961–1279px 預設收合。頂列最左按鈕切換，180ms 過渡，依減少動態效果設定停用。桌面選擇以 corgi.sidebar 保存，禁用儲存時保留當次選擇。收合後以滑鼠或鍵盤焦點查看名稱，標誌返回目前範圍的總覽。
- 960px 以下使用模態抽屜，點背景、選頁或按 Esc 關閉。左下更多功能向上展開，收合時向右上展開。工作區及管理捷徑共用 pagesFor，個人區顯示登入身分與登出。目前頁面的項目自動捲入導覽可視範圍，上下緣以陰影提示還有內容。登出處理中避免重複送出，失敗後重新開啟抽屜或更多功能仍可查看錯誤並重試。Esc 回到觸發鈕。工作區與專案影響查詢和授權，因此保留在頂列，搜尋保留 ⌘K／Ctrl+K。觸控時導覽開關與搜尋按鈕至少 44 × 44px。
- 保留原生表格、窄版卡片、詳情抽屜與確認對話框。雙人覆核保留核准及退回，憑證僅顯示一次，維持未儲存變更防護。狀態搭配文字，成功通知在右上約三秒，錯誤就地呈現，保留重試與進度。

「監控與分析」在成本之後依序放即時監控、Agent 效能、專案使用分析與任務歷程。沿用頂列範圍與搜尋，總覽保留原有管理提醒。比較數值時並列統計單位、分母與期間，缺資料和零值須可區分。這是 Corgi 專屬流程，沿用產品線 1.0.0 側欄、色票與元件。詳見[監控工作台](ui/admin/DESIGN.md#監控與分析)。

## 重建工作台

主內容採單欄網格，靠左，區塊間距 20px。桌面含內距最大 1228px，扣除左右各 24px 後可用 1180px。第一列是頁名和主要操作，接著放範圍說明與白底面板。表單、明細和一次性憑證使用對話框或抽屜，保留原清單位置。

依下表由上到下排列。括號內為網址頁面鍵。總覽不帶頁面鍵。[頁面定義](ui/admin/src/pages.ts)列出欄位順序、篩選、列動作及對應的 REST operationId。

| 群組 | 入口順序 |
| --- | --- |
| 專案管理 | 工作區（workspaces）、專案（projects）、子專案（subprojects）、Access Client（clients）、API Key（keys） |
| AI 管理 | 上游 Agent（agents）、群組（groups）、技能與 Harness（resources）、雙人覆核（reviews） |
| 監控與分析 | 預算（budgets）、成本（costs）、即時監控（monitor-live）、Agent 效能（agent-performance）、專案使用分析（project-usage）、任務歷程（task-history） |
| 系統管理 | 事件訂閱（events）、成員（members）、管理者帳號（users）、稽核（audit） |

- 以 `#agents?ws=demo&project=alpha&q=reader&filter=status%3Doffline&item=a1` 核對深連結。搜尋與篩選取代目前歷史紀錄，換頁只帶範圍。開啟詳情後按上一頁應回到原清單。分頁與一般表格排序只留在元件內。
- 一般清單從上至下為搜尋、篩選、筆數、重新整理、資料列及分頁。桌面點欄名依序升冪、降冪、原始順序，標示 `aria-sort`。容器寬度小於 640px 時，改用欄名在左的卡片及「排序」選單。只列可排序欄，切換方向回第一頁，數字依值、文字依台灣中文自然排序，同值保留原順序。監控報表另依其查詢條件排序。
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
| `components/` | 表格、對話框、選單與分頁 |
| `upstream/`、`monitoring/` | 上游 Agent 與監控的專屬畫面 |
| `generated/` | 由契約產生，不手改 |

## 驗收與聯動

以 WCAG 2.2 AA 為目標，檢查一般文字對比 4.5:1、鍵盤順序、焦點回復、200% 縮放與頁面水平溢位。於 ui 執行 npm run build、npm test。備妥 Playwright 及 Chromium 後執行 node admin/scripts/alignment.cjs。CHROME 指定執行檔，SCREENS 指向既有截圖目錄。使用合成資料檢查 1920、1440、1280、1024、390px 及低高度、窄版，另行驗證實際 Gateway 授權。

共用字體、間距、色彩語意、登入及元件異動須核對 Airedale、Collie、Bloodhound、Charlotte、Corgi、Husky、Pointer、Whippet。側欄異動核對 Whippet、Husky、Corgi、Charlotte、Collie。品牌資產及專屬流程由產品維護。同步修改受影響實作、規格與回歸，記錄例外原因。重大架構或視覺語言變更升主版，新增規範升次版，一致性修正升修訂版。
