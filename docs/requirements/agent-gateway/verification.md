# Agent Gateway 整合驗收紀錄

2026-12-13，程式基準 `ef91e15`，Go 1.27.5、A2A Go v2.9.0、MCP Go v1.9.1、PostgreSQL 16、Flyway V18。使用合成身分、測試憑證與隔離資料庫。下表列出本次驗證邊界，完整放行條件見[驗收矩陣](acceptance.md)。

## 最終整合結果

全部批次合入功能分支後，對儲存庫內 Go 套件執行全量測試，排除 Git 忽略的私人部署目錄。啟用 PostgreSQL、節點與 Worker MCP 子行程、跨語言替換和瀏覽器案例。25 個有測試的套件成功，464 項頂層測試通過，零失敗。另有 4 項頂層略過。

- `TestManagerHost` 與 `TestHostProcess` 是子行程輔助入口，單獨執行會略過。
- `TestRealHostThreeTasks` 與 `TestRealHostManagerCrossGroup` 需實際呼叫 Claude Code 模型。本次未啟用 `CORGI_REAL_HOST`，未驗證外部模型。

## 替換驗證

[固定用戶端](../../../integration/agent-gateway/interop/README.md)分別使用 Go、Python、TypeScript。每種語言以 Web 服務身分執行一次 A2A HTTP+JSON，再以另一個消費端的服務與使用者委派身分各執行一次 JSON-RPC 與一次 MCP。每輪共 15 筆業務呼叫，另檢查跨主體讀取遭拒及未知工具錯誤。

| 入口或成員 | 執行結果 | 對照項目 |
| --- | --- | --- |
| 獨立 Python 參考服務 | 15 筆通過 | 只換 URL 與權杖，沿用用戶端與業務輸入。參考端採固定合成身分。 |
| Corgi 第 1 版，受管 Worker | 15 筆成功 | 透過節點領件、提交 JSON 成果，核對實際執行者。 |
| Corgi 第 2 版，Go 遠端 Agent | 15 筆成功 | 遠端回傳 Message，沿用下游網址、工具名、權杖及程式。 |
| Corgi 第 3 版，Python 遠端 Agent | 15 筆成功 | 遠端回傳已完成 Task。後續改用不相容輸出契約遭預檢拒絕，第三版仍有效。 |

## 分批證據與缺口

| 批次與案例 | 已驗證 | 尚待環境或延伸驗證 |
| --- | --- | --- |
| B0，AT-01、02 | [契約清冊](inventory.md)、文件連結、JSON 範例與 Mermaid 語法。消費端不再依賴私有任務路徑或自填使用者標頭。 | 專案外的既有呼叫端須依[接入指南](../../guides/consumer-integration.md)各自切換。 |
| B1，AT-03～07 | 獨立與內嵌入口、Flyway 空庫建置與版本拒絕、API Key 與簽章權杖、名片同步和發布預檢。V1～9 未修改。 | 真實企業 IdP、JWKS 輪替及上游長時間漂移。 |
| B2，AT-08～13 | PostgreSQL 任務、重送、事件、改派、遮罩與成果留存。物件儲存測試使用 TLS 測試端點。 | 真實 S3 多實例故障、保留期限與清除演練。 |
| B3，AT-14～18、27 | A2A、推播、MCP 工具與 Tasks、管理授權及遠端派送。TestWorkbench 驗證跨綁定相同訊息只建立一筆任務，另含跨 Project 與金鑰拒絕。 | 經企業反向代理的長連線、每種角色與狀態下的完整拒絕矩陣、遠端失聯後的實際對帳。 |
| B4，AT-19～21 | Connector 測試連線、遠端計價、雙實例限流、OTLP 故障與復原。Prometheus 3.5.0 的 promtool 規則測試通過。 | 實體防火牆隔離、正式告警與外部 Collector。 |
| B5，AT-22、23、28 | 管理介面建置與 88 項前端測試。Chromium 和 WebKit 以模擬管理 API 驗證登錄、覆核、授權、分配與草稿。1440、390 像素畫面同列高度分別為 38、44 像素。客服宿主驗證服務與委派身分。 | 真實 Whippet 前後端及雙引擎下完整的發布、撤權、混合群組追查與對帳。 |
| B6，AT-24～26、29 | 三種語言、兩種服務入口及三種上游成員的結果見上表。Worker 原始碼封包解開後可用本機 Go 1.27.5 離線建置。 | 外部供應商與正式部署。選配的 TypeScript 上游未執行。 |

## 重現方式

從根目錄依[整合測試](../../../integration/README.md)準備專用 PostgreSQL、測試瀏覽器與前端建置，依[分批入口](../../../integration/agent-gateway/README.md)選取案例。使用本機 Go 1.26 以上執行離線封包建置，僅有支援自動下載工具鏈的舊版 Go 不足以離線建置。

- 服務與範例使用 `go test -count=1 -v -timeout 20m ./...`。設定 `CORGI_TEST_INTEROP=1` 才會啟動跨語言替換案例。節點與 MCP 子行程由 `./integration/run.sh all` 建置，或指定 `CORGI_INTEGRATION_NODE` 與 `CORGI_INTEGRATION_WORKER_MCP`。
- 前端使用 `npm --prefix ui run build`、`npm --prefix ui test -w @agent-gateway/admin`，接著執行 `ui/.venv/bin/python ui/scripts/agent_gateway.py`。兩個瀏覽器需安裝在同一個 Playwright 可查詢的目錄。
- 遙測使用 `promtool test rules integration/monitoring/alerts.test.yml`，完整環境步驟見[監控驗收](../../../integration/monitoring/README.md)。
