# 首版草稿隔離試跑

此範例使用 測試 Workspace 下的 Project、專用 Worker 和已定價的受管模型，執行純文字 Harness 或 Skill 的第一份草稿。 [HTTP 契約](../../contracts/rudy-sandbox-v1.md) · [驗收入口](../../integration/README.md#rudy-03-首版草稿試跑)

1. 準備具名管理帳號、啟用的 `qa` Workspace、其下的測試 Project，以及價格已生效的 `sample-provider`／`assist` 模型。模型使用 Gateway 路由。設定同幣別的 Project `hard` 成本預算和足夠的模型請求及並行額度。 [模型成本與預算](../../contracts/http-v1.md#模型成本預算與對帳)
2. 建立容量 `1` 的 `sandbox-a`，設定 `kind: worker`、`mode: managed` 與 `model_route: gateway`，只指派該測試 Project。使用專用部署帳號與資源池，部署環境只允許 Worker 連向 Gateway。確認外連隔離後，將 [核准範例](admin-config.json) 合併至服務此範圍的 `GATEWAY_ADMIN_CONFIG`。填入部署的 Workspace 與 Project ID，再讓各 Gateway 實例載入設定。
3. 以 `go build -o rudy-sandbox-worker ./cmd/rudy-sandbox-worker` 建置執行檔。由部署的密鑰管理機制供應 `CORGI_SANDBOX_NODE_TOKEN`，再於隔離環境執行 `./rudy-sandbox-worker -gateway https://gateway.example.invalid -node sandbox-a`。Worker 使用 Gateway 作為唯一 HTTP 目的地，替身回覆在程序記憶體內產生。
4. 在工作台的 Project 自有資源建立純文字 Harness 或 Skill，填寫任務說明並宣告 `records.read` 為必需工具。開啟「隔離試跑」，選 `sandbox-a` 和 `sample-provider`／`assist`，使用 [case.json](case.json) 的合成輸入、替身與斷言。使用已登入會話的 API 客戶端也可把這份 JSON 送至 `POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agent-resources/{resource_id}/sandbox/runs`。
5. 核對付款 Project、預估用量及預留費用，按「確認費用並開始試跑」。從試跑紀錄查看指定與實際 Worker、草稿摘要、斷言、費用與回收。停掉 A 並等心跳過期後重做預檢，應顯示 A 離線且案例尚未驗證。重新啟動 A 後可由同一使用者建立新的預檢。

測試程式會提供可重現的合成模型回覆。部署至其他定價模型時，依測試目的和模型行為調整案例斷言。

Project 的試跑，可從試跑明細開啟 Rudy。接手者依自己的資源權限核對原試跑及回收狀態。 [診斷交接範例](../rudy-history/README.md)

要將試跑納入發布門檻，請在隔離試跑儲存必要案例，再透過「必要案例與版本比較」驗證各版及選擇重驗。 [依證據發布範例](../rudy-apply/README.md#比較模型與資源)

## 由 Gateway 選擇試跑目標

1. 在「試跑 Worker」和「測試模型」各選「自動選擇」，也可保留其中一個指定目標。直接呼叫 API 時使用 [auto-case.json](auto-case.json) 送出預檢，僅自動選擇其中一項時補上手動指定的 `worker_id` 或 `provider_id`／`model_id` 配對。每次新預檢產生自己的 `idempotency_key`，重送時沿用同一鍵。
2. 預檢後核對 `target_worker_id`、`target_provider_id`、`target_model_id`、`model` 及 `budget.currency`，再確認費用。`auto_worker` 與 `auto_model` 標示由 Gateway 選擇的欄位。開啟原試跑紀錄可核對 `actual_worker_id`、斷言、用量及回收。目標離線或資格改變時，原紀錄會回報阻擋原因，可用新預檢重新選擇。 [選路契約](../../contracts/rudy-sandbox-v1.md#指定與自動選路)

## 使用已接入的推論 Provider

從已同步或已由 outbound session 回報的清冊選定 Provider／模型配對，將 Provider 授權給 `qa` Workspace，再把模型 ID 加入 Project 模型政策並設定該配對的費率。inbound MCP Manager 使用同步時確認的清冊 revision，outbound MCP Manager 由已連線的推論供應服務接受推論。核對 Sandbox 的模型選項出現所選配對，即可沿用原合成案例與費用確認流程。 [Provider 與模型別名](../../contracts/workbench-providers-v1.md) · [Sandbox 模型上游](../../contracts/rudy-sandbox-v1.md#模型上游)

## 在核准測試站建立工單

1. 部署實作工單轉接協定的隔離測試站。將 [測試站核准範例](test-site-admin-config.json) 合併到 `GATEWAY_ADMIN_CONFIG`，填入精確 Project、Workspace 與 HTTPS 端點。只在 Gateway 以部署的密鑰管理機制供應專用 `CORGI_SANDBOX_SITE_TICKET_TEST`。讓服務該範圍的 Gateway 實例載入配置，並升級專用 Worker。站點須支援依工作識別避免重複建單與查詢，開放清理時也須驗證工單確實屬於原工作。 [轉接協定](../../contracts/rudy-sandbox-v1.md#測試站轉接服務)
2. 新增純文字草稿，宣告必需工具 `tickets.create`，請模型呼叫 `create_test_ticket`，傳入空物件。選擇「工具環境」中的已核准站點，再逐案勾選「允許此案例建立測試工單」。可用 [ticket-case.json](ticket-case.json) 作為預檢本文，其中 `idempotency_key` 由呼叫端按新試跑產生，重送原預檢沿用同一鍵。案例名稱會加上 `[Sandbox] ` 後用作工單標題。
3. 在預檢核對目的地、工單標題、Project 及費用，再確認建立工單並開始試跑。API 使用 `POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agent-resources/{resource_id}/sandbox/runs/{run_id}/start` 與 `{"confirm_external_write":true}`。保留試跑網址或 `run_id`，重新整理或重送可回原工作。
4. 結果待確認時用「查詢原工單」對帳。核對 `work_id`、站點回報的 `ticket_id` 及 `external_result` 斷言。站點允許清理時勾選該工單的確認，再送出「清理測試工單」。清理失敗時在同筆紀錄重試，確認工單編號仍可查詢。 [整合驗收](../../integration/README.md#rudy-外部測試站與工單)

在允許測試 fixture 複製 Flyway 資料庫的隔離環境，執行 `go test -count=1 ./internal/gateway -run '^TestPostgresRudySandbox(Routing|Timeout|TestSite)?$'`。
