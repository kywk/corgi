# 對外常駐連線分工任務

依[實作計畫](implementation.md)的批次進場。每個任務只載入[開工說明](kickoff.md)列出的先讀文件與 fixture。共用介面要變更時，先由 OS01 更新契約與 fixture，再通知受影響的任務。

## 任務

| 任務 | 批次 | 寫入範圍 | 依賴 | 交付與退出條件 |
| --- | --- | --- | --- | --- |
| OS01 契約整合 | S0、S5 | `contracts/`（新增 `node-sessions-v1.md`；更新 `agent-nodes-v1.md`、`workbench-providers-v1.md`、`worker-mcp-v1.md`、OpenAPI、fixtures）、本目錄文件、`docs/architecture/execution.md` | 無 | 依[介面設計](interfaces.md)凍結端點、訊息、錯誤碼、範例與相容規則；保留遷移號碼；確認新依賴授權。S5 更新架構文件並彙整驗收。 |
| OS02 Gateway 通知與傳輸基礎 | S1 | `internal/gateway/` 新增 session 傳輸相關檔案、`cmd/gateway` 設定與指標、`go.mod` | OS01 | LISTEN 連線（斷線自動重連）、依身分登記等待者、WebSocket 連線管理（ping、單一寫出者、寫出逾時）、長輪詢掛住、每實例上限與 `503`、`NOTIFY` 輔助函式、指標。提供 OS03、OS09 共用的 Go 介面與單元測試。 |
| OS03 Gateway 節點 session | S1 | `internal/gateway/nodes*.go`、遷移 `035.sql`、各通知來源的寫入交易 | OS01、OS02 | 節點 session 端點、epoch 隔離、單一有效傳輸、所有通知來源送出 `NOTIFY`、`LeaseTTL` 預設與等待上限檢查。PostgreSQL 測試涵蓋取代、過期、傳輸替換、跨範圍拒絕。 |
| OS04 Runtime 節點客戶端 | S1 | `runtime/client.go`、`runtime/manager.go`、`cmd/node` | OS01；整合時依 OS03 | 以 session 取代 500ms 輪詢；WebSocket 優先、長輪詢備援；退避與抖動；收到 `session_superseded` 時停止；不支援時退回舊協定。既有 runtime 測試全數通過。 |
| OS05 Worker 客戶端 session | S2 | `cmd/worker-mcp/{bridge,gateway}.go` 與新增的 session 客戶端檔案、`plugins/worker/skills/corgi-worker/scripts/worker.sh`、`plugins/worker/bundle.py` | OS03 | 以 session 取代計時心跳（含傳輸備援）；舊 Gateway 退回計時心跳；編譯結果依原始碼摘要快取。A4 回歸通過。 |
| OS06 常駐服務（Worker 模式） | S2 | `cmd/worker-mcp` 的 `serve`、`attach`、子程序監看、以 attempt 為單位的 journal；`plugins/worker`（Skill、範例設定、launchd／systemd 範本）；`docs/guides/worker-mcp.md` | OS05 | 依介面設計完成 attach socket、環境變數白名單、取消與逾時、重啟對帳。程式結構須支援多群組多名額，Worker 模式只是一個群組、一個名額。Skill 預設常駐，說明運作、資源占用、權限與停止方式，取得同意後才安裝。真實宿主連續三件任務的證據。 |
| OS07 Gateway Manager 模式 | S3 | `internal/gateway/nodes*.go` 的註冊、心跳與領件、公司 Agent 設定、遷移 `036.sql` | OS03 | 外部 `manager` 節點與容量上限 64、群組宣告驗證與變更、群組名額派工、`worker_slot` 核對、`external_models` 篩選、attempt 記錄群組與 Worker 編號、指標。外部 `worker` 的容量 1 限制維持。 |
| OS08 常駐服務（Manager 模式） | S3 | `cmd/worker-mcp` 多群組排程；`plugins/manager` 新增 Manager 模式 Skill 與範例設定 | OS06、OS07 | 每個空名額各自領件、獨立工作目錄、依群組啟動宿主、名額回收。Skill 引導使用者設定群組、模型、數量與宿主指令，說明常駐服務並取得同意。 |
| OS09 Gateway 推論供應連出與推論期限 | S4 | `internal/gateway/workbench_provider*.go`、`internal/gateway/models.go`、遷移 `037.sql`、`cmd/gateway` 設定 | OS02 | `connection_mode`、token 核發／輪替／撤銷（預留 `mtls`）、推論 session、提供／接受／結果、呼叫狀態機與加密保存、名額共同管理、`outbound` 不做背景同步。`GATEWAY_MODEL_CALL_TIMEOUT` 套用所有 Provider；`/model` 長推論。`inbound` 回歸與收據對帳測試通過。 |
| OS10 推論供應服務用戶端 | S4 | `plugins/manager/skills/corgi-manager/`（`manager.py`、測試、SKILL.md、範例設定）、`plugins/manager/test_manager.py` | OS01；整合時依 OS09 | 新增連出模式：開 session、WebSocket（`websockets` 套件，未安裝時自動長輪詢）、接受與結果重送、依名額平行處理、依截止時間計算上游逾時、退避。保留 `inbound` 模式。Skill 改稱「推論供應服務」，和 Manager 模式區分。 |
| OS11 管理台 | S3–S5 | `ui/admin`、`ui/packages/design-system` | OS01（fixture）；整合時依 OS03、OS07、OS09 | 節點與 Provider 頁顯示連線狀態、傳輸、最後連線時間與 epoch；Manager 節點顯示各群組使用中／上限；attempt 詳情顯示群組與 Worker 編號；Agent 表單支援 `external_models`；Provider 表單支援 `connection_mode` 與憑證核發／輪替／撤銷，憑證只顯示一次。鍵盤與 390px 驗收。 |
| OS12 QA／SRE | S1–S5 | `integration/`、`deploy/`、`docs/guides/`（Proxy 與常駐服務部署） | OS01 起準備；放行依各批 | 多實例、網路故障、Proxy 拒絕升級、負載、滾動重啟、切換與退回演練；測試環境 試行。回填[驗收紀錄](acceptance.md)。 |

