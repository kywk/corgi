# RC1 架構與流程

本文描述 [RC1 規格](spec.md)的掛載機制如何接上既有的版本、覆核與派工流程。

## 系統全貌

```mermaid
flowchart LR
    Admin["管理者 / Admin UI"] --> CP["Control Plane"]
    Consumer["消費端 / SDK"] --> DP["Data Plane A2A / MCP"]

    subgraph Catalog["Catalog（PostgreSQL）"]
        RV["資源版本<br/>全文、摘要、撤銷"]
        AV["Agent 版本"]
        MT["掛載<br/>Agent 版本 ↔ 資源版本"]
        PV["發布版本<br/>固定成員的 Agent 版本"]
    end

    subgraph Sched["Scheduler"]
        AT["Attempt"]
        TR["任務資源紀錄<br/>版本、摘要、確認時間"]
    end

    CP -->|"建立、發布、撤銷"| RV
    CP -->|"設定掛載"| AV
    AV --> MT --> RV
    AV --> PV
    CP -->|"雙人覆核"| PV
    DP -->|"建立 Task，固定發布版本"| AT
    AT -->|"同一交易"| TR
    MT -.->|"讀取已核准版本"| AT
    AT -->|"全文＋摘要"| Out["Outbound Agent<br/>corgi-bridge"]
    AT -->|"全文＋摘要"| Dir["Direct Agent"]
    Out -->|"回報載入"| TR
    Dir -->|"回報載入"| TR
    TR -->|"resources/v1"| DP
```

## 從編寫到上線

```mermaid
sequenceDiagram
    actor A as 管理者甲
    actor B as 管理者乙
    participant CP as Control Plane
    participant DB as PostgreSQL

    A->>CP: 發布 Skill 第 3 版
    CP->>DB: 寫入不可變的資源版本與稽核
    Note over DB: 線上 Agent 不受影響
    A->>CP: 更新 Agent，掛載第 3 版
    CP->>DB: 檢查專案、狀態、數量與大小
    CP->>DB: 新 Agent 版本＋掛載＋候選發布版本
    A->>CP: 送審候選版本
    B->>CP: 查看掛載差異並核准
    CP->>DB: 發布目標指向新版本，寫入稽核與事件
    Note over DB: 之後的新 Task 使用第 3 版
```

## 派工與載入回報

```mermaid
sequenceDiagram
    participant C as 消費端
    participant G as Gateway
    participant DB as PostgreSQL
    participant W as Outbound Agent（corgi-bridge）
    participant D as Direct Agent

    C->>G: SendMessage
    G->>DB: 建立 Task，固定發布版本
    alt Outbound
        G->>DB: 交易：Attempt＋任務資源紀錄
        G->>W: 請求帧，message.metadata 帶全文與摘要
        W->>W: 逐項計算摘要
        W-->>G: 事件 metadata.loaded
        G->>DB: 相符才寫入確認時間
        W-->>G: 完成
    else Direct
        G->>DB: 讀取掛載，已撤銷則拒絕
        G->>D: SendMessage，metadata 帶全文與摘要
        D-->>G: Task 或 Message，metadata.loaded 選填
        G->>DB: 交易：Task＋Attempt＋任務資源紀錄＋確認時間
    end
    C->>G: GetTask（啟用 resources/v1）
    G-->>C: 版本、摘要、confirmed
```

Outbound 先寫紀錄再送出，所以送出失敗時會留下一筆未確認的紀錄，重派時由新的 Attempt 另寫一筆。Direct 沿用既有流程，在收到上游回應後建立 Attempt。

`corgi-bridge` 的 MCP 模式在交付任務前核對摘要。相符時把內容放進 `corgi_wait_task` 的 `resources` 並回報載入，不符時回報任務失敗，不把內容交給模型。A2A 代理模式原樣轉送，由後端 Agent 決定是否回報。

## 資源版本的狀態

```mermaid
stateDiagram-v2
    [*] --> 草稿
    草稿 --> 已發布: 發布
    已發布 --> 已撤銷: 撤銷（不可恢復）
    note right of 已發布
        可掛載、可派工
        資源封存後不能新增掛載，既有掛載照常使用
    end note
    note right of 已撤銷
        不可掛載
        掛有此版本的 Agent 版本不接新執行
    end note
```

## 撤銷的影響

```mermaid
flowchart TD
    R["撤銷資源版本"] --> Q{"線上版本掛有它？"}
    Q -->|否| K["只影響後續掛載"]
    Q -->|是| P["目標在目錄顯示為暫停"]
    P --> N["新 Task 與補件：拒絕"]
    P --> S["已排隊的 Task：不派給受影響成員"]
    P --> W["進行中的 Attempt：繼續，由管理者決定取消"]
    S --> G{"群組有其他可用成員？"}
    G -->|是| O["由其他成員執行"]
    G -->|否| T["等到任務逾時"]
    P --> F["管理者掛載新版本並覆核後恢復"]
```

## 不變量

| 不變量 | 保證方式 |
| --- | --- |
| 線上行為只因核准的版本改變 | 掛載以 Agent 版本為鍵，發布版本固定 Agent 版本 |
| 紀錄與送出的內容一致 | 內容與紀錄由同一次查詢取得，Outbound 於建立 Attempt 的交易寫入 |
| 不會跨專案取得內容 | 外鍵包含 workspace 與發布來源 project |
| 確認不能偽造別人的紀錄 | 回報須來自該 Attempt 的 Agent，且版本與摘要相符 |
| 消費端看不到內容 | 目錄與 `resources/v1` 不含全文 |
| 撤銷立即對新執行生效 | 建立 Attempt 時在交易內重新檢查 |

## 模組邊界

Catalog 擁有資源、掛載與撤銷，提供「依發布版本取得掛載」的函式。Scheduler 擁有任務資源紀錄，透過注入的函式取得掛載，不直接查詢 Catalog 的資源表。Data Plane 與 Outbound Hub 只負責編碼。跨模組的資料型別放在 `internal/mount`，不依賴任何領域套件。
