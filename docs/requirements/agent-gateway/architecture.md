# 企業級 Agent Gateway 架構與流程

[需求](spec.md) · [介面邊界](interfaces.md) · [資料模型](data-model.md) · [分批交付](plan.md)

以下為現行部署與設計要求，放行範圍見[各批落差](plan.md)。實線依圖例表示呼叫或資料流，虛線表示既有連線上的回傳或非同步通知。圖中的部署元件不等於獨立微服務。

## 1. 誰能呼叫什麼

消費端先依 Workspace API Key 與指定專案解析授權，或使用綁定專案的 OAuth 身分。發布、任務與工具均依專案隔離。SDK 獨立握手與快照流程見[多專案架構](../project-availability/architecture.md)，每次操作的驗權與交易邊界見[執行架構](../../architecture/execution.md)。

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
    Diff -->|無變動| Health[新增發現版並沿用核准版]
    Grant --> Assign[分配到 Project]
    Assign --> Check[驗證契約與群組能力]
    Check --> Publish[發布別名及版本]
    Publish --> Discover[Agent Card 與工具清單]
```

每次成功同步均建立發現版。探測失敗保留最後核准版，將來源標為 unhealthy 與 incompatible，禁止未核准版本接管既有別名。若原版已無法履約，停止新派工並提示管理者。驗收時須確認發布預檢核對能力、資料保存、連線路徑、費用與 Workspace 授權，保留專案既有正式環境擴權與改價的雙人覆核。發布與撤銷均更新版本並失效快取。讀取快取不能略過即時撤權判定。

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
      C[cmd/connector] -->|主動發出認證請求| G2
      G2 -.->|回應輪詢派送| C
      C -->|HTTPS| A2[核准的遠端服務]
    end
```

| 路徑 | 直連 | 隔離 |
| --- | --- | --- |
| 名片同步、遠端送件、查詢、取消 | Gateway 依註冊來源送出 | Connector 按授權來源及操作執行，回報關聯與結果 |
| 下游推播 | 依核准通知目的地派送 | 由有權使用該目的地的 Connector 派送，無可用路徑時不得宣告支援 |
| IdP 與成果儲存 | 使用部署核准的服務 | 先驗證內網可達的信任資料與儲存端點；無法驗證時拒絕，不自行開外連 |
| 節點斷線 | 不影響其他已授權路徑 | 待送工作維持排隊，已送未明者查證。禁止改用 Gateway 直接外連 |

連線能力依來源和目的地配置，任務只帶受控識別碼。每個操作綁定授權範圍、請求識別碼、嘗試版本、期限及結果上限。重連後拒絕過期回覆；採本機機密引用，避免把消費端權杖傳給上游。[Connector 用戶端](../../../internal/connector/session/client.go)向 `/v1/connectors/{route}/` 發送 open、heartbeat、poll、result、close。由 [Gateway](../../../internal/gateway/connector.go) 核對路由、世代與租約。此通道與 [Node Session](../../../contracts/node-sessions-v1.md) 分開，Worker 領件憑證無法代用。

## 6. 程式邊界與故障隔離

| Go 位置 | 現行責任 |
| --- | --- |
| gateway.go、cmd/gateway、internal/gateway | 共用啟停與組裝。protocol_routes.go 掛載公開入口，protocol_service.go 在各操作重驗主體與授權。 |
| internal/protocol/a2a、mcp | SDK 與協議轉接，將標準操作交給共用服務。 |
| internal/identity、registry | OAuth 驗證與名片探索。授權、覆核、發布與交易留在 internal/gateway。 |
| internal/gateway、internal/governance | invocation.go 受理與去重，dispatch_remote.go 及 remote_transport.go 負責遠端委派，governance_remote.go 處理費用與用量對帳。 |
| internal/connector/{a2a,mcp,session} | 遠端協議、上游工具及隔離傳輸，限制目的地與操作。 |
| internal/artifact、event、telemetry | 成果、持久事件與選用的 OTLP 追蹤。推播設定與派送在 internal/gateway/push_*.go。 |

[Watch](../../../internal/gateway/protocol_service.go) 每 300 毫秒查詢最新任務，版本變更才送出，遇中斷或終態停止。兩次查詢間的中間版本可能合併。持久事件支援投遞與重試，SSE 沒有逐筆回放保證。重連時先查任務，依名片能力重新訂閱。

故障隔離要求包括慢速讀者可斷線重查、OTLP 故障不阻塞排程、必要稽核失敗時交易不可提交。指標僅採有限類別，不放原文、憑證或下載網址。
