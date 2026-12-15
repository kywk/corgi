# 消費端註冊、配給與心跳交接

**下一批為 CR0，先做 CR00、CR01、CR02。** 產品決策 Q1–Q74 已確認。CR0–CR6 共 7 批、19 項任務。已完成設計與開工文件，尚未放行任何實作批次。[可直接使用的接手提示](../requirements/consumer-registration/pm-prompt.md)

## 接手前先核對工作樹

2026-12-16 整理交接時，分支為 `main`，HEAD 是 `e5e8b7b`。這是設計前的程式基準。交接時文件尚未提交，請在同一工作樹執行 `git status -sb`、`git log -1 --oneline`、`git ls-files --others --exclude-standard`，檢查新增與修改的檔案。若已提交，依最新提交與實際檔案核對。只切到該基準或另建乾淨 worktree 會缺少尚未提交的文件。保留工作樹中的既有變更。

先讀[專案規範](../../AGENTS.md)、[開工說明](../requirements/consumer-registration/kickoff.md)、[目標規格](../requirements/consumer-registration/spec.md)和[架構流程圖](../requirements/consumer-registration/architecture.md)。依[計畫](../requirements/consumer-registration/plan.md)、[任務表](../requirements/consumer-registration/tasks.md)及[驗收矩陣](../requirements/consumer-registration/acceptance.md)判定範圍。現行介面查[HTTP v1](../../contracts/http-v1.md)、[OpenAPI](../../contracts/openapi-v1.json)與程式測試。工作包中的範例屬於目標設計。

## 優先釐清現況與目標的差異

| 核對位置 | 接手時應保留的決策 |
| --- | --- |
| [身分契約](../../contracts/agent-consumers.md)、[現有授權結構](../../db/migrations/V10__agent_gateway.sql) | Access Client 跨 Key 保有註冊及配給。每把 Key 的操作取權限交集，任務、成本與流量仍依譜系及主體隔離。 |
| [現有握手](../../internal/gateway/consumer_availability.go)、[配給決策](../adr/0011-consumer-agent-assignment.md) | 現行握手驗證 Project。新握手按需求回覆，空專案可申請，少一個配給不影響其他三個。比對只產生建議，管理者審核、測試並啟用後才能使用。 |
| [版本決策](../adr/0012-resource-and-binding-versions.md)、[治理](../requirements/consumer-registration/governance.md) | 固定資源與配給版本。新版待審時，只有明示仍使用有效舊版的程序可繼續。禁止靜默降版，撤銷優先於快照。 |
| [執行入口](../../internal/gateway/invocation.go)、[A2A](../../contracts/a2a.md) | 原生送件明帶配給 ID 和版本。標準協定無對應欄位時只接受管理者指定的唯一有效對應。所有入口逐次驗權。 |
| [心跳](../requirements/consumer-registration/heartbeat.md)、[SDK](../requirements/consumer-registration/sdk.md) | Q46 更新 Q36 的正常間隔為 10 秒。在線證據最長 30 秒，可用性快取最長 90 秒。分開判定啟用、在線、可送件與可立即執行。失聯不等於 Agent 離線。 |

## CR0 須交付的成果

| 任務 | 先讀與待定工程細節 | 放行證據 |
| --- | --- | --- |
| CR00 契約 | [介面](../requirements/consumer-registration/interfaces.md)、[Manifest](../requirements/consumer-registration/manifest.md)、[資料模型](../requirements/consumer-registration/data-model.md)。盤點現有入口，定版 ID、版本條件、錯誤、JSON Schema、API、三語簽章及 CLI 行為。驗證未保存需求與無探索權的快照查詢、ETag、觀測保留及註冊限流。 | 逐路由身分與權限矩陣、可重現的正反例、契約驗證結果。明列現行與目標差異，未上線的能力不可寫成已提供。 |
| CR01 共用樣本 | 從[首次註冊](../requirements/consumer-registration/fixtures/first.yaml)、[匯出](../requirements/consumer-registration/fixtures/export.json)、[正文摘要](../requirements/consumer-registration/fixtures/hash.json)起步。正文摘要只驗證 UTF-8 位元組。補行為、配給與 Manifest 摘要，含排序、數字、Unicode、換行、上限、同名衝突與越權負例。 | 在 `integration/testdata/consumer-registration/` 提供共用資料及預期結果，Go、Java、Node.js 實際讀取並比對。 |
| CR02 後臺原型 | [操作設計](../requirements/consumer-registration/admin-ux.md)、[產品](../../ui/admin/PRODUCT.md)、[設計](../../ui/admin/DESIGN.md)、[既有原型](../design/agent-platform/project.html)。沿用 A 專案工作台，用三個 Agent、五個 Skill 示範一項可啟用、一項待試跑、一項需修改。 | 在 `docs/design/agent-platform/` 交付可操作原型，驗證權限、部分核准、證據過期、撤銷影響、手機及鍵盤操作，留下元件缺口與瀏覽器結果。正式 React 於 CR5 驗收。 |

先以 CR00 的欄位草案供 CR01 與 CR02 使用，再用三語與畫面測試回修契約。特別驗證 background 每 30 秒加抖動時，不會把正常連線誤報為中斷，也不能延長過期的在線證據。CR0 的工程取值與理由記回相應文件。完成三項放行檢查後再銜接 CR1。

## 驗證與後續交付

- 已檢查 Q1–Q74、AC01–AC18 編號、文件相對路徑、YAML／JSON 解析、五筆正文 SHA-256 及空白格式。Mermaid 尚未實際渲染。
- 未執行新功能、空庫 Flyway、三語 SDK、Gateway、CLI、瀏覽器與整合驗收。AC01–AC18 是必要案例，全部待驗。尚無正式註冊 API、可操作審核原型或新 SDK。
- 各批同步維護受影響契約、三語 README、範例、整合測試和[現行指南](../guides/consumer-integration.md)。[新版消費端設定指南](../guides/consumer-registration.md)仍為預覽，CR6 須以實際可執行範例完成校正並清理舊說明。
- 不建立向下相容層、不保留或轉移舊資料。CR1 直接調整 Flyway 初始化並從隔離空庫執行 migrate、validate。實際本地環境與驗測資料依根規範留在私人入口。

每批結束更新本頁首段與交接基準，記錄已完成任務、實際驗證指令、通過／失敗／略過／待環境驗證、證據位置、未解問題及下一批進入條件。保留未通過項目，避免下一手重複執行已放行工作。
