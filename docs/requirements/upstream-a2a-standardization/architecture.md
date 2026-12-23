# 上游 Agent 標準化：系統架構與核心流程圖

本文件搭配 [規格書](spec.md) 與 [實作計畫](../../history/plans/upstream-a2a-standardization.md)，定義 Corgi 收斂為純粹 Agent Gateway 後的整體拓撲、協定邊界、工頭／工班調度流程與任務狀態機。

---

## 1. 整體系統架構（純粹 Agent Gateway + 獨立 LLM Gateway）

```mermaid
flowchart LR
    subgraph Consumers["下游消費端（零破壞邊界）"]
        SDK["微服務 / 三語 SDK\n(Go / Java / Node)"]
        AIAgent["外部 AI Agent\n(標準 MCP Client)"]
    end

    subgraph Corgi["Corgi Agent Gateway (HA Modular Monolith)"]
        CP["Control Plane\nREST 探索 / 雙人覆核\n配額 / Agent 與憑證管理"]
        DP["Data Plane\nA2A v1.0 + MCP\nExecution Receipt 簽章"]
        ORCH["Upstream Dispatcher\nDirect A2A Client +\nOutbound WS/Long-Poll Hub"]
        STORE[("PostgreSQL HA\nRedis HA\nMinIO")]
        UI["Admin UI\n(ui/admin)"]
    end

    subgraph Upstream["上游外部 Agent（皆直連外部 LLM Gateway）"]
        DIRECT["Direct Agent\n標準 A2A v1.0 Server\n(Bearer / OAuth2 / Allowlist)"]
        subgraph OutboundHost["內網 / 本機開源 Agent 框架"]
            BRIDGE["corgi-bridge\n(持有 Token, 不暴露給 LLM)"]
            MGR["AI Manager (工頭)\nOpenCode / Pi / Hermes / Freehand\n+ SKILL.md"]
            WRK["Worker Agent (工班)\n水泥工 / 水電工 / 木工\n(不同 Skill 與 Model)"]
        end
    end

    LLMGW["企業既有 LLM Gateway\n(統一管 LLM Key / 計費 / 備援)"]

    SDK -->|"1. 唯讀探索 / 2. A2A v1.0"| DP
    SDK -.->|"探索 / 子案佈建"| CP
    AIAgent -->|"MCP Streamable HTTP"| DP
    UI --> CP

    CP --- STORE
    DP --- STORE
    DP --> ORCH
    ORCH --- STORE

    ORCH -->|"標準 A2A v1.0 + SSE"| DIRECT
    BRIDGE ==>|"Token 認證 WS / Long-Poll\n(承載標準 A2A + Extensions)"| ORCH
    MGR <-->|"標準 MCP Tools"| BRIDGE
    WRK <-->|"標準 MCP Tools"| BRIDGE

    DIRECT -->|"直連推理"| LLMGW
    MGR -->|"直連推理"| LLMGW
    WRK -->|"直連推理"| LLMGW
```

---

## 2. Outbound Agent 連線、註冊與斷線恢復流程

```mermaid
sequenceDiagram
    participant FW as 開源框架 (OpenCode/Pi/Hermes/Freehand)
    participant BR as corgi-bridge (持 Token)
    participant GW as Corgi Gateway
    participant RD as Redis HA
    participant DB as PostgreSQL HA

    BR->>GW: WS Upgrade (Authorization: Bearer agent_token)
    Note over BR,GW: 若代理阻擋 WS，自動降級為 HTTP Long-Poll
    GW->>DB: 驗證 token_hash、啟用與到期狀態
    DB-->>GW: 通過 (workspaceId, agentId, role)
    GW-->>BR: 101 Switching Protocols

    BR->>GW: frame: register (標準 A2A AgentCard + agent-runtime/v1)
    Note right of BR: role, skills, modelProfile,<br/>maxSlots, availableSlots, crew[]
    GW->>DB: 更新 AgentCard 與最後上線時間
    GW->>RD: 寫入 Session 路由與即時槽位 (TTL 心跳)
    GW-->>BR: frame: ack (sessionId, heartbeatInterval)

    loop 週期心跳
        BR->>GW: frame: heartbeat (最新 availableSlots / crew)
        GW->>RD: 續期 Session TTL 與即時可用槽位
    end

    Note over BR,GW: 若連線中斷，Redis TTL 到期即標記離線；<br/>進行中逾時 Attempt 由 Worker ExpiryReaper 回收
```

---

## 3. 工頭（AI Manager）查詢工班與委派子任務流程（`manager-dispatch/v1`）

