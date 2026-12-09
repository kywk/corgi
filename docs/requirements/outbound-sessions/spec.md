# 對外常駐連線規格

外部 Agent 須長時間穩定在線，並即時接受 Gateway 調度。Gateway 可能位於無法對外建立連線的網段，所以連線一律由外部服務主動建立。介面見[介面設計](interfaces.md)，批次見[實作計畫](implementation.md)，分工見[分工任務](delegation.md)，派工見[開工說明](kickoff.md)，結果記於[驗收紀錄](acceptance.md)。

## 角色

Gateway 扮演 **Director**：決定哪件任務交給誰，並管理租約與授權。外部 Agent 以兩種模式接受調度。

| 角色 | 比喻 | 節點身分 | 說明 |
| --- | --- | --- | --- |
| Director | 導演 | Gateway | 保存任務、政策、租約與結果；依能力、範圍、模型與名額派工。 |
| Manager 模式 | 工班的工頭 | `manager/self_managed/external`，容量 N | 一個常駐服務、一個節點身分。註冊時向 Gateway 說明底下有幾個 Worker、各自使用哪個模型。Gateway 把任務派給 Manager，Manager 交給空閒的 Worker。 |
| Worker 模式 | 獨立的工讀生 | `worker/self_managed/external`，容量 1 | 一個常駐服務、一個 Worker，一次一件任務。 |
| Worker | 工人 | 不另設身分 | 一個 Agent 宿主程序（Claude Code、Codex 等），一次只執行一件任務，做完就結束。 |
| 常駐服務 | — | 持有節點身分 | `worker-mcp serve`。負責連線、心跳、租約、領件與 Worker 程序的生命週期。兩種模式共用同一個程式；Worker 模式等同只有一個 Worker 的 Manager 模式。 |
| 推論供應服務 | 模型供應商 | `mcp_manager` Provider | 原本的 `manager.py`，替 Gateway 執行受管模型推論，和工頭無關。為了相容，Provider 種類值仍為 `mcp_manager`。 |

