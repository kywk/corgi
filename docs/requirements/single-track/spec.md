# 單軌重建規格

Corgi 仍在開發階段，沒有需要保留的外部呼叫端或正式資料。本規格把平台收斂為單一產品模型：移除 v1 複合範圍、舊角色、舊模型登錄、Agent 資源 legacy 模式、舊節點協定，以及所有向下相容、資料轉移、回填與退回機制。資料庫一律砍掉重建，schema 改由 Flyway 管理。

介面見[介面設計](interfaces.md)，批次見[實作計畫](implementation.md)，分工見[分工任務](delegation.md)，派工見[開工說明](kickoff.md)，結果記於[驗收紀錄](acceptance.md)，ticket 索引見 [tickets](tickets/README.md)。

## 名詞

| 名詞 | 定義 |
| --- | --- |
| Workspace | 團隊。擁有多個 Project，持有 Provider 授權與團隊層級的角色指派。 |
| Project | Workspace 內的消費端認證、發布、預算與政策邊界。Key、Agent 分配、發布清冊、任務、成本都歸屬於唯一一個 Project。 |
| 範圍（Scope） | `(workspace_id, project_id)`。全平台只有這一種範圍。 |
| 舊軌 | 本次要刪除的一切：v1「Project 包含 Workspace」複合範圍、`gateway_workbench_scope_mappings`、`platform_admin`／`project_admin`／`operator`／`auditor` 角色、Project 層級 v1 模型登錄、資源政策 legacy 模式、舊節點協定、`/v1/admin/workbench` 與 `/v1/workbench` 過渡字首。 |
| 基線 schema | Flyway 的 `V1__baseline.sql`。重建完成時代表目前唯一的資料庫結構。 |

## 問題

| 角度 | 現況 | 問題 |
| --- | --- | --- |
| 資料模型 | 兩套範圍並存。業務資料（Key、Agent、任務、預算、價格）掛在舊複合範圍；新 Workspace／Project 表只有 ID，靠對應表銜接，而對應表只能由 backfill 工具寫入。 | 全新資料庫無法單靠產品 API 建出可用的工作台範圍。 |
| API | `/v1/admin/projects`（61 條）與 `/v1/admin/workbench`（54 條）並存；消費端有 `/v1/tasks` 與 `/v1/workbench/tasks` 兩條送件路徑。 | 呼叫端與管理台要理解兩套語意；契約與測試量加倍。 |
| 授權 | v1 角色與工作台角色並存，靠換算規則互通。 | 權限判定路徑複雜，跨範圍拒絕的驗證面加倍。 |
| 相容負擔 | 59 支遷移、回填指令、過渡旗標、舊 token 格式、中繼資料寬限期、舊版基線與退回演練。 | 每項新功能都要同時處理舊資料與舊呼叫端，開發與驗收成本持續放大。 |
| Schema 管理 | Gateway 啟動時自行套用內嵌遷移，無校驗碼、無清理與重建流程。 | 無法防止已套用的遷移被修改；本地重建需要手動處理。 |

## 解法

1. **單一範圍模型**：Workspace 擁有 Project，Project 成為所有業務資料的歸屬鍵。刪除對應表與舊複合範圍。
2. **單一 API**：管理端以資源路徑 `/v1/admin/workspaces/{workspace_id}/projects/{project_id}/...` 為主軸；消費端以 Project Key 呼叫 `/v1/targets`、`/v1/tasks`。刪除 `/workbench` 過渡字首。
3. **單一授權**：只保留工作台角色與「動作 × 範圍」授權。消費端憑證只有 Project Key。
4. **單一上游**：模型只走 Provider／Model；Agent 資源只有政策強制模式與 v2 清單；節點只走 session。
5. **Flyway**：導入 Flyway，只留一份 `V1__baseline.sql`。Gateway 不再自行遷移，只驗證 schema 版本。
6. **刪除相容層**：回填、報表、過渡旗標、舊格式、寬限期、舊版基線、退回演練、相關文件與規則一併刪除。

