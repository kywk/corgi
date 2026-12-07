# 對外常駐連線分批實作計畫

依[規格](spec.md)與[介面設計](interfaces.md)分六批交付。每批都可單獨部署與退回，而且不改變舊客戶端的行為。分工與寫入範圍見[分工任務](delegation.md)，派工見[開工說明](kickoff.md)，結果記於[驗收紀錄](acceptance.md)。

## 批次

| 批次 | 任務 | 前置 | 可交付成果 | 放行條件 |
| --- | --- | --- | --- | --- |
| S0 契約凍結 | OS01 | 無 | 凍結 `contracts/node-sessions-v1.md`、Provider 契約與節點契約的新章節、OpenAPI、fixture（開 session、兩種傳輸的 `state`、各通知原因、`session_superseded`、`session_expired`、Manager 模式群組與領件、推論呼叫各狀態、長推論 `202`）。保留遷移號碼 035–037。新增 `github.com/coder/websocket` 依賴的授權與版本確認。 | 契約測試能解析所有 fixture；OpenAPI 測試通過；各任務負責人確認寫入範圍。 |
| S1 Session 基礎 | OS02、OS03、OS04 | S0 | 通知基礎（LISTEN、等待者登記、上限保護、指標）。session 端點、WebSocket 與長輪詢兩種傳輸、epoch 隔離、遷移 035。`LeaseTTL` 預設改 60 秒並強制等待上限。`cmd/node` runtime 改用 session，作為參考客戶端。 | SA1、SA2、SA3、SA4、SA5 以 `cmd/node` 驗證通過。既有 `/heartbeat` 回歸通過。兩個 Gateway 實例的跨實例通知通過。 |
| S2 Worker 模式常駐 | OS05、OS06 | S1 | `worker-mcp` 改用 session（含傳輸備援）；`serve`／`attach`；子程序監看與回收；以 attempt 為單位的 journal；launchd 與 systemd 範本；`corgi-worker` Skill 改為預設常駐並完整說明；`worker.sh` 依原始碼摘要快取編譯結果。 | SA6、SA7 通過；A4 Worker MCP 回歸通過；真實 Claude Code 或 Codex 宿主連續處理三件任務，期間節點一直在線。 |
| S3 Manager 模式 | OS07、OS08 | S1；OS08 另需 S2 | Gateway：外部 `manager` 節點、Worker 群組宣告與核對、群組名額派工、`external_models`、attempt 記錄群組與 Worker 編號、遷移 036。常駐服務：多群組、每個名額各自領件與啟動宿主。新增 Manager 模式 Skill。 | SA8 通過。Worker 模式與既有外部 Worker 回歸通過。 |
| S4 推論供應連出與推論期限 | OS09、OS10 | S1 | Gateway：遷移 037、`connection_mode`、核發 token（預留 mTLS）、推論 session、提供／接受／結果、呼叫狀態機與加密保存、`GATEWAY_MODEL_CALL_TIMEOUT`、`/model` 長推論。推論供應服務：連出模式、WebSocket（`websockets` 套件）與長輪詢、依截止時間計算上游逾時。 | SA9、SA10、SA11 通過；`inbound` Provider 回歸通過；Gateway 封鎖對外連線時能完成推論。 |
| S5 管理台、整合與試行 | OS11、OS12、OS01 | S1–S4 | 管理台連線狀態、Worker 群組、Agent `external_models`、Provider 連線模式與憑證。負載與故障演練、Proxy 設定指南、架構與部署文件、試行環境 試行、切換與退回演練。 | SA1–SA13 全數通過，或明確標示待環境驗證；試行環境穩定運行 72 小時，期間沒有非預期的租約回收。 |

OS11（管理台）與 OS12（QA／SRE）在 S0 之後就以 fixture 先行開發；OS10 也可以先以 fixture 開發。

```
S0 ──▶ S1 ──┬──▶ S2 ──▶ S3（常駐服務端）──┐
            ├──▶ S3（Gateway 端）─────────┤
            └──▶ S4 ──────────────────────┴──▶ S5
```

