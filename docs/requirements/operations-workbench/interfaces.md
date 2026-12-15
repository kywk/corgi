# 系統介面與資料一致性

[規格](spec.md) · [B0 逐入口盤點](baseline.md) · [原始工作台矩陣](../project-workbench/integration.md) · [HTTP v1](../../../contracts/http-v1.md) · [OpenAPI](../../../contracts/openapi-v1.json)。本文記錄設計與驗收目標。實際請求與回應請依 HTTP v1 的待辦與啟用計畫、[模型批次變更](../../../contracts/workbench-providers-v1.md)、[Rudy 確認](../../../contracts/rudy-apply-v1.md)和[單線流程](../../../contracts/linear-workflow-v1.md)。

## 執行邊界

```mermaid
flowchart LR
  A[導覽與總覽] --> Q[範圍化讀取]
  B[精靈及視覺編輯] --> D[領域草稿與差異]
  R[Rudy 側欄] --> Q
  R --> D
  D --> C[預檢與具名確認]
  Q --> G[Gateway 授權]
  C --> G
  G --> S[領域服務及原有覆核]
  S --> P[(PostgreSQL)]
  S --> W[受管工作與收據]
  S --> E[稽核及狀態讀回]
```

- 在 `ui/admin` 保留路由、session、領域 client 與操作對照，`ui/packages/design-system` 只放無業務知識的步驟、差異、狀態與排序控制。共用元件不自行推測權限。
- 讀取鍵含部署、actor、有效指派版本、完整範圍、資源與篩選。變更後取消在途請求並增加世代，只接收同一世代的回應。收到撤權立即清掉相關內容，停止輪詢，重新取得 session。變更後讓相關清單、詳情、總覽與 Rudy 證據失效。
- 路由只保存公開識別碼與可分享的篩選。偏好僅保存版面鍵、順序與收藏頁鍵，依部署與帳號隔離，拒絕持久化敏感資料。匿名或無法儲存時使用記憶體。所有偏好重載時重新驗權。
- 共用錯誤映射依現行契約。401 重新登入，403 缺動作，404 隱蔽或不存在，409 依 reason 區分版本、額度、狀態與重送。429 依服務指示退避。逾時與 5xx 保留失敗或未知，讀取可重試，寫入先查回。領域結果優先於 HTTP 成功碼。

## B0 盤點時的介面及缺口

以下省略 `/v1/admin`，W 表示 `/workspaces/{workspace_id}`，P 表示 `W/projects/{project_id}`。動作列為主要檢查，具名、版本與附加條件仍依各領域契約。

| 批次 | 現行介面 | 邊界及新增工作 |
| --- | --- | --- |
| B1 | `/session`、`/session/ldap`、`/effective-permissions`、`/governance-settings` | 以 session 導覽，治理寫入驗 `governance.settings.write`。登入來源限制站內可辨識路由 |
| B2 | `/statistics`、`/tasks`、`/costs`、`/providers`、`/nodes/availability`、`/release-inbox`、`/workspaces/{workspace_id}/api-keys`、`/rudy/chat/settings` | 各來源分別驗權，不能從統計權推得服務或稽核權。缺少跨分頁一致待辦時新增 I1 |
| B3 | `/providers/{provider_id}`、其 `sync`、`models`、`credentials`，`W/provider-grants`、`W/models` | `provider.read`、`provider.settings.write`、`provider.grant.write`、`agent.write` 分開。首次接入可用 `/rudy/gateway` 專用流程。依賴預覽及一般接入草稿見 I2 |
| B4 | `POST W/projects`、`GET P`、`PUT P/policy`、`P/agents`、`P/publication`、`P/rehearsals` 下的操作 | 核對 `project.write`、`agent.write`、`evaluation.run`、`release.publish` 等。進度與範本續作見 I3 |
| B5 | `/tasks/{id}/diagnostics`、`W/rudy/model-diagnosis`、`/rudy/chat/turns`、`W/rudy/conversations`、`/rudy/workspaces/preflights` | 對話、證據與操作分離。依 I4 逐一接入領域服務 |
| B6 | `/company-agents`、`/agent-resources`、`P/agents`、`P/publication/drafts`、`P/publication/effective-resources`、`P/rehearsals/runs` | 編輯草稿與有效投影分開。Group 以發布契約保存，不新增平行的前端群組庫 |
| B7a | `GET /workflow-runs`、`GET /workflow-runs/{run_id}`、`POST /workflow-runs/{run_id}/approval` | 僅指定且可核准者以 workflow_version 與 approval_version 核准。派工、補件、回報仍由宿主依消費端契約執行 |
| B7b | 目前沒有通用定義管理及執行契約 | I5 先通過契約與宿主驗收，再提供可發布畫布 |

