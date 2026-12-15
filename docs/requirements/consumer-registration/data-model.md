# 資料模型與 Flyway

此頁為邏輯模型。CR00 實體對照見末節。用正式 ID 關聯，Slug 只供解析。唯有 Flyway 寫入結構。

```mermaid
erDiagram
    WORKSPACE ||--o{ PROJECT : owns
    WORKSPACE ||--o{ ACCESS_CLIENT : identifies
    ACCESS_CLIENT ||--o{ KEY_LINEAGE : uses
    ACCESS_CLIENT ||--o{ CLIENT_PROJECT : granted
    PROJECT ||--o{ CLIENT_PROJECT : scopes
    CLIENT_PROJECT ||--o{ MANIFEST : declares
    MANIFEST ||--o{ REQUEST_ITEM : contains
    PROJECT ||--o{ NAMESPACE : owns
    NAMESPACE ||--o{ RESOURCE : names
    RESOURCE ||--o{ RESOURCE_REVISION : versions
    CLIENT_PROJECT ||--o{ REQUIREMENT : names
    REQUIREMENT ||--o{ BINDING_REVISION : maps
    BINDING_REVISION ||--o{ BINDING_RESOURCE : pins
    RESOURCE_REVISION ||--o{ BINDING_RESOURCE : used
    BINDING_REVISION ||--o{ TASK : executes
```

## 唯一性與生命週期

| 關聯 | 約束、索引與用途 |
| --- | --- |
| Access Client、憑證與授權 | Workspace 內 Client ID 唯一。Key 譜系歸單一 Client，多把獨立 Key 可各有限制。Client × Project 唯一，再與各憑證動作及目標取交集。OAuth 保留 issuer、client_id 的唯一範圍，明確連結 Client |
| Namespace、提交及引用 | Project × 名稱唯一，管理、提交、引用分列。待審名稱存申請，不先建立所有權 |
| Manifest、申請單及項目 | Client × Project × manifestHash 唯一。每個項目按類型、完整名稱及行為摘要去重，多張申請可引用同一候選。按 Project、狀態、提交時間與 ID 分頁 |
| 資源及版本 | Namespace × kind × name 唯一。資源 × revision 唯一，索引 contentHash。識別既有核准、拒絕與撤銷紀錄。標籤另存。沿用資源正文及不可變資產存放機制 |
| 需求、配給與版本 | Client × Project × 邏輯名稱唯一。需求版本固定宣告摘要。bindingId × revision 唯一，連至需求版、發布 ID、契約與政策快照。版本可並存；標準協定的預設對應每個身分與別名至多一筆 |
| 相依、成員及證據 | 配給版固定資源版、來源、順序、核准成員與權限上限。反向索引支援撤銷。證據關聯候選摘要、案例版本、政策、操作者與時間 |
| 任務與事件 | 原歸屬另存配給版、Manifest 來源與實際成員。儲存必要授權決策和版本摘要，沿用保留政策。無 Manifest 的標準協定記錄解析來源 |
| 執行個體觀測 | Client × Project × instanceId 更新 lastSeen、expiresAt、版本及摘要。依期限清除，按有效 ID 去重。不得用於授權 |

## 交易邊界

1. 所有子表的複合外鍵包含適用的 Workspace、Project 及 Client，禁止只靠正文摘要或別名跨範圍連接。平台資源以已驗證的引用關聯例外處理。
2. 先校驗授權與內容，再按固定鍵順序鎖定額度與候選，唯一約束配合衝突重讀。重送不重複計費或增加待審數。並行 20 次及最後一個額度競爭皆需實測。
3. 覆核與啟用用 expectedRevision 比對，回讀證據、政策與授權後同交易保存決策及事件。送件同交易驗證有效版並寫快照。撤銷先使後續檢查失敗，再非同步中止已派送工作並保存結果。
4. 不對相依歷史做連鎖刪除。正文依既有保留政策清理，保留允許的追查欄位。

## 初始結構調整

盤點 db/migrations 的 V1、V6、V10、V11、V12、V15 及其他相關引用，尤其 V10 的 gateway_consumers、譜系唯一性及 OAuth。直接更新或整併初始化，清除衝突索引、舊版檢查、舊 fixture 與 SQL。同步檢查預期 Flyway 版本、db/flyway.toml、部署資產。從隔離空庫以 scripts/flyway.sh migrate、validate 建置範本，整合測試複製範本。禁止 Go DDL、回填與升級重播。

## CR00 實體對照與限流

以 V1–V18 為盤點基準。CR1 已建置，完整結構以初始化 SQL 為準。表名均有 `gateway_` 前綴。

| 用途 | 表與約束 |
| --- | --- |
| 持久身分 | access_clients、access_client_projects 定義身分與 Project 權限上限。V1 key_lineages 固定歸屬，V10 consumers 保留每一譜系的 Project 限制及主體隔離。oauth_clients 經同範圍的 consumer 明確連結持久身分。不得用 Client ID 替換 principals 的 consumer_id |
| 名稱與資源 | registration_namespaces、namespace_grants、registration_resources、registration_resource_revisions。重用 V1 agent_resource_blobs 與受管版本，禁止從 blob 相同推論授權 |
| 申請 | client_manifests、registrations、registration_items、registration_candidates。索引包含範圍與摘要。申請項目指向可重用候選，已拒或已撤銷的候選不因另一份清單重開 |
| 配給 | agent_requirements、requirement_revisions、agent_bindings、binding_revisions、binding_resources、binding_members、binding_evidence、binding_decisions。固定 V10 publication_revisions 與成員上限，按資源版本反查。V6 project_setup 只作精靈設定 |
| 執行 | task_binding_pins 關聯 V1 tasks 與 V11 contexts、messages 的原始主體和配給，V12 task_events 記錄中止，V15 mcp_tools 同樣須經過配給解析 |
| 觀測 | client_instances 使用 expires_at 清理索引及範圍內 last_seen 排序。詳見[期限](heartbeat.md) |

預設每 Workspace × Access Client × Project 在滑動 60 秒內最多接受 60 份新申請，可調整。鎖定 client_project 授權列，在交易內先按完整範圍及內容查重，再以資料庫時鐘統計 (now − 60s, now] 已建立的申請。第 61 份回 429，Retry-After 為最早一筆離窗剩餘秒數向上取整，至少一秒。相同申請重送不增加次數。不同清單共用項目時只對新增待審候選計算 Q70 額度。跨 Client 共用資源的五版上限另按資源鎖定，順序固定。一般 HTTP 防濫用限制仍適用。

[db/embed.go](../../../db/embed.go) 以最高檔號檢查版本，以所有 SQL 內容決定範本識別。調整既有版本檔時核對部署資產和 [testdb](../../../internal/testdb/testdb.go) 建出的新範本，禁止沿用同版號舊庫。