## 共用介面主責

| 介面 | 唯一寫入主責 | 使用者 |
| --- | --- | --- |
| session、傳輸、Manager 模式的契約與 fixture | OS01 | OS03–OS08、OS11、OS12 |
| 推論供應與推論期限的契約與 fixture | OS01 | OS09、OS10、OS11 |
| 通知與傳輸的 Go 介面 | OS02 | OS03、OS09 |
| `gateway_node_sessions` 與節點連線投影 | OS03 | OS07、OS11、OS12 |
| Worker 群組、`external_models` 與 attempt 群組欄位 | OS07 | OS08、OS11 |
| 常駐服務設定格式、attach socket 協定 | OS06 | OS08、Skill 使用者、OS12 |
| `gateway_model_provider_calls` 與收據對應 | OS09 | OS12、帳務查詢 |

## 平行與順序

- S0 完成後，OS02、OS04、OS10、OS11、OS12 的準備工作可同時開工；OS04、OS10、OS11 先接 fixture。
- OS03 與 OS09 都依賴 OS02 的通知與傳輸介面。OS02 先交付介面與假實作，讓兩者可以平行。
- OS05 等 OS03 合併後整合；OS06 等 OS05；OS07 等 OS03；OS08 等 OS06 與 OS07。
- 三個遷移檔只由各自負責的任務寫入。其他分支需要新遷移時，向 OS01 取號。

## 交接規則

每次交接提供：任務編號、提交、異動檔案、相容性變更、使用的 fixture、重跑指令、執行環境與結果、尚待驗證的條件。資料庫整合測試、跨程序測試與真實宿主測試的結果分開列出。驗收紀錄同時填入規格編號（OS-xx）與任務編號（OSxx）。

| 規格 | 主要交付任務 |
| --- | --- |
| OS-01 連線方向、OS-11 相容 | OS01、OS03、OS09、OS12 |
| OS-02 即時調度、OS-03 傳輸備援、OS-10 多實例 | OS02、OS03、OS04、OS05 |
| OS-04 斷線容忍、OS-05 單一 session | OS03、OS04、OS05 |
| OS-06 常駐服務 | OS06、OS08 |
| OS-07 Manager 模式 | OS07、OS08、OS11 |
| OS-08 推論供應反向呼叫、OS-09 推論期限 | OS09、OS10 |
| OS-12 安全、OS-13 可觀測性 | OS02、OS06、OS09、OS11 |
