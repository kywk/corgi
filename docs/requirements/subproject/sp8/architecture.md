# SP8 架構與流程圖

[互動架構圖（離線 HTML）](architecture.html) · [介面責任](interfaces.md) · [放行](acceptance.md)

## 服務與信任範圍

```mermaid
flowchart LR
  subgraph CP[CP 一般專案]
    U[客服前端] --> B[客服後端 · Java SDK]
  end
  subgraph W[惠比特業務工作區]
    F[Web] --> S[Server · Go SDK]
    S --> L[(工作區與子案映射)]
  end
  B -->|一般專案 Key| G[Corgi Gateway]
  S -->|母案 Key 與子案參照| G
  A[管理 UI] -->|管理會話| G
  G --> D[(全新平台庫)]
  subgraph M[本機 OpenCode]
    X[DeepSeek Manager 與 Worker]
    Y[Muse Manager 與 Worker]
  end
  X <-->|節點主動連線| G
  Y <-->|節點主動連線| G
```

兩個消費端各自儲存業務資料。平台只透過受授權的請求取得必要內容。節點主動向 Gateway 建立連線，圖中雙向箭頭表示派工與回報。只用合成資料進入外部模型。

## CP 客服輪次

```mermaid
sequenceDiagram
  participant UI as CP 前端
  participant B as 客服後端
  participant G as Gateway
  participant W as 指定系列 Worker
  UI->>B: 送出合成問題
  B->>G: Java SDK 串流送件
  G->>G: 驗需求、配給、權限及預算
  G->>W: 指派已核准版本
  W-->>G: 回報執行狀態和結果
  G-->>B: taskId 與串流事件
  alt 完成
    B->>B: 驗 Answer v2 與目錄參照
    B-->>UI: 回傳輪次結果
    UI->>B: 讀回同一輪次
  else 超時或中止
    B->>G: 取消並核對終態
    B-->>UI: 顯示狀態或轉人工
  end
```

## 惠比特子案生命週期

```mermaid
flowchart TD
  A[新工作區] --> B{角色選用 Corgi}
  B -->|否| C[維持零子案]
  B -->|是| D[保存或取回同一建立意圖]
  D --> E{有正式子案 ID}
  E -->|否| F[同母案精確查回或冪等建立]
  F -->|成功| G[保存正式映射]
  F -->|結果不明| H[保留原鍵與內容再對帳]
  H --> D
  E -->|是| I[刷新逐項可用性]
  G --> I
  I -->|待配置| J[管理端預覽、核准、逐項啟用]
  J --> I
  I -->|已授權且可用| K[依需求名送件與讀回]
  I -->|撤權或停用| L[保留映射並停止送件]
  K -->|重啟或再選| D
```

顯示的是消費端流程判斷。正式狀態以 Gateway 回應為準。對帳採有上限的退避，明確拒絕先修權限，不能無限建立或輪詢。