```mermaid
sequenceDiagram
    participant C as 下游 Consumer (A2A/MCP)
    participant GW as Corgi Gateway
    participant M as AI Manager (工頭 + Bridge)
    participant W1 as Worker A (水泥工: skill=masonry, model=fast)
    participant W2 as Worker B (水電工: skill=wiring, model=reasoning)

    C->>GW: A2A message:stream (專案任務 Task T0)
    GW->>M: a2a.request SendMessage (T0)

    M->>GW: dispatch.roster (manager-dispatch/v1 查詢可用工班)
    GW-->>M: 即時花名冊: W1(slots=2, masonry, fast), W2(slots=1, wiring, reasoning)

    par 工頭依 Skill 與 Model 派工
        M->>GW: a2a.request SendMessage (ext: parentTaskId=T0, requiredSkills=[masonry], preferredModel=fast)
        GW->>GW: 核對同專案授權、配額、扣減 W1 槽位並建子任務 T1
        GW->>W1: a2a.request SendMessage (T1)
        W1-->>GW: a2a.event StatusUpdate / ArtifactUpdate (含可選 usage/v1)
        GW-->>M: 子任務 T1 Completed + Artifact
    and
        M->>GW: a2a.request SendMessage (ext: parentTaskId=T0, requiredSkills=[wiring], preferredModel=reasoning)
        GW->>GW: 核對同專案授權、配額、扣減 W2 槽位並建子任務 T2
        GW->>W2: a2a.request SendMessage (T2)
        W2-->>GW: a2a.event StatusUpdate / ArtifactUpdate
        GW-->>M: 子任務 T2 Completed + Artifact
    end

    alt 需人工確認 / 補件 (預留未來 Workflow Human-in-the-Loop)
        M-->>GW: a2a.event StatusUpdate (state=input-required)
        GW-->>C: SSE input-required
        C->>GW: A2A message:send (補件輸入, 同 Task T0)
        GW->>M: a2a.request SendMessage (續行 T0)
    end

    M-->>GW: a2a.event Completed + Final Artifact (含可選 usage/v1)
    GW->>GW: 計算 Canonical JSON SHA-256 並簽發 Execution Receipt (receipt/v1)
    GW-->>C: SSE Completed + Artifact + Receipt JWS
```

---

## 4. Direct Agent 安全連線與即時串流流程

```mermaid
flowchart TD
    REQ["Consumer 發起 A2A 任務"] --> LOOKUP["查詢核准發布目標\n(catalog_upstream_agents)"]
    LOOKUP --> AUTH["解析上游驗證\n(Bearer / API Key Header / OAuth2)\n以 keyVersion 解密 credential_ref"]
    AUTH --> SSRF{"SafeDialContext\n目標 IP 是否為私網?"}
    SSRF -->|"公網 IP"| DIAL["建立 HTTPS 連線"]
    SSRF -->|"私網 IP 且命中\nGATEWAY_UPSTREAM_ALLOWLIST"| DIAL
    SSRF -->|"私網 IP 且未放行"| BLOCK["拒絕連線\n(RFC 9457 502/403)"]
    DIAL --> STREAM["呼叫上游 A2A\nSendStreamingMessage / SubscribeToTask"]
    STREAM --> FWD["即時轉發 SSE 事件與標準 Parts\n(Text / File / Data)"]
    FWD --> DONE{"終態為 Completed?"}
    DONE -->|"是"| SIGN["簽發 Execution Receipt (receipt/v1)\n記錄選填 usage/v1 對帳"]
    DONE -->|"否 (failed/canceled/input-required)"| END["同步狀態回傳 Consumer"]
    SIGN --> END
```

---

## 5. 上游任務與工班槽位狀態機

```mermaid
stateDiagram-v2
    [*] --> submitted: Consumer 或 AI Manager 建立任務\n(通過四層配額與限流檢查)
    submitted --> working: 派發至 Direct Agent\n或鎖定 Outbound Agent 可用槽位
    working --> input_required: Agent 要求補件或人工放行
    input_required --> working: 收到補件輸入 (沿用原 Task)
    working --> completed: 交付最終 Artifact\n簽發 Execution Receipt + 釋放槽位
    working --> failed: 上游回報失敗或逾時\n釋放槽位並釋放未結算預留
    working --> submitted: Outbound 斷線且租約逾時\n(由 ExpiryReaper 回收重派)
    submitted --> canceled: Consumer / Manager 取消
    working --> canceled: 轉發 A2A Cancel 並釋放槽位
    input_required --> canceled: 取消等待中之補件
    completed --> [*]
    failed --> [*]
    canceled --> [*]
```
