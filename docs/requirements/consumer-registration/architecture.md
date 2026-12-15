# 註冊與執行架構

[需求](spec.md) · [協定](interfaces.md) · [儲存](data-model.md) · [設計理由](../../adr/0012-resource-and-binding-versions.md)

## 責任與信任邊界

```mermaid
flowchart LR
  SDK[Go / Java / Node.js] --> H[握手與狀態同步]
  CLI[消費端 CLI] --> SDK
  H --> R[需求比對與冪等註冊]
  R --> P[(PostgreSQL)]
  UI[專案工作台] --> G[具名審核與發布]
  G --> T[隔離試跑]
  G --> P
  SDK --> I[原生送件]
  A[A2A / MCP] --> B[身分與配給解析]
  I --> B
  B --> V[驗證配給與即時政策]
  P --> V
  V --> Q[任務與租約]
  Q --> W[受管節點或遠端服務]
  W --> S[健康證據彙整]
  S --> H
  P --> H
```

Gateway 內分工，不新增獨立部署服務。身分先確立 Workspace、Client、憑證與主體，再解析 Project。註冊只寫候選內容。具名管理入口獨占核准、發布與啟用。狀態查詢不推論，也不取得執行許可。消費端與管理端均使用既有權限投影。

## 空專案與已配置專案共用流程

```mermaid
sequenceDiagram
    participant C as 消費端
    participant H as Gateway
    participant M as 管理者
    C->>H: Key、Project、Manifest 摘要、能力
    H-->>C: 正式 ID、逐項狀態、缺少內容
    opt 有變更且允許申請
        C->>H: 提交缺漏及宣告關係
        H-->>C: 申請 ID 與可用項目
        M->>H: 查差異、選候選與固定版本
        M->>H: 試跑、覆核、啟用
    end
    loop 每個 Project 獨立心跳
        C->>H: 查詢本次需求狀態
        H-->>C: 配給版本、狀態與證據期限
    end
    C->>H: 指定配給版本與訊息 ID
    H->>H: 重驗授權與版本，固定快照
    H-->>C: 任務或明確拒絕
```

## 版本更新與競態

```mermaid
flowchart TD
  N[新版需求] --> D{與核准版相同？}
  D -->|是| C[查當前配給及撤銷]
  D -->|否| P[待審版本]
  P --> T[解析相依與試跑]
  T --> A{核准且啟用？}
  A -->|否| O[明示沿用有效舊版或阻擋新版]
  A -->|是| C
  C --> F{送件時仍有效？}
  F -->|是| E[固定任務快照]
  F -->|否| X[拒絕並同步狀態]
  E --> L[領件與工具使用前重新驗權]
```

管理者發布與消費端送件以資料庫交易決定先後。若撤銷在送件後發生，排隊、領件、續租、工具及結果處理依最新撤銷阻擋，留下可追查的中止結果。通知遺失可透過下次輪詢修正，不依賴單一 Gateway 記憶體。

## 與現行程式的交界

| 位置（相對 internal/gateway） | 改動 |
| --- | --- |
| consumer_identity.go、auth.go | 從 Key 譜系或 OAuth 綁定解析 Access Client，保留主體隔離 |
| consumer_availability.go、consumer_availability_status.go | 從專案及發布目標快照擴充到需求與配給狀態 |
| agent_resource_drafts.go、agent_resource_release.go | 共用既有草稿、證據與發布檢查，消費端來源一律受審 |
| protocol_routes.go、invocation.go、publication_store.go | 所有新任務共用配給驗證，續行固定原版 |
| nodes.go、remote_sync.go、dispatch_remote_store.go | 分離能力探索、健康證據與派工驗證 |
