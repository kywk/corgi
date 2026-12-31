# 地端 HA 執行與驗收

[English](../en/architecture/execution.md) | 繁體中文

[四種啟動模式](../../cmd/corgi-gateway/README.zh-TW.md)共用同一份 [Flyway 遷移序列](../../db/README.zh-TW.md) 與密鑰設定。先在空庫 `migrate`、`validate`，再啟動服務。多副本必須使用一致的 `GATEWAY_PUBLIC_URL`、`GATEWAY_KEY_ID`、`GATEWAY_SIGNING_SEED`、版本化靜態加密金鑰（`GATEWAY_ENCRYPTION_KEYS` 或 `GATEWAY_ENCRYPTION_KEY`）與 `GATEWAY_UPSTREAM_ALLOWLIST`。

## 路由與跨副本狀態

- **負載平衡與分流**：
  - 負載平衡器後放至少兩個 `all` 副本，或分別為 `control-plane`、`data-plane` 和 `worker` 提供備援。代理須覆寫 `X-Forwarded-Proto`，保留對外前綴資訊，轉送至 Gateway 時移除部署前綴。
  - 分角色部署時：
    - `GET /v1/projects/{projectIdOrSlug}/agents`（含 `/{alias}`）、管理台 `/v1/admin/*`、`/v1/.well-known/jwks.json`、子專案佈建，以及 Outbound 反向連線 `/v1/upstream/outbound/{connect,poll,send}` 送往 **Control Plane**（`/v1/upstream/outbound/connect` 須支援 WebSocket `Upgrade` 並取消寫入逾時限制；`/poll` 長輪詢建議代理逾時高於 30 秒）。
    - `/{alias}/.well-known/agent-card.json`、`/http/*`、`/a2a` 與 `/v1/projects/{projectId}/mcp` 送往 **Data Plane**（允許 A2A SSE、關閉串流緩衝、調整代理閒置逾時）。
  - Control Plane 模式同時掛載物件儲存、排程與帳務元件，以在 Outbound `a2a.event` 終態時寫入 MinIO 成果、簽發 `receipt/v1` JWS 並在完成狀態的同一交易記錄 `usage/v1`。帳本寫入失敗時只放棄該筆用量，任務仍會完成。
- **PostgreSQL HA（Patroni、PgBouncer）**：保存授權、統一上游目標（`catalog_upstream_agents`）、Agent 憑證（`scheduler_agent_credentials`）、任務譜系（`parent_task_id`）、Attempt 租約與 `billing_cost_ledger`。排程採短交易並由背景 `worker`（`ExpiryReaper`）回收過期租約、釋放 Outbound 槽位與未結算預留，從交易式 outbox 投遞 Webhook 事件（只領取有空處理的筆數，緩慢端點不影響其他投遞），並定期比對 Direct Agent 的 Agent Card。比對以資料庫列認領，多個 `worker` 不會重複讀取同一份 Card。
- **Redis HA**：供跨副本限流（任務級 `rateLimitRps`）、即時事件推播與 Outbound Hub 狀態協調。Sentinel 部署另設 `GATEWAY_REDIS_MASTER`，視需要注入 `GATEWAY_REDIS_PASSWORD`、`GATEWAY_REDIS_SENTINEL_PASSWORD`。所有 `control-plane`、`data-plane` 與 `all` 副本使用同一 MinIO 叢集與 bucket。
  - **Session 與槽位鍵**：`session:agent:<ws>:<proj>:<agent>`（記錄 `<instanceID>:<sessionID>`，TTL 30 秒）與 `runtime:agent:<ws>:<proj>:<agent>`（`agent-runtime/v1` 快照與 `availableSlots`/`maxSlots`，TTL 30 秒）。
  - **跨實例通道**：`outbound:cmd:<instanceID>`（下發 `a2a.request`／取消）、`outbound:ack:<attemptID>`（2 秒未確認投遞且尚無領件保留時才釋放槽位並重置任務）、`task:events:<taskID>`（跨副本即時推播 SSE 更新給 Data Plane）。
  - **原子 Lua 腳本**：`HUB_CLAIM_SLOT` 原子檢查連線與扣減 `availableSlots`；`HUB_RELEASE_SLOT` 於完成、進入 `input-required` 或未領件的租約回收時歸還槽位；`HUB_UNREGISTER_SESSION` 採 Compare-and-Delete，避免舊連線關閉時誤刪剛重連的新 Session。

## 首次送件、執行租約與事件恢復

