# Corgi 執行架構

## 專案解析與執行授權

1. **身分**　Gateway 依憑證雜湊驗證 Workspace 與 Key 譜系，再用指定 Project 找出該譜系的 consumer、主體及授權。OAuth 另依登錄的服務或委派身分驗證。[資料關聯](../../db/README.md#pa11-多專案資料契約)
2. **握手**　Corgi SDK 對每個指定專案並行送出一份 `POST /v1/handshake`。解析 ID 或 Slug 後，以正式 ID 輪詢 `GET /v1/projects/{project}/availability`。慢回應與拒絕只影響該專案。預設每 30 秒更新，90 秒未取得有效快照便停止本機送件。[狀態機](../requirements/project-availability/sdk.md)
3. **管理**　Workspace 管理 Key 譜系與逐專案授權。Project、Agent 與 Group 分別保存開關。管理寫入鎖定工作區並比對 `revision`，衝突回 409。恢復專案不會重設個別目標。
4. **執行**　SDK 快照只能提前拒絕。每次操作仍由 Gateway 核對範圍與動作，新工作在受理交易內再檢查即時授權及有效狀態。同名別名只在原專案解析。停用不取消已受理工作，查詢、取消與成果下載仍須通過原任務的歸屬檢查。[流程圖](../requirements/project-availability/architecture.md)

## 發布與執行邊界

Web 後端以 A2A HTTP+JSON 委派工作。獨立 AI Agent 可從發布名片選擇 HTTP+JSON 或 JSON-RPC，也可透過專案 MCP 呼叫工具。Gateway 驗證 Bearer、Workspace、Project、消費端、主體、動作及別名。產品後端若共用服務身分，另負責每位登入者的任務權限。[消費端指南](../guides/consumer-integration.md)

公司目錄的 Agent 取得 Workspace 授權後分配至 Project。發布清冊固定成員版本、業務契約與公開別名，經預檢及雙人覆核後生效。每次嘗試記錄實際執行者，派工時重查授權、政策與額度。[上游操作](../guides/agent-publication.md)

| 上游 | 連線與執行 |
| --- | --- |
| 遠端 Agent | Gateway 經核准的 HTTPS 介面或[隔離 Connector](../../deploy/outbound-sessions/connector.md)委派給遠端 A2A 服務。遠端保有自己的執行環境。 |
| 受管 Agent | Manager 或 Worker 以獨立身分主動報到、領件、續租與提交。Gateway 按模型、工具、能力、範圍與資源池選擇節點。 |
| Group | 依發布策略選擇相容成員。允許改派時仍需未送達或執行前拒絕的證據。已受理後失聯須對帳，避免重複副作用與計費。 |

Gateway 以 PostgreSQL 保存任務、事件和執行紀錄。發布成果按契約驗證，透過 A2A Artifact 或 MCP 工具結果交付。單機可用本機目錄，多實例共用 S3 相容儲存。限時連結仍需授權，內容清除後只依保留的中繼資料追查。[發布契約](../../contracts/project-workbench-publication.md)

## 節點模型出口

| 模型路由 | 發出模型請求的位置 | 憑證持有者 | 適用環境 |
| --- | --- | --- | --- |
| gateway | Gateway | Gateway | 內網可連 provider，沿用既有部署 |
| node_direct | 取得任務的受管節點 | 本機或 DMZ 節點 | Gateway 無法連 provider，仍需逐次控管模型額度 |
| external | 操作者的 Agent | Agent 宿主 | 互動領件，Project 接受無法逐次觀測模型用量 |

各模型路由的驗收結果見[實作計畫](../tracking/implementation.md)。內網主機只需能提供 Gateway API 給節點。節點需要連到 Gateway 與配置的結果服務；直連節點另需連到模型端點。有工具的任務還需要節點可達對應的工具服務。經反向代理的 Gateway URL 需包含對外服務的路徑前綴。

## Worker 領件與上游工具

消費端 `/v1/projects/{project}/mcp` 使用 Project 的消費端授權。擔任 Worker 的外部 Agent 用本機 stdio 呼叫 Worker MCP，轉接器持有節點 token 並代表它處理租約。當任務需要領域操作時，轉接器依任務授權向已綁定的工具服務送出請求。領域工具本身也可由 MCP 伺服器提供。工具連線設定屬於部署配置；任務內容不能自行指定其他服務或取得節點憑證。[Worker MCP 契約](../../contracts/worker-mcp-v1.md) · [領域 MCP 契約](../../contracts/mcp.md)

## 外部 Agent 擔任 Manager 的適用範圍

建議讓 Agent 產生任務拆解與分工草案，由操作者決定是否送件。心跳、租約續期、重送與取消回收交由常駐 runtime；這些操作需要在模型等待、斷線及程序重啟時維持一致。若要授權 Agent 自動建立子任務，需要另外定義可操作的 Project、每次規劃的額度、重複送件處理及父子任務稽核。領件與委派需分別配置節點與消費端身分。[節點契約](../../contracts/agent-nodes-v1.md)

## 對外常駐連線

Gateway 可能位於無法對外建立連線的網段，所以對外模式下**所有連線一律由外部服務主動建立**，Gateway 不保存也不使用客戶端的回連位址。派工、取消、推論與清冊更新都透過客戶端已建立的 session 完成。正式契約見[節點 session v1](../../contracts/node-sessions-v1.md)，需求與決策（D1–D9）見[規格](../requirements/outbound-sessions/spec.md)，設計理由見[介面設計](../requirements/outbound-sessions/interfaces.md)。

### 角色與元件

| 角色 | 節點身分／Provider | 程式與 Skill | 說明 |
| --- | --- | --- | --- |
| Director | Gateway | `cmd/gateway` | 保存任務、政策、租約與結果，依能力、範圍、模型與名額派工。 |
| Worker 模式 | `worker/self_managed/external`，容量 1 | `worker-mcp serve`＋`corgi-worker` | 一個常駐服務、一個名額，一次一件任務。 |
| Manager 模式（工頭） | `manager/self_managed/external`，容量 1–64 | `worker-mcp serve`＋`corgi-manager-mode` | 同一個常駐服務宣告多個 Worker 群組，替每個空名額領件。確定性程式，不由 AI 拆解或調度。 |
| 推論供應服務 | `mcp_manager` Provider（`connection_mode: outbound`） | `manager.py`＋`corgi-manager` | 替 Gateway 執行受管模型推論，和工頭無關。憑證與路徑（`/v1/model-providers/…`）與節點（`/v1/nodes/…`）互不相通。 |

Worker 模式等同只有一個名額的 Manager 模式。一個 Worker 就是一個 Agent 宿主程序（Claude Code、Codex 等），一次只處理一件任務，做完即結束，不持有任何憑證。

### 整體拓撲

```mermaid
flowchart LR
  subgraph EXT["外部網段（主動連出）"]
    SV["worker-mcp serve<br/>Worker／Manager 模式"]
    H["宿主程序<br/>worker-mcp attach"]
    MP["manager.py<br/>推論供應服務"]
    UP["模型上游"]
  end
  subgraph GW["Gateway 內網（不需對外連線）"]
    G1["Gateway 實例 A"]
    G2["Gateway 實例 B"]
    PG[("PostgreSQL<br/>LISTEN/NOTIFY")]
  end
  SV -- "WS 優先／長輪詢備援<br/>/v1/nodes/{id}/sessions" --> G1
  MP -- "WS 優先／長輪詢備援<br/>/v1/model-providers/{id}/sessions" --> G2
  SV -. "本機 attach socket 0600" .- H
  MP --> UP
  G1 <--> PG
  G2 <--> PG
```

### Session、epoch 與傳輸

1. 客戶端 `POST …/sessions` 開 session，取得 `session_id`、單調遞增的 `epoch` 與兩條傳輸路徑。同一身分同時只有一個有效 session：新 session 讓舊的失效，舊程序收到 `session_superseded`（WS 關閉碼 `4009`）後停止領件並結束。
2. **WebSocket 優先**，只負責心跳與下行的狀態通知。**領件、提交、工具授權、推論接受與結果等會改變狀態的操作一律走 HTTP 並帶冪等鍵**（D1）。
3. 升級被 Proxy 擋下（非 `101`）或 5 分鐘內異常中斷 3 次，同一 session 改用**長輪詢**（等待上限 25 秒），每 30 分鐘重試 WebSocket。切換傳輸不改變 `session_id`、`epoch` 與租約。
4. 通知為狀態型（D2）：每則 `state` 帶完整最新狀態，遺失只會延遲。`LeaseTTL` 預設 60 秒，長輪詢等待上限受 `LeaseTTL ÷ 2 − 5 秒` 限制（D5）。
5. 斷線容忍：短暫中斷不使租約失效，重連後先以租約對帳再領件。重連退避閒置時上限 30 秒；持有未結束的 attempt 或已接受的推論呼叫時上限 2 秒，確保 45 秒中斷後仍能在租約到期前恢復。超過租約期限沿用既有回收流程（`stale_lease`）。

```mermaid
sequenceDiagram
  participant C as 客戶端（serve）
  participant G as Gateway
  C->>G: POST /sessions
  G-->>C: session_id、epoch、transports
  C->>G: WebSocket 升級
  alt 升級成功（101）
    C-)G: heartbeat（seq）
    G-)C: state（ack、work_available）
  else Proxy 擋下
    loop 長輪詢（≤25 秒）
      C->>G: POST /poll（心跳內容）
      G-->>C: state（wake_reason）
    end
    Note over C,G: 每 30 分鐘重試 WebSocket
  end
  C->>G: POST /claim（HTTP、冪等）
  G-->>C: Assignment
```

### 跨實例喚醒（LISTEN/NOTIFY）

多個 Gateway 實例共用 PostgreSQL。任務入列、取消、撤權、停派與待處理推論在**寫入交易內**送出 `NOTIFY`，提交後才發布；每個實例以一條 `LISTEN` 連線接收並喚醒本機持有該 session 的連線，因此送件與 session 可分在不同實例。通知遺失時自我修正：客戶端有空名額時距上次領件超過 25 秒也會呼叫 `/claim`，最差延遲退化為一個長輪詢週期。等待期間不占資料庫連線或交易。

```mermaid
sequenceDiagram
  participant U as 送件方
  participant A as 實例 A
  participant DB as PostgreSQL
  participant B as 實例 B（持有 session）
  participant C as 客戶端
  U->>A: 送件
  A->>DB: 寫入並 NOTIFY（同一交易）
  DB-->>B: 提交後通知
  B-)C: state（work_available）
  C->>B: POST /claim
  B-->>C: Assignment
```

### Worker 模式與 Manager 模式

兩種模式共用 `worker-mcp serve`，一個節點身分、一個 session。

| 項目 | Worker 模式 | Manager 模式 |
| --- | --- | --- |
| 節點 | `kind: worker`，容量固定 1 | `kind: manager`，容量 1–64 |
| 群組 | 單一容量 1 的群組 | `worker_pools` 最多 16 組，每組 `pool_id`、`model`、`capacity`，加總不得超過節點容量 |
| 領件 | 沿用節點預設群組 | 每個空名額各自 `/claim`，帶成對的 `worker_pool`、`worker_slot` |
| 模型派工 | — | 公司 Agent 的 `external_models` 有值時，只派給宣告相符模型的群組；群組未宣告模型代表不限 |

名額共同管理（D3）：Gateway 依「該群組未結束的 attempt 數」控制派工量，Manager 指定實際的 `worker_slot`（`0…capacity−1`），兩者不一致時以較嚴格者為準，違反回 `409 capacity_exhausted`。attempt 記錄 `worker_pool`、`worker_slot`、`worker_model`，管理台任務明細與節點頁（`connection_state`、`transport`、`worker_pools` 的使用中／上限）都可查到。

### 常駐服務 serve／attach

```mermaid
flowchart TB
  S["worker-mcp serve<br/>持有 token、session、journal"] -->|每個空名額領件| A["attempt"]
  A --> SK["建立 state_dir/attach/&lt;attempt&gt;.sock"]
  SK --> P["啟動宿主（argv 陣列、獨立程序群組、env_allowlist）"]
  P --> AT["worker-mcp attach<br/>轉送 stdio ↔ socket"]
  AT -->|check_in、claim、call_tool、finish| S
  S -->|結束／取消／逾時| R["確認程序群組消失 → 提交結果或回收 → 釋放名額"]
```

- 常駐服務負責連線、心跳、租約、領件與宿主生命週期；宿主不持有節點 token 或 callback 憑證，只繼承 `env_allowlist` 與 `CORGI_WORKER_ATTACH`。attach socket 權限 `0600`，一個 socket 只服務一個 attempt。
- 宿主異常結束：確認程序群組已消失後提交 `failed`（工具結果未明時保留收據）。取消與逾時：`stop_grace_seconds` 後對程序群組送 SIGTERM、再 SIGKILL。服務重啟：先終止舊宿主並以 journal 對帳舊租約，不重做舊工作，才重新領件。
- 預設以常駐模式部署；安裝前須向使用者說明運作、資源、權限與停止方式並取得同意。舊的單件 stdio 模式（宿主自行啟動 `worker-mcp -config`）保留給相容與除錯。[Worker MCP 指南](../guides/worker-mcp.md#常駐模式serveattach預設)

### 推論供應連出

`outbound` 推論供應服務以 Provider token 開 session，回報清冊（`manager_id`、`revision`、`models`）、`max_workers` 與忙碌數。Gateway 不做背景同步，也不連入服務。`inbound`（Gateway 連到服務的 `/mcp`）維持不變，`connection_mode` 建立後不可變更。

呼叫採**提供、接受兩段式**，確保正文只交付一次：`offers` 只含 `call_id` 與 `deadline`，不含正文；服務對某筆呼叫 `accept` 後才取得推論內容，完成後以 `result` 提交。

```mermaid
stateDiagram-v2
  [*] --> queued
  queued --> offered: 有空名額，提供 offer
  queued --> not_sent: 2 秒內無名額或截止時間到
  offered --> accepted: accept
  offered --> queued: 5 秒未接受
  accepted --> succeeded: result
  accepted --> failed: upstream_failed
  accepted --> not_sent: 服務拒絕（名額滿、模型或 revision 不符）
  accepted --> unknown: 逾時、斷線、session 被取代或過期
  succeeded --> [*]
  failed --> [*]
  not_sent --> [*]
  unknown --> [*]
```

| 終態 | 意義 | 後續 |
| --- | --- | --- |
| `not_sent` | 未聯絡上游（`accepted` 之前的失敗一律是此態） | 可走備援路由 |
| `failed` | 上游回覆確定的錯誤 | 不重送 |
| `unknown` | 已接受後逾時或斷線 | 保留對帳，不重送上游 |

- 名額共同管理：Gateway 每次最多提供 `min(free_slots, max_workers − 進行中數)` 筆；服務仍可用 `not_sent` 拒絕。session 斷線時 `available_until`（最後心跳 + 60 秒）內新推論立即 `not_sent`；超過後模型自清冊下架，`/model` 回 `403 policy_denied`，收據維持原終態。
- 憑證：Gateway 核發 Bearer token、只存雜湊，沿用核發、輪替（`overlap_seconds`）與撤銷流程，並預留 `mtls` 類型（本版不實作，D7）。
- 加密與保留：請求與結果以既有 `EncryptionKey` 加密存入資料庫，呼叫終結即清除正文，中繼資料保留 7 天（D8）。日誌、回應與資料庫不含明文 token、Authorization 標頭或推論正文。

### 推論期限與長推論

單次推論期限由 `GATEWAY_MODEL_CALL_TIMEOUT` 統一設定（預設 300 秒，範圍 10–3600），套用到 `openai_compatible`、`inbound` 與 `outbound`。每次呼叫附上 `deadline`，推論供應服務對上游的逾時取 `deadline − 現在 − 5 秒`；`node_direct` 節點以 session 回應的 `model_call_timeout_seconds` 作為直連逾時。

`/model` 長推論（D9）：節點帶 `X-Gateway-Model-Wait: 1`，Gateway 最多等 25 秒，未完成回 `202 pending`（不扣額度、不建新收據）；節點以相同內容與 `request_id` 重送繼續等，完成後回原本的 `200`，上游只呼叫一次。重送打到其他實例時由 `NOTIFY` 取得結果。因此長推論不受 Gateway 或 Proxy 的連線逾時影響。未帶標頭的舊客戶端同步等待，上限 `min(期限, 60 秒)`，進行中的重送回 `409 model_request_pending`。

### 退回路徑

新機制逐節點、逐 Provider 選用，Gateway 繼續完整支援舊方式（OS-11）：

| 項目 | 退回方式 |
| --- | --- |
| Gateway 不支援（`POST /sessions` 回 `404`） | 客戶端自動退回 `/heartbeat` 與輪詢，記錄一次警告。 |
| WebSocket 不可用 | 自動改長輪詢，功能相同。 |
| 常駐服務 | 退回單件 stdio 模式（`worker-mcp -config`）。同一節點同時只能有一個程序持有憑證。 |
| 推論供應服務 | 改回 `inbound` 或停止使用 `outbound`；`inbound` 行為不變。Provider 的 `connection_mode` 建立後不可改，需另建 Provider。 |
| 長推論 | 不帶 `X-Gateway-Model-Wait` 即為舊的同步行為。 |
| LISTEN 連線失效 | 功能正確，延遲退化至一個心跳或長輪詢週期（≤ 25 秒）。 |