## I1　總覽與待辦

總覽沿用現行讀取。即時服務預設每 15 秒刷新，隱藏分頁暫停，回前景與手動更新時合併同鍵請求。連續兩次刷新週期未成功標記過期，保留最後成功時間。歷史統計跟隨區間與 UTC 半開區間篩選。禁止以單頁清單推算總數。

`GET /v1/admin/operations/inbox`。輸入範圍、類別、游標及筆數。回傳 `as_of, sources[], items[], next_cursor`。來源提供種類、狀態、最後成功時間與可用總數。項目包含種類、完整範圍、來源識別、事件版本、嚴重度、時間、原因碼和可導覽的物件鍵。伺服器先逐來源驗權再計數及分頁。未授權來源完全省略，失敗來源無總數，所有來源失敗顯示不可判定。游標綁定範圍、條件與快照，撤權後不可重用。

| 來源 | 納入與解除 |
| --- | --- |
| 服務 | 啟用但不可用的 Provider，恢復或停用後退出 |
| 任務 | 所選期間內失敗的任務連回原始證據。歷史失敗獨立列示，不因打開頁面就當作已修復 |
| 預算 | 依現行 warning、shadow 或 hard 狀態，回到正常或新週期重算 |
| 審核 | 依目前可處理的收件匣，過期、撤回或已決退出 |
| Key | 遵守治理契約的到期提示期間與狀態，輪替後按實際 Key 重算，不回傳秘密 |

以類別、完整範圍及來源物件鍵去重，保留最新事件。先排服務不可用與硬上限，再排需處理的審核、警告及歷史異常，同級以發生時間遞減、穩定鍵破同分。禁止由前端枚舉全平台專案逐筆拉 Key。首版採查詢投影，無人工結案狀態。

## I2　接入、依賴及批次寫入

依[模型來源](../../../contracts/workbench-providers-v1.md)與[出站連線](../outbound-sessions/interfaces.md)。OpenAI 相容與 inbound MCP 由 Gateway 依端點同步。outbound 不填 endpoint、不主動同步，先確認建立服務及核發一次性憑證，再等外部服務連線與宣告清冊。這一步已有持久寫入，離開不能暗示已撤銷。服務已啟用與模型對 Workspace 可選分開顯示。

- 首次 OpenAI 草稿沿用 Rudy。一般接入若需先存，明示「建立供應商」再同步，不能假裝最後一步才建立。若不能對停用來源探索，需先確認影響，不能背景啟用。一般暫存欄位只留記憶體，續作從已建立服務開始。若需保存未建立來源，先補專用草稿契約。
- `POST /v1/admin/providers/{provider_id}/model-changes/preview` 傳入模型及目標啟用值，回傳可見依賴、影響是否完整、每項觀察版本與預檢識別。名稱、數量均不得洩漏隱蔽專案。看不到完整影響時明示未知，若授權不足則阻擋修改。
- 同前綴 `/apply` 逐項核對預檢、權限、版本與冪等鍵；每項獨立交易及稽核。回傳成功、失敗、衝突及未執行。只重試未完成項，衝突須重新預檢。不得用無條件的模型 PUT 模擬版本保護。供應商層 `expected_version` 不等同模型版本。
- 實際推論須先取得適用的驗證配額或費用預估並明確確認。無對應測試能力時只顯示清冊狀態。未知用量依原收據對帳，不自動發第二次。

## I3　範本與進度

範本以版本化宣告定義必要能力、可選資源、限制與測試條件。首版隨前端發布，不能包含憑證、實體部署 ID 或自動擴權指令。對話需可呼叫目標，文件與程式再要求對應已授權技能，自動化需符合當期流程契約。空白只建專案。缺資源列出替代或交接，版本變動須重新比較。