## 部署順序

1. **Gateway 先行。** 所有實例先升級，再部署任何新客戶端。遷移只新增資料表與欄位。`LeaseTTL` 改為 60 秒只會讓租約變長，對舊節點沒有不良影響。
2. **確認 Proxy。** 部署者確認反向代理允許 WebSocket 升級、讀取逾時大於 60 秒、不緩衝回應。不允許升級的站點可以先上線，客戶端會改用長輪詢。Gateway 掛於子路徑時，須一併驗證路徑轉送。
3. **逐節點切換。** 先用新的節點身分驗證新客戶端，確認後再更換常駐節點。同一身分在新舊程序間切換時，先停止舊程序，再啟動新程序。
4. **Manager 模式。** 以新的 `manager` 節點身分建立，先只分配到測試 Workspace，確認群組派工後再擴大範圍。
5. **推論供應服務。** 建立新的 `outbound` Provider，核發 token 並啟動連出模式。確認推論成功後，把 Workspace grant 移到新 Provider，再停止舊的 `inbound` 服務。
6. **推論期限。** 先維持 `GATEWAY_MODEL_CALL_TIMEOUT` 預設值；長推論需求確認後，再依站點調整。

## 退回

| 層級 | 退回方式 | 保留項目 |
| --- | --- | --- |
| 常駐服務 | 停止服務，改回單件 stdio 模式。 | journal、租約、attempt 收據。 |
| Manager 模式 | 停派該節點，待執行中的 attempt 結束，再改用 Worker 模式節點。 | attempt 上的群組紀錄。 |
| 內建節點 | 以設定關閉 session，退回 `PollInterval` 輪詢。 | 同上。 |
| 推論供應服務 | 把 grant 移回 `inbound` Provider，停止連出模式。處理中的呼叫依截止時間結算為 `unknown` 或 `not_sent`。 | 呼叫中繼資料與模型收據。 |
| Gateway | 部署前一版。新增的資料表與欄位保留不刪，舊版不讀取。新客戶端偵測到 `404` 後自動退回舊協定。 | 所有資料。 |

## 驗收環境

| 層次 | 執行方式 | 應附證據 |
| --- | --- | --- |
| Go 與資料庫 | `GATEWAY_TEST_DATABASE_URL` 指向隔離 PostgreSQL，執行 `go test -race -count=1 ./...` | session、兩種傳輸、通知、取代、群組派工、呼叫狀態轉移、遷移重跑的結果；列出跳過項。 |
| Python | 在 `plugins/manager` 執行 `python3 -m unittest`，分別在有、無 `websockets` 套件的環境各跑一次 | 兩種傳輸的結果。 |
| 多實例 | 兩個 Gateway 程序共用同一資料庫，送件與 session 分別打到不同實例 | 跨實例通知延遲；關閉 LISTEN 後的退化延遲。 |
| 跨程序 | 依[隔離整合測試](../../../integration/README.md)新增 session、Manager 模式與推論供應案例 | 任務 ID、attempt、群組與 Worker 編號、租約版本、收據對照。 |
| 網路故障 | 以 toxiproxy 或防火牆規則模擬中斷 45 秒與 70 秒、Proxy 拒絕升級、Proxy 60 秒逾時、Gateway 滾動重啟 | 每個情境的租約狀態、傳輸切換、重連時間與重複執行檢查。 |
| 負載 | 單一 Gateway 實例維持 2,000 個閒置 WebSocket session 與 2,000 個長輪詢 session 各 30 分鐘，同時以基準流量送件 | 記憶體、goroutine 數、資料庫連線數、p95 通知延遲；與[容量基準](../../guides/enterprise-capacity-baseline.md)比較。 |
| 試行 | 試行環境 各部署一個 Manager 模式、一個 Worker 模式常駐服務與一個 `outbound` 推論供應服務 | 72 小時內的連線狀態、傳輸切換與重連次數、租約回收紀錄。尚未取得環境的項目標示「待驗」。 |
