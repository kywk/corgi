# 首版草稿隔離試跑

此範例使用 Project 的測試 Workspace、專用 Worker 和已定價的受管模型，執行純文字 Harness 或 Skill 的第一份草稿。 [HTTP 契約](../../contracts/rudy-sandbox-v1.md) · [驗收入口](../../integration/README.md#rudy-03-首版草稿試跑)

1. 準備具名管理帳號、測試 Project、啟用的 `qa` Workspace 及價格已生效的 `assist` 模型。模型使用 Gateway 路由。設定同幣別的 Project `hard` 成本預算和足夠的模型請求及並行額度。 [模型成本與預算](../../contracts/http-v1.md#模型成本預算與對帳)
2. 建立容量 `1` 的 `sandbox-a`，設定 `kind: worker`、`mode: managed` 與 `model_route: gateway`，只指派該測試 Project。使用專用部署帳號與資源池，部署環境只允許 Worker 連向 Gateway。確認外連隔離後，將 [核准範例](admin-config.json) 合併至服務此範圍的 `GATEWAY_ADMIN_CONFIG`。以部署的測試 Project ID 取代 `sample-project`，再讓各 Gateway 實例載入設定。
3. 以 `go build -o rudy-sandbox-worker ./cmd/rudy-sandbox-worker` 建置執行檔。由部署的密鑰管理機制供應 `CORGI_SANDBOX_NODE_TOKEN`，再於隔離環境執行 `./rudy-sandbox-worker -gateway https://gateway.example.invalid -node sandbox-a`。Worker 使用 Gateway 作為唯一 HTTP 目的地，案例工具回覆在程序記憶體內產生。
4. 在工作台的 Project 自有資源建立純文字 Harness 或 Skill，填寫任務說明並宣告 `records.read` 為必需工具。開啟「隔離試跑」，選 `qa`、`sandbox-a` 和 `assist`，使用 [case.json](case.json) 的合成輸入、替身與斷言。使用已登入會話的 API 客戶端也可把這份 JSON 送至 `POST /v1/admin/projects/{project_id}/agent-resources/{resource_id}/sandbox/runs`。
5. 核對付款 Project、預估用量及預留費用，按「確認費用並開始試跑」。從試跑紀錄查看指定與實際 Worker、草稿摘要、斷言、費用與回收。停掉 A 並等心跳過期後重做預檢，應顯示 A 離線且案例尚未驗證。重新啟動 A 後可由同一使用者建立新的預檢。

測試程式會提供可重現的合成模型回覆。部署至其他定價模型時，依測試目的和模型行為調整案例斷言。

已對應到工作台 Workspace 的試跑，可從明細選「用 Rudy 交接試跑」。接手者依自己的資源權限核對原試跑及回收狀態。 [診斷交接範例](../rudy-history/README.md)
