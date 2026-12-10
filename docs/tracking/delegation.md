# 執行節點分工任務

依[專案工作台分工任務](../requirements/project-workbench/tasks.md)領取 PW01–PW10，交接時附資料範圍、實際 API、fixture 與可重跑證據。

各角色依[實作計畫](implementation.md)的前置條件接手。共同介面的變更先由整合者更新契約，再通知兩端。以下為預定分工。

| 角色 | 任務與寫入範圍 | 交接成果 |
| --- | --- | --- |
| 整合／架構 | N0、N5、N6；contracts、README、架構與追蹤文件 | 向核心、runtime 與 MCP 提供相同的配置、租約、用量與錯誤範例；彙整 Manager 評估與最終驗收紀錄。 |
| Gateway 核心 | N2 服務端（`cmd/gateway/`、`internal/gateway/` 及對應測試；schema 在 `db/migrations/`） | 交付能力匹配、隔離、冪等用量交易與節點回歸結果，供 runtime 對接。 |
| Runtime／部署 | N2 節點端、N4；runtime、deploy、角色快速指南 | 交付模型路由、兩角色啟動入口及復原流程；向 QA 提供本機與 測試環境 的設定樣板。 |
| Agent 整合 | N3、N5 的 adapter 指南與範例；新增 MCP 入口、skills、examples | 提供共用 Skill、客戶端接線與自訂 Worker 可執行範例；以生命週期契約對接 runtime。 |
| QA | N1、N6 驗證；Playwright 測試、專案內 runner 與測試相依 | 提供 Whippet 相依盤點、隔離環境重現步驟、跨主機來源紀錄與三個客戶端的結果。 |

N0 與 N1 可並行。N0 完成後，核心與 runtime 依契約實作 N2，Agent 整合可同步進行 N3。實機驗收需取得可用的 測試環境 節點憑證、本機 provider 存取權及可保存結果的測試 Project。

## 公司 Agent 分工

| 工作 | 負責範圍 | 交接 |
| --- | --- | --- |
| C1 核心 | 新管理 API、遷移、角色權限、分配查詢及生效設定解析 | 提供 C2 使用的 Go 介面與 C3 使用的 JSON 範例 |
| C2 執行 | HTTP／A2A 送件、Agent 清單、節點派工、Harness／Skill、費率結算、runtime | 接上 C1 的授權決策，驗證重送與取消 |
| C3 管理台 | ui/admin、Playwright 管理流程 | 平台管理與專案受限編輯 |
| C4 整合 | 契約、既有 fixture、文件、完整驗收及清理 | 合併各波並記錄實測 |

## 企業 Agent Gateway