Manager 模式的工頭是確定性程式，依名額與模型分配任務。讓 AI 自行拆解任務或決定調度不在本規格範圍內。[外部 Agent 擔任 Manager 的適用範圍](../../architecture/execution.md#外部-agent-擔任-manager-的適用範圍)

## 現況與問題

| 對象 | 現行機制 | 問題 |
| --- | --- | --- |
| 外部 Worker | stdio 轉接器在 `check_in` 後依 `heartbeat_interval_seconds`（預設 10 秒）送 HTTP 心跳；一個 Agent 工作階段只領一件，完成後停止心跳。 | 在線時間取決於 Agent 工作階段，結束 30 秒後節點離線。沒有派工通知，只能由宿主重新叫起。外部身分限定容量 1，無法以一個身分管理多個 Worker。 |
| 內建節點（`cmd/node`） | runtime 以 `PollInterval`（預設 500ms）輪詢 `/claim`。 | 閒置節點每秒兩次請求，節點增加時 Gateway 負載線性成長。 |
| 推論供應服務 | Gateway 每 30 秒主動呼叫服務的 `/mcp` 同步清冊，推論時也由 Gateway 連入。 | Gateway 必須能對外連線，違反網路限制。 |
| 推論期限 | 推論供應服務對上游等 90 秒；Gateway 呼叫模型的逾時 60 秒；HTTP `WriteTimeout` 75 秒。 | 三者不一致，也無法調整。長推論時節點會先被 Gateway 斷線。 |

## 需求與驗收

| 編號 | 需求 | 可觀察的驗收結果 |
| --- | --- | --- |
| OS-01 連線方向 | 對外模式下，所有連線都由常駐服務或推論供應服務主動建立。Gateway 不需要任何對外連線即可完成派工、取消、推論與清冊更新。 | Gateway 主機封鎖所有對外連線後，Manager 模式、Worker 模式與 `outbound` 推論供應服務都能完成工作。 |
| OS-02 常駐與即時調度 | 客戶端以 WebSocket 維持 session，無法使用時自動改用長輪詢。新任務入列、取消、撤權、停派及待處理推論會即時通知對應的 session。 | 同一實例上，新任務到領件 p95 ≤ 1 秒；跨實例 ≤ 2 秒；取消送達 p95 ≤ 1 秒。長輪詢備援下延遲相同，閒置時每分鐘請求數 ≤ 3。 |
| OS-03 傳輸備援 | WebSocket 被 Proxy 阻擋或反覆中斷時，客戶端在同一 session 改用長輪詢，並定期嘗試回到 WebSocket。兩種傳輸的訊息內容相同。 | Proxy 拒絕升級連線時，客戶端 30 秒內改用長輪詢並持續工作。阻擋解除後，下一次重試回到 WebSocket。 |
| OS-04 斷線容忍 | 網路短暫中斷不使租約失效。超過租約期限時沿用既有回收流程。重連後先用租約對帳再領件。 | 中斷 45 秒後恢復：原 attempt 繼續並成功提交。中斷 70 秒：Gateway 回收租約，Worker 停止並回報 `stale_lease`，沒有重複執行。 |
| OS-05 單一有效 session | 同一節點身分或推論供應服務同時只有一個有效 session，新 session 讓舊的失效。 | 同一身分啟動兩個程序：只有 `epoch` 最新者能領件；舊程序收到 `session_superseded` 後停止領件並結束。 |
| OS-06 常駐服務 | 連線、心跳、租約與 Worker 生命週期由常駐服務負責，每個 Worker 只處理一件任務。Worker 程序異常結束時，常駐服務負責回收並回報。預設以常駐模式部署。 | 處理中強制結束 Worker 程序：節點維持在線，attempt 依證據回報 `failed` 或回收，該名額之後正常領件。常駐服務重啟後先對帳舊租約。 |
| OS-07 Manager 模式 | Manager 註冊時宣告 Worker 群組（模型與數量）。Gateway 依群組名額派工，Manager 交給該群組的空閒 Worker。外部 Agent 可指定接受的模型，Gateway 只派給宣告相符模型的群組。 | 宣告 `claude` 群組 3 個、`codex` 群組 2 個：同時送 6 件不限模型的任務，5 件執行、1 件排隊。只接受 codex 模型的任務只派到 `codex` 群組。管理台可依 attempt 查到群組與 Worker 編號。 |
| OS-08 推論供應反向呼叫 | `outbound` 推論供應服務以 session 回報清冊、容量與忙碌數，收到通知後接受推論並提交結果。未被接受前逾時算 `not_sent`，接受後逾時或斷線算 `unknown`。 | `max_workers` 為 N 時，同時 N+1 個推論中的第 N+1 個得到 `not_sent`，可走既有備援路由。服務接受呼叫後被終止，對應收據為 `unknown`，不重送上游。 |
| OS-09 推論期限 | 單次推論期限由 Gateway 以環境變數設定，套用到所有 Provider。長推論不受 Gateway 或 Proxy 的連線逾時影響。 | 設定 `GATEWAY_MODEL_CALL_TIMEOUT=300`，一個 4 分鐘的推論經過 60 秒逾時的 Proxy 仍能成功，且只呼叫上游一次。 |
| OS-10 多實例 | Gateway 多實例共用 PostgreSQL 時，任一實例的狀態變更可通知其他實例上的 session。通知遺失時，最晚在一個心跳或長輪詢週期內自我修正。 | 兩個實例分別承接送件與 session，延遲符合 OS-02。停用 LISTEN 連線後功能正確，延遲退化為 ≤ 25 秒。 |
| OS-11 連線與推論供應 | 節點只以 session 連線，WebSocket 被拒時改用長輪詢。`inbound` 推論供應服務保留；`outbound` 逐 Provider 選用。 | A2–A5 與 Provider 回歸通過；WebSocket 被拒時長輪詢可運作。 |
| OS-12 安全 | 憑證只由客戶端持有並以 Bearer 送出，Gateway 只保存雜湊，並預留日後加入 mTLS 的欄位。在途推論內容加密保存，完成即清除正文。本機 attach socket 只有服務帳號可存取，Worker 程序拿不到節點憑證。 | 資料庫、回應、日誌不含明文 token、Authorization 標頭或推論正文。其他身分的 token 開 session 回 `404`；其他使用者無法連上 attach socket。 |
| OS-13 可觀測性 | 提供 session、傳輸別、通知延遲、備援切換、session 被取代、Worker 群組使用率及推論結果的指標。管理台顯示連線狀態與 Worker 群組。 | `/metrics` 可讀取指標。管理台節點與 Provider 頁顯示 `connection_state`、`transport`、`last_seen_at`、`epoch`，Manager 節點另顯示各群組的使用中／上限。 |

## 範圍外

- 讓一個 Worker 同時處理多件任務。
- 讓 AI 自行拆解任務、建立子任務或決定派工。
- 推論串流回應。推論供應服務仍只執行非串流 Chat Completions。
- 驗證外部 Agent 宣告的模型是否屬實。外部路由的模型由宿主自行使用，Gateway 無法逐次計量，宣告值只用於派工與顯示。

## 決策

| 編號 | 決策 | 決議 | 狀態 |
| --- | --- | --- | --- |
| D1 傳輸 | 連線使用的傳輸方式 | WebSocket 優先，長輪詢為備援。WebSocket 只負責下行通知與心跳；領件、提交、工具授權、推論接受與結果等會改變狀態的操作，維持 HTTP 端點與冪等鍵。Go 端使用 `github.com/coder/websocket`；Python 推論供應服務使用 `websockets` 套件，未安裝時自動只用長輪詢。 | 已決議 2026-12-07 |
| D2 通知語意 | 訊息遺失時的處理 | 節點採狀態型通知：每則通知都附完整的最新狀態，遺失只會延遲，不會漏掉狀態。推論呼叫採「提供、接受」兩段式，確保只交付一次。 | 已決議 2026-12-07 |
| D3 Worker 與名額 | 一個 Worker 處理幾件；並行由誰管理 | 一個 Worker 一次只執行一件任務。Manager 模式以一個節點身分宣告 Worker 群組與容量，Gateway 依群組控制派工量，Manager 指派實際的 Worker。Worker 模式容量固定為 1。推論供應服務另以 `max_workers` 宣告推論名額，由 Gateway 與服務共同控制。 | 已決議 2026-12-07 |
| D4 常駐服務 | 實作基底與預設模式 | 以 `cmd/worker-mcp` 的 bridge 為基底，新增 `serve`／`attach` 子命令，兩種模式共用。**預設為常駐模式**；單件 stdio 模式保留給相容與除錯。Skill 須向使用者說明常駐服務的運作、資源占用、權限與停止方式，取得同意後才安裝。 | 已決議 2026-12-07 |
| D5 租約期限 | `LeaseTTL` 與等待上限 | 長輪詢等待上限 25 秒。`LeaseTTL` 預設由 30 秒改為 60 秒，並強制等待上限 ≤ `LeaseTTL ÷ 2 − 5 秒`。代價是當機節點的回收時間延長為 60 秒。 | 已決議 2026-12-07 |
| D6 推論期限 | 單次推論的期限 | 由 Gateway 設定，套用到所有 Provider。`GATEWAY_MODEL_CALL_TIMEOUT` 預設 300 秒。每次呼叫附上截止時間，推論供應服務對上游的逾時取「剩餘時間 − 5 秒」。等待可用名額最多 2 秒，逾時回 `not_sent`。 | 已決議 2026-12-07 |
| D7 憑證 | `outbound` 推論供應服務的身分驗證 | Gateway 核發 token、只存雜湊，沿用節點憑證的核發、輪替與撤銷流程。資料表與契約預留 mTLS 憑證類型，本版不實作。 | 已決議 2026-12-07 |
| D8 在途內容 | 推論請求與回應的保存方式 | 以既有 `EncryptionKey` 加密存入資料庫，呼叫終結即清除正文，中繼資料保留 7 天。 | 已決議 2026-12-07 |
| D9 長推論傳輸 | 長推論如何穿過 Gateway 與 Proxy 的逾時 | 結果也採長輪詢：節點的 `/model` 請求最多等 25 秒，未完成就回「處理中」，節點以同一 `request_id` 重送繼續等。舊客戶端維持同步等待，上限 60 秒。 | 已決議 2026-12-07 |