本地首次派工以作用域與 messageId 保留任務，與任務建立共用同一筆交易。競爭者等候唯一鍵判定，再以新的 READ COMMITTED 查詢讀回原任務。任務刪除時一併刪除鍵。請勿將這項保證延伸到遠端轉送或補件。呼叫方式見[首次送件與重送](../guides/consumer-integration.md#首次送件與重送)。

執行端以 attemptId 與工作中的任務版本區分代次。續租依 PostgreSQL 時鐘檢查代理、發布專案、版本與到期時間。到期不得復活，延長不得越過任務期限。回收器鎖定任務後重查租期以免重派已續租的工作。WebSocket 進度還須符合領件 Session。一般心跳、缺少代次的訊息與長輪詢不授予續租權。

Gateway 訂閱中斷後退避重連並以持久狀態補查。事件只負責通知，未收到通知不能推定工作失敗。驗收必須區分以下三種時間。

- **已受理但回覆遺失**時，由另一副本沿用同鍵取得原任務。測試使用兩個連線池並關閉其一，尚未模擬資料庫主節點切換。
- **消費端持有者失效**時，10 秒目標是接下追查責任。未知結果不能以另一次推論補償。
- **執行中的 Agent 失聯**時，依 Attempt 租期及任務期限回收。消費端接手不會縮短有效執行租約。

## 測試環境驗收清單

1. **Outbound 反向連線、重連與租約回收**：
   - 使用 `corgi-bridge`（`mcp` 或 `a2a-proxy`）以 Bearer `<agent_token>` 連入 `/v1/upstream/outbound/connect`（並測試禁用 WebSocket 時自動降級 `/poll` + `/send`）。
   - 驗證斷線重連不誤刪新 Session、逾時 Attempt 由 `worker` `ExpiryReaper` 回收並釋放槽位與未結算預算預留。
2. **工頭派工（`manager-dispatch/v1`）與 `input-required`／取消級聯**：
   - 讓 `AI Manager` 查詢同專案（含母案授權範圍）可用 Worker 花名冊並依 `requiredSkills`／`preferredModel` 委派子任務，驗證 `parent_task_id` 譜系與深度上限（`8`）。
   - 驗證 `input-required` 暫停時即時釋放 Worker 槽位並接受補件續行，以及取消父任務時級聯取消所有進行中子任務。
3. **Direct Agent 安全邊界與即時 SSE**：
   - 驗證 Bearer／API Key Header／OAuth2 認證與 `GATEWAY_ENCRYPTION_KEYS` 多版本金鑰輪替解密（`v<N>:<ciphertext>`）。
   - 驗證預設封鎖私網／DNS Rebinding 與僅對 `GATEWAY_UPSTREAM_ALLOWLIST` 命中目標放行；對接標準 A2A Server 驗證超過 90 秒之即時 SSE 串流轉發與多模態 Parts。
   - 發布後修改上游 Agent Card，驗證 `cardCheck` 轉為 `drifted`、只留下一筆稽核，且用戶端取得的 Card 不變。
4. **跨副本一致、回條驗簽、對帳與跨租戶隔離**：
   - 輪流由不同副本發起串流與查詢同一任務，驗證成果、`receipt/v1` [離線驗簽](../../contracts/a2a.md#離線驗證執行回條)與 `usage/v1` 對帳寫入 `billing_cost_ledger`。
   - 測試任務級 `rateLimitRps`／`maxConcurrency` 限流與 Webhook 重送，並執行[子專案隔離](../../examples/subproject-provisioning/README.zh-TW.md)及未授權憑證拒絕測試，紀錄可用性、復原時間與拒絕結果。

以上是[架構目標](../adr/0016-on-prem-ha-modular-monolith.md)與[純粹 Agent Gateway 決策](../adr/0017-pure-agent-gateway-no-llm-proxy.md)的驗收條件。各環境的實測紀錄存放在版本控制外。

## 子任務與成果讀取

委派端先建立訂閱，再依工作區、專案與任務讀取狀態及版本。中間進度不必載入成果。終態或等待輸入時才取完整快照，重新核對版本，避免補件期間交付過時成果。通知斷線採退避重連，週期補查不因連續進度而延後。測試的 100 則進度案例只載入一次完整快照，不能據此推算真實吞吐。

成果先依資料庫順序收集並釋放連線，再依序讀取外部物件及驗證摘要。每件上限 32 MiB，整批共用 30 秒預算，較短的呼叫端期限優先。失敗不交付部分成果。單件上限不代表整批記憶體上限；高並發峰值及物件儲存主節點切換另於 H6、H7 驗證。

## Outbound 任務歸屬

`a2a.request` 由排程器在信封頂層加入任務的 workspaceId、projectId、實際領件 agentId 與 alias。Bridge 按接收順序處理派工及取消，領件時跳過失效代次，回報與釋放槽位須比對當次 attemptId。Gateway 仍負責最終租約與授權判定。詳見[接入契約](../guides/upstream-agent-integration.md)。

受管節點領件後，Redis 以發布專案、Agent 及 attemptId 保留容量，不隨 Session 或租約到期。註冊與心跳可用數上限為 maxSlots 扣除保留數。取消將原嘗試轉成待停止，並阻擋遲到交件。Gateway 先驗證及保存節點的退出與本地釋放觀測，再以 Lua 核對代次並移除保留。若 Redis 寫入失敗，節點須重送原始觀測。stop/v1 證明本地釋放，實際派工容量另由 ClaimSlot 驗證。