依[實作計畫](implementation.md#企業-agent-gateway)領取工作。每張任務只載入對應規格段落、契約與測試 fixture，回報修改路徑、可重跑驗收及未解依賴。

| 工作／主責 | 寫入範圍與交付 | 交接對象與驗收 |
| --- | --- | --- |
| E0 整合者 | contracts、docs；交付身分矩陣、版本衝突／拒絕、事件範例及保存表 | 核心、UI、QA 共用 [E0 契約與 fixtures](../../contracts/enterprise-e0.md)。第一波門檻待平台簽認。 |
| E1 身分工程 | cmd/gateway、內嵌入口、auth 及角色測試；具名登入、輪替及 scope 判定 | E2/E3/U1 取得相同 actor 與範圍，QA 跑 EA1 |
| E2 配置工程 | company_agents、workspace_agents、遷移與管理端點；交付版本化發布交易與舊資料升級 fixture | UI 依差異、衝突與審核回應接線，QA 跑 EA2 |
| E3 營運資料工程 | audit、admin_tasks、資料保留及匯出；交付查詢條件、事件格式與游標失效處理 | SRE 與 UI 以相同 ID 關聯任務，QA 跑 EA3 |
| E4 SRE | deploy、integration、部署指南；負載腳本、告警、備份與復原演練 | 向平台提交 EA4 實測值、瓶頸與回復步驟 |
| U1 後台工程 | ui/admin、共用元件、Playwright；首波三個角色情境與子路徑深連結 | 先用 E0 fixtures，再以真實身分與 Gateway 跑 EA8 |
| E5 帳務工程 | model_receipts、資料遷移、預算與結算查詢；提供跨週期與重送對帳案例 | UI 接成本頁，路由工程接預留介面，QA 跑 EA5 |
| E6 路由工程 | models、runtime、節點契約；提供可分類故障的測試 provider | 帳務工程核對每次嘗試，QA 跑 EA6 |
| E7 工作流整合 | 與宿主協定、子任務授權、runtime 與工作流檢視 | 宿主驗收副作用與取消，QA 跑 EA7 |
| 各波 QA／整合者 | contracts 與 integration 測試、ui 瀏覽器測試、驗收紀錄 | 先獨立測拒絕／中斷／重試，再驗現有 HTTP、A2A、MCP、離線節點及嵌入式宿主；回填實作計畫 |

E0 契約提供 E1、E3 事件模型、E4 基線及 U1 原型的共用依據。增量遷移依序為 E1 `009`、E2 `010`、E3 `011`、E5 `012`、E6 `013` 及 E7 `014`。E2 的 `010` 建立發布事件欄位，E3 沿用於稽核查詢與外送。E6 沿用 E5 的模型預留、送出授權及對帳。

本輪由 t15w 交付 E0 契約，t15x 負責單／雙實例容量基線及 E4 演練。E1、E2、E3、U1 分別由 t160、t163、t161、t162 實作。E5 由 t164 交付後，t165 與 t166 並行 E6 與 E7。整合者 t15y 保存各波來源與合併 SHA、修正和隔離驗收結果。[各波合併與驗收](implementation.md#各波合併與驗收)

## 三個產品租戶接入

合成 PT-A、PT-B 與 PT-D 重播已交付。PT-C 由各宿主接手，PM 執行 Gateway 隔離與完整整合，站點逐產品簽認。 [接入計畫](implementation.md#三個產品租戶接入) · [重播與交接](../guides/product-tenant-acceptance.md)

| 任務／主責 | 前置與交付 | 驗收 |
| --- | --- | --- |
| PT-A 平台整合 | 與站點確認租戶映射與拓撲，在私有部署設定註冊三個 Project、分配 Agent、設定限域憑證與政策 | 交給宿主各自的探索結果；越界任務查詢回 404 |
| PT-B 知識與 Skill 維護 | 依 PT-A 的產品範圍整理核准共讀矩陣、Worker Skill 版本及每個分配的回復方式 | 與領域端驗公開合成樣本及跨租戶私有樣本，單產品升降版不影響其他分配 |
| PT-C 宿主整合 | 依 PT-A 提供的 API 與合成憑證，三個宿主各自交付持久送件與查詢流程，Bloodhound 補 CI 身分決策 | 交給 QA 原修訂、重試鍵及遮蔽後的 task_id 對照，示範重啟可續查 |
| PT-D 整合 QA／站點負責人 | 收齊 PT-B、PT-C 後按租戶演練撤權、取消、回復及確定性流程 | 逐項回填 PT-1 至 PT-4 的環境、結果與缺口，個別簽認後切換 |

## Harness 與 Skill 管理

[各角色任務、寫入範圍與交接條件](../requirements/agent-resources/delegation.md)

## 終端客戶智能客服消費端

[需求](../requirements/customer-assistant-consumer/spec.md) · [計畫](implementation.md#終端客戶智能客服消費端)

| 任務／主責 | 前置與交付 | 驗收 |
| --- | --- | --- |
| CA-0 整合／架構 | 寫 `interfaces.md`，更新 HTTP v1 契約與 OpenAPI | 核心與宿主對契約無異議 |
| CA-1、CA-2 Gateway 核心 | 依 CA-0 實作串流與掛點；schema 變更依 Flyway 規則 | 契約測試與 `integration/` 合成宿主案例通過 |
| CA-3 Agent 整合 | 建議設定、範例與政策拒絕工具綁定的驗證 | 合成宿主可呼叫；工具綁定被拒；不合 schema 不外流 |
| CA-4、CA-5 QA | 補契約測試鎖欄位與竄改拒絕；三組合成客服 Project 互查 404 | 回填 CA-4、CA-5 結果 |
