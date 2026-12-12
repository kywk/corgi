# 企業級 Agent Gateway 架構與流程

[需求](spec.md) · [介面邊界](interfaces.md) · [資料模型](data-model.md) · [分批交付](plan.md)

以下描述目標架構。實線依圖例表示呼叫或資料流，虛線表示既有連線上的回傳或非同步通知。圖中的部署元件不等於獨立微服務。

## 1. 誰能呼叫什麼

```mermaid
flowchart TB
    Admin[管理台與管理 API] --> Policy[目錄、授權與發布]
    Client[產品 Web 後端] -->|HTTP+JSON| Entry[A2A 或 MCP]
    Agent[已授權 AI Agent] --> Entry
    Entry --> Access[解析身分與驗權]
    Policy --> Access
    Access --> Core[任務、配額與派工]
    Core --> Managed[受管執行端]
    Core --> Remote[遠端 A2A Agent]
    Core --> DB[(PostgreSQL)]
    Core --> Files[(成果儲存)]
    DB -.-> Events[事件交付]
    Events -.-> Client
```

- 管理者建立的發布版決定可用能力。下游只能選擇已發布的別名或工具，不能指定 Provider、模型、憑證、費率、工作節點與代理位址。
- 先判定消費端所屬 Workspace、Project，再核對發布目標。委派模式由 Gateway 隔離使用者。共用服務身分時由產品後端隔離使用者，見[下游指南](downstream.md)。換發憑證不移轉所有權。
- Agent 作為能力單位，受管執行端可用模型及核准的 MCP 工具，遠端 Agent 自主管理執行環境。Group 選中成員後保留原發布目標與實際執行者兩種識別。

## 2. 從上游登錄到下游探索

```mermaid
flowchart LR
    Register[登錄遠端來源] --> Probe[受控讀取 Agent Card]
    Probe --> Diff{與核准版相符？}
    Diff -->|首次或有差異| Review[檢視差異並核准]
    Review --> Grant[授權 Workspace]
    Diff -->|無變動| Health[只更新健康狀態]
    Grant --> Assign[分配到 Project]
    Assign --> Check[驗證契約與群組能力]
    Check --> Publish[發布別名及版本]
    Publish --> Discover[Agent Card 與工具清單]
```

探測失敗保留最後核准版及失敗原因，禁止未核准版本接管既有別名。若原版已無法履約，停止新派工並提示管理者。發布預檢核對能力、資料保存、連線路徑、費用與 Workspace 授權，保留專案既有正式環境擴權與改價的雙人覆核。發布與撤銷均更新版本並失效快取。讀取快取不能略過即時撤權判定。

## 3. 送件、補件與交付

```mermaid
sequenceDiagram
    participant C as 下游
    participant G as Gateway
    participant P as PostgreSQL
    participant A as 執行者
    C->>G: 認證並提交訊息
    G->>P: 驗權、比對冪等鍵與內容
    alt 同一送件已受理
        P-->>G: 原任務或衝突
        G-->>C: 依授權回傳，停止建立
    else 首次受理
        G->>P: 原子寫入快照、任務與事件
        opt 立即回傳
            G-->>C: 任務識別碼
        end
        G->>P: 重驗資格、領取嘗試、預留額度
        G->>A: 交易提交後委派
        opt 需要補件
            A-->>G: 要求補件
            G->>P: 記錄等待狀態與事件
            G-->>C: 交付補件要求
            C->>G: 原任務與新訊息
            G->>P: 重驗權限與補件冪等
            G->>A: 沿用執行者及上游關聯
        end
        A-->>G: 回傳成果
        G->>G: 檢查契約、完整性與交付政策
        G->>P: 原子寫入終態、結算與事件
        G-->>C: 等待回應、授權查詢或通知
    end
```

上圖最後一步依呼叫模式交付，已回傳的 HTTP 請求不再寫入。等待、串流與推播共用同一任務。資料庫交易不跨外部網路等待。串流只發送已許可的片段，需整份驗證的結構結果完成前只送進度。無法取得可驗證輸出的目標不得宣告可交付該契約。