## 需求與驗收

| 編號 | 需求 | 可觀察的驗收結果 |
| --- | --- | --- |
| ST-01 範圍 | 只存在 Workspace ⊃ Project 一種範圍。Workspace 與 Project 可由管理 API 直接建立、更新、封存。 | 空資料庫經 Flyway 建立後，只用 API 即可建立 Workspace、Project、Key 並成功送件。資料庫不存在 `gateway_workbench_scope_mappings` 或以 `(project_id, workspace_id)` 舊語意為鍵的表。 |
| ST-02 業務資料歸屬 | Key、Agent 分配、發布清冊、任務、預算、政策、限制、成本、Rudy 資料都以 `(workspace_id, project_id)` 歸屬。 | 同一 Workspace 下兩個 Project 各自發 Key、發布、送件；任一 Project 的 Key 無法探索、送件或讀取另一 Project 的資料，回 404。 |
| ST-03 管理 API | 管理路由只有一套，依 [介面設計](interfaces.md) 的路由表。 | OpenAPI `paths` 與註冊路由完全一致；不存在 `/v1/admin/workbench`、`/v1/workbench`、`/v1/admin/projects` 字首與 `x-corgi-planned-paths`。 |
| ST-04 消費端 API | Project Key 以單一送件路徑呼叫已發布目標；A2A、workflow-runs、資源租約、tool grants 使用同一範圍與可見範圍規則。 | 同一 Project 經 `/v1/tasks` 與 A2A 建立的任務互相可見；跨 Project 皆為 404。 |
| ST-05 授權 | 只保留 superadmin、ai manager、workspace admin、workspace manager、business manager、audit 角色。Key 只有 `consumer` 用途。 | 舊角色名稱出現在任何請求或設定時被拒；跨範圍寫入一律拒絕，契約測試涵蓋每個角色。 |
| ST-06 模型與成本 | 模型以 Provider ID ＋ Model ID 識別。價格版本掛在 Provider 模型上，收據保存價格版本與幣別。 | 不存在 Project 層級 v1 模型登錄與 `legacy_model` 成本來源；同一 Project 的成本、帳本、統計可對帳。 |
| ST-07 Agent 資源 | 所有 Project 固定採政策強制模式，只接受 v2 資源清單。 | 不存在 legacy 模式、模式切換、政策轉移 preview／activate API；節點回報 v1 清單時拒絕註冊。 |
| ST-08 節點 | 節點只透過 session（WebSocket，網路不允許時長輪詢）連線。 | 不存在舊節點協定與「session 失敗退回舊協定」的程式路徑；WebSocket 被拒時改用長輪詢仍可運作。 |
| ST-09 消費端治理 | 消費端治理功能（譜系、輪替重疊期、期限、中繼資料、暫停、Project 狀態、申請單、外洩通報、交接、複核、閒置、Key 成本與警示、流量、事件出口、治理設定）全部保留並改掛新範圍。 | 原 CG-01～CG-23 的功能驗收以新範圍重跑通過；過渡機制（下表 ST-12）不存在。 |
| ST-10 Flyway | Schema 只由 Flyway 管理，只有一份 `V1__baseline.sql`。Gateway 不執行 DDL，啟動時檢查 Flyway 版本與預期一致，否則拒絕啟動。 | `flyway migrate` 於空資料庫成功；`flyway validate` 通過；版本不符時 Gateway 啟動失敗並說明原因。測試與 compose 都以 Flyway 建立 schema。 |
| ST-11 管理台 | 管理台只呼叫單軌 API，Workspace 切換與 Project 頁面涵蓋 Key、治理、發布、成本、任務。 | 管理台原始碼不再呼叫已刪除的路徑；建置、單元測試、390px 與鍵盤檢查通過。 |
| ST-12 相容層移除 | 下列項目全部刪除：遷移 001–059 與內建遷移器、回填與報表指令、過渡旗標、譜系為空的舊規則、補期限、環境補登、中繼資料寬限期、token v1 格式、舊版基線、退回演練、legacy fixture、相容與升級文件。 | 全 repo 搜尋 `legacy`、`backfill`、`Deprecation`、`scope_mappings`、`project_admin`、`platform_admin`、`/workbench/` 只剩[驗收紀錄](acceptance.md)允許清單內的命中。 |
| ST-13 文件與規則 | 契約、規格、指南、examples、integration、AGENTS.md 只描述單軌產品，並寫入 Flyway 規範。 | 文件連結檢查通過；AGENTS.md 不再要求保留相容或舊版基線。 |