1. 確認建立時以 `POST W/projects` 送名稱與選填的 Slug。正式 ID 由資料庫產生。回應遺失先重讀該 Workspace 的專案清單，無法確認歸屬時停止，不依名稱猜測或自動重送。Rudy 操作依原預覽查回套用收據。
2. `GET/PUT P/setup` 只保存範本鍵、範本版本、選擇的資源參照、修訂及最後修改者。以 `project.write` 編輯計畫，依各來源讀權過濾參照。PUT 要求 expected_revision。建立成功但計畫寫入失敗時返回既有專案補選，不重建。其他角色按自己的動作完成領域設定。
3. 以專案現況、授權、固定版本、限制、試跑收據及發布清冊重算每個步驟。狀態為未完成、受阻、等待、通過、失效、不適用或未知。分母排除不適用，分子僅計通過。看不到資訊時標示部分可見。計畫不能代替實際設定。
4. 配置完成後依契約選合法測試。路由演練只驗證選路。要求已發布版本的評估在發布前標示等待，須另經核准流程後才可執行。測試成功與下游已能送件分列，後者還需有效發布、身分及政策。

## I4　Rudy 操作對照

| 動作 | 執行方式 |
| --- | --- |
| 任務與模型診斷 | 唯讀證據，引用來源與時間。只能導覽至前端已註冊的目標 |
| 建立 Workspace | 沿用 `/rudy/workspaces/preflights/{preflight_id}/apply`，保留原確認與覆核 |
| 建立 Project | 只建基本資料，重用 I3，成功後前往該專案。精靈後續步驟分別授權 |
| 專案預算 | 驗 `budget.write` 及可讀現況，限定專案與幣別。區分 UTC 日／月、shadow／hard、警示／上限，金額用整數 micros 的十進位字串。`PUT P/cost-budgets/{currency}` 必須帶 expected_version，與側欄共用版本檢查 |
| Rudy 排序 | 具名平台管理範圍，沿用 `PUT /rudy/chat/settings` 的 expected_version、confirmed、實測證據及資料政策。排序不改變資料政策 |
| 憑證、Key、審批、發布及清單外操作 | 只導覽至合法的專用頁面。模型輸出一律視作建議 |

側欄使用 `POST /v1/admin/rudy/actions/previews`、`POST /v1/admin/rudy/actions/previews/{id}/apply`、`GET /v1/admin/rudy/actions/previews/{id}`。限定 Project 建立、預算與客服排序三個具型別動作，禁止動態 method、URL、SQL 或任意欄位。既有 Workspace 維持原路徑。一般表單與側欄共用領域驗證和版本控制。

- 預覽由使用者選取的結構化欄位產生。伺服器重新解析目標，綁定具名 actor、範圍、動作、正規化輸入摘要、現況版本、證據及期限。回傳差異、影響、核准要求與 expires_at。預設有效 10 分鐘，不超過證據期限。過期、換範圍、修改或撤權需重做。
- 確認只送預覽 ID、明確確認與 request_id。再驗 actor、範圍、權限、版本及覆核。領域異動、冪等收據與稽核在同一交易。預算所有寫入者共用版本，缺版本先加契約及遷移。並發確認只允許一次成功，同鍵同內容讀原結果，異內容拒絕。若需覆核只建立申請。
- 結果含執行狀態、目標、結果版本及可見的稽核參照。回應遺失按預覽 ID 查詢，權限仍需有效。不得記錄對話全文、原始憑證或未遮罩輸入。固定排錯不依賴模型。送至模型的內容限政策允許的授權摘要。

## I5　通用流程擴充邊界

B7a 保持[固定兩步試點](../../../examples/workflow-pilot/README.md)語意。B7b 以 P 下的 workflow-definitions 管理草稿、預檢、核准、發布與不可變版本。先定義宿主依版本啟動及查詢的獨立契約，不能把新圖送進固定兩步端點。

- 定義含範圍、穩定節點 ID、種類、固定目標版本、輸入輸出映射、邊、逾時及覆核規則。畫布座標與執行順序分離。伺服器檢查唯一入口出口、全可達、無環、入出度、型別相容、資源與成本上界。禁止腳本及任意外部呼叫。
- 執行固定發布快照，逐步重驗授權與緊急封鎖，先預留再派工。run、節點及嘗試有穩定鍵，重送同一步不重複產生副作用。核准綁定結果版本及截止時間。取消停止後續派工，已送達且結果未知的動作先對帳。工作、收據與稽核可互查。
- 儲存層新增資料一律走 [Flyway](../../../db/flyway.toml)。B0 不預占版本。每批列出新增表、唯一約束、作用範圍索引、證據保存與清除規則，由負責人維護初始結構並從空庫驗證。不得在 Gateway 或測試手寫建表。