## 4. 失聯時能否改派

```mermaid
flowchart TD
    F[派工失敗或連線中斷] --> K{可證明未執行？}
    K -->|否| U[停止改派並保留待對帳]
    U --> Q[依既有關聯查證原執行者]
    Q --> R{已知最終結果？}
    R -->|否| M[列入人工處理]
    R -->|是| S[依證據結算一次]
    K -->|是| H{Group 且仍可安全改派？}
    H -->|否| E[記錄失敗或拒絕]
    H -->|是| V[重驗候選、政策與額度]
    V -->|通過| N[同一任務建立新嘗試]
    V -->|不通過| E
```

可能已送達、工具已消耗、補件中、已有部分輸出或取消中都禁止自動改派。逾時不能證明未執行。對帳可修正收據，不可重開終態。下游重送、代理重連、通知重試皆不得重建委派。取消與完成競爭時，以可驗證的實際執行結果和單一終態交易為準。

## 5. 兩種網路邊界

```mermaid
flowchart LR
    subgraph Direct[可直接連線]
      G1[Gateway] -->|HTTPS| A1[核准的遠端服務]
    end
    subgraph Restricted[隔離網段]
      G2[Gateway]
    end
    subgraph Edge[可連外網段]
      C[Connector 或 Manager] -->|主動建立受認證 Session| G2
      G2 -.->|沿原連線派送| C
      C -->|HTTPS| A2[核准的遠端服務]
    end
```

| 路徑 | 直連 | 隔離 |
| --- | --- | --- |
| 名片同步、遠端送件、查詢、取消 | Gateway 依註冊來源送出 | Connector 按授權來源及操作執行，回報關聯與結果 |
| 下游推播 | 依核准通知目的地派送 | 由有權使用該目的地的 Connector 派送，無可用路徑時不得宣告支援 |
| IdP 與成果儲存 | 使用部署核准的服務 | 先驗證內網可達的信任資料與儲存端點；無法驗證時拒絕，不自行開外連 |
| 節點斷線 | 不影響其他已授權路徑 | 待送工作維持排隊，已送未明者查證。禁止改用 Gateway 直接外連 |

連線能力依來源和目的地配置，任務只帶受控識別碼。每個操作綁定授權範圍、請求識別碼、嘗試版本、期限及結果上限。重連後拒絕過期回覆；採本機機密引用，避免把消費端權杖傳給上游。沿用[節點 Session](../../../contracts/node-sessions-v1.md)的主動建連及租約概念，擴充前先凍結訊框與測試。

## 6. 程式邊界與故障隔離

| Go 模組（目標） | 責任 | 禁止跨越的界線 |
| --- | --- | --- |
| gateway | 獨立及內嵌入口、設定、啟停、依賴組裝 | 不另寫一套內嵌派工流程 |
| protocol/a2a、protocol/mcp | SDK、輸入驗證、標準錯誤及事件轉換 | 不自行寫入任務表或判定計價 |
| identity、registry、publication | 主體、來源、授權、契約與快照 | 不把 SDK 型別當永久資料模型 |
| execution、governance | 狀態轉移、取消、候選、預留與結算 | 不依賴 HTTP handler |
| connector | 遠端呼叫、模型、MCP、節點傳輸 | 不接受消費端提供任意上游 |
| artifact、event、storage | 內容、過期、事件投遞、PostgreSQL 存取 | 不透過日誌或事件繞過成果授權 |

交易內保存必要事件，通知只喚醒讀者。重啟後按未完成紀錄續送，慢速訂閱者以有界緩衝處理，超限可斷線重查。OTLP 不可用時限制佇列及重試，排程仍能運作；必要稽核寫入失敗時不得提交受稽核的變更。追蹤以任務及嘗試關聯，指標僅採有限類別，不放原文、憑證或下載網址。