## 決策

| 編號 | 決策 | 理由 |
| --- | --- | --- |
| D1 | 採工作台模型（Workspace ⊃ Project）為唯一模型。 | 與 [PW-01](../project-workbench/SPEC.md) 一致；舊複合範圍只是過渡。 |
| D2 | 路由採乾淨資源路徑，刪除 `/workbench` 字首；消費端用 `/v1/targets`、`/v1/tasks`。 | 新產品不承擔過渡命名。 |
| D3 | 實際導入 Flyway，只留 `V1__baseline.sql`；之後所有 schema 變更都是新的 Flyway 版本檔。 | 使用者指示；取得校驗碼、版本紀錄與標準清理流程。 |
| D4 | 重建期間（整合分支合併回 `develop` 前）`V1__baseline.sql` 可修改；合併後凍結，之後只能新增 `V2__...` 以後的檔案。 | 重建期間各 ticket 會調整自己的表，不值得為尚未發布的 schema 產生遷移鏈。 |
| D5 | 消費端治理 01–17 的功能全部保留並改掛新範圍；只刪過渡機制。 | 使用者指示。 |
| D6 | Key 只有消費端用途。移除 `project_admin` Key；自動化管理改用具名 actor 的 LDAP 會話或 bootstrap 憑證。 | 管理授權只有一套。 |
| D7 | 預算、限制、政策、Project 狀態都在 Project 上；不再有「多個 Workspace 共用的 Project 設定」。 | 舊 Project 的設定在新模型中拆到各 Project。 |
| D8 | 價格版本掛在 Provider 模型（平台層級），收據保存價格版本。 | 取代 Project 層級 v1 模型價格；需要 Project 特價時另開需求。 |
| D9 | 保留：外部 MCP 伺服器協定版本協商、WebSocket 不可用時改用長輪詢、Key 輪替重疊期、webhook secret 輪替雙簽章。 | 這些是對外互通或產品功能，不是我們自己的向下相容。 |
| D10 | 不提供任何舊資料轉換工具。既有開發或本地環境一律清空後以 Flyway 重建。 | 使用者指示。 |

## 測試決策

- 契約測試：OpenAPI 與註冊路由一致；每個角色 × 動作 × 範圍的允許與拒絕表。
- PostgreSQL 測試：由 Flyway 建立範本資料庫，每個測試複製出獨立資料庫；不再由 Gateway 自行建表。
- 跨範圍拒絕：每個 Project 層級資源至少一個「同 Workspace 另一 Project」與「另一 Workspace」的 404 測例。
- 整合測試：以 compose 從空資料庫啟動，經 Flyway 建表後，只用 API 走完「建 Workspace → 建 Project → 授權 Provider → 分配與發布 Agent → 發 Key → 送件 → 查成本與稽核」。
- 刪除舊軌時，同時刪除只驗證舊軌的測試；不保留「舊行為仍可用」類型的測試。

## 不在範圍

- 舊資料匯出、轉換或保存。
- 新功能需求（除了為讓單軌可用而必要的 Workspace／Project 建立與封存 API）。
- 正式環境部署與實機驗收（記為尚待環境驗證）。
