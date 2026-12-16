# 架構與流程圖

[需求](spec.md) · [HTTP 契約](interfaces.md) · [心跳狀態機](../consumer-registration/heartbeat.md) · [資料交易](data-model.md)

## 1. 控制權與資料流

[Gateway 執行架構](../../architecture/execution.md)說明憑證解析與授權交易。消費端以 `/v1/projects/{project}` 限定目錄、A2A、MCP 與工作流。管理端以 `/v1/admin/workspaces/{workspace_id}` 管理 Key 譜系與逐專案授權。正式核發使用申請單 ID 領取，負責人交接使用譜系 ID。

同一個 Gateway 內分管理、查詢與執行三條路徑。實線為請求或讀寫，虛線為狀態回傳。本階段沿用 PostgreSQL 與現有派工，不引入訊息佇列、常駐連線或新的狀態服務。

```mermaid
flowchart LR
    UI["管理員／後臺"] -->|登入身分| Admin["管理 API"]
    Admin -->|開關、版本與稽核| DB[("PostgreSQL")]
    Host["宿主服務"] --> SDK["Corgi SDK"]
    SDK -->|握手與狀態查詢| Status["狀態 API"]
    Status --> Policy["專案與目標授權判斷"]
    Policy -->|讀取有效設定| DB
    Status -.->|各專案快照| SDK
    SDK -->|送件| Entry["Gateway 執行入口"]
    Entry -->|逐次驗證| Policy
    Entry -->|通過才建立任務| Dispatch["Agent 或 Group 派工"]
```

管理端寫入後，所有 Gateway 實例對新操作都使用已提交的設定。SDK 快照用來提早停止送件。直接 HTTP、Agent Card URL、A2A、MCP 與 SDK 必須共用授權判斷，不能由網址或先前成功的握手取得額外權限。

## 2. 慢專案不阻塞快專案

每個 Project 各送一個握手請求。任一專案回應即可獨立處理，圖中 B 刻意延遲。遇到失敗只調整相應專案，唯有共用 Key 失效才停用整個 Client 的業務呼叫。

```mermaid
sequenceDiagram
    participant H as 宿主服務
    participant S as SDK
    participant G as Gateway
    H->>S: connect 設定 A 與 B
    S-->>H: 立即取得 Client
    S->>G: A 握手
    S->>G: B 握手
    G-->>S: A 身分、權限與完整快照，X 已配給且可送件
    S-->>H: A 與 X 狀態通知
    H->>S: 呼叫 A 的 X
    S->>G: 固定 A 的 ID、X 的配給 ID 與版本
    G-->>S: 接受任務
    G-->>S: B 授權遭拒
    S-->>H: 僅 B 無法使用
```

## 3. 停用與恢復

```mermaid
flowchart TD
    M["管理員切換開關"] --> V{"角色、範圍與版本有效？"}
    V -->|否| Reject["拒絕變更，保留原設定"]
    V -->|是| Commit["提交設定、版本與稽核"]
    Commit --> Gate["Gateway 立即套用新規則"]
    Commit --> Poll["SDK 下次取得狀態"]
    Poll --> Fresh{"同一連線且版本有效？"}
    Fresh -->|否| Drop["忽略過期結果"]
    Fresh -->|是| Apply["更新快照，通知有變化的目標"]
```

範例：A 的 X 原本關閉，Y 開啟。關閉 A 時兩者都不可呼叫。重新開啟 A 時只恢復 Y。取消 X 的停用後，仍須通過授權與發布檢查才能恢復。B 的同名 X 不參與 A 的狀態轉移。

## 4. 每次呼叫的決策順序

```mermaid
flowchart TD
    Start["宿主選定專案與需求名稱"] --> Local{"本機兩層皆可用？"}
    Local -->|否| Stop["本機拒絕，保留狀態檢查"]
    Local -->|是| Check{"Gateway 驗證 Key、授權與專案"}
    Check -->|失敗| Deny["拒絕，依原因更新對應範圍"]
    Check -->|通過| Target{"配給版本、開關及派工政策允許？"}
    Target -->|否| Deny
    Target -->|是| Work["依原有任務與去重交易受理"]
```

同一業務請求的重試固定 Workspace、Project、主體、配給 ID 與版本及訊息 ID。Group 只按既有策略從合格成員選員，SDK 不跨目標重送。已受理任務依[停用與撤銷規則](../consumer-registration/governance.md)處理，停用阻止新送件及會產生新工作的續行。唯讀查詢與取消仍依任務歸屬、Key 和動作權限驗證。

## 5. 關聯與隔離

```mermaid
erDiagram
    WORKSPACE ||--o{ API_KEY_LINEAGE : owns
    WORKSPACE ||--o{ PROJECT : contains
    API_KEY_LINEAGE ||--o{ KEY_VERSION : rotates
    API_KEY_LINEAGE ||--o{ GRANT : authorizes
    PROJECT ||--o{ GRANT : scopes
    PROJECT ||--o{ PUBLICATION : publishes
    PUBLICATION ||--o{ TASK : accepts
```

Key 輪替共享授權譜系，有效權限取 Access Client、Key 與專案等授權的交集。每個發布別名只在專案內唯一。上圖為概念關聯，實體欄位與約束見[資料模型](data-model.md)。
