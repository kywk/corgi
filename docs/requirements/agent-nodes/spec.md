# Corgi 執行節點與外部 Agent Worker 規格

實作與驗收狀態見[追蹤紀錄](../../tracking/implementation.md)。使用者可在內網部署 Gateway，在本機或 DMZ 啟動節點，讓具備模型連線能力的節點完成任務。外部 Agent 的首版使用情境是使用者在互動工作階段要求處理一件任務。

## 現況

- [Runtime](../../../runtime/README.md) 的 Manager 持有節點身分，負責註冊、心跳、領件與回收，並呼叫同程序的 Worker。內建 Chat Worker 的模型請求目前由 Gateway 轉送。
- [既有 MCP](../../../contracts/mcp.md) 供 Worker 使用領域工具。外部 Agent 向 Corgi 領件需要另一個 MCP 入口。
- [瀏覽器 smoke](../../../ui/scripts/smoke.py) 已直接使用 Python Playwright。Go 測試包含本模組的 github.com/whippet/corgi 匯入路徑；稽核須追蹤實際呼叫的服務、資料與腳本。

## 角色、連線與模型路由

| 部署單位 | 職責與連線 |
| --- | --- |
| 內網 Gateway | 保存 Project 政策、任務、席位、租約、授權與稽核。對現有部署保留 Gateway 呼叫 provider 的路徑。 |
| 本機或 DMZ 節點 | 用各自的 node ID 與 token 主動連 Gateway。各角色可各自啟停；每組憑證同時僅由一個程序使用。沿用各節點自行領件的拓撲。 |
| 內建 Worker | 支援節點直連 provider。部署者在節點將允許的 model ID 綁定端點、供應商模型及本機憑證，任務只能選取獲准的模型。路由須明確配置，連線錯誤不得切換到其他憑證或出口。 |
| 外部 Agent | Agent 載入共用 Skill，透過本機 MCP 轉接器連到 Gateway。Agent 使用自己的模型連線，節點憑證留在轉接器。 |

節點直連模式仍須在發出受管模型請求前查核租約、取消、模型政策與剩餘額度。以可去重的呼叫識別記錄預留、完成或結果未知；網路中斷後可對帳。互動 Agent 自有模型的逐次呼叫與花費可能無法觀測，管理者需明確允許這類節點；要求強制逐次模型配額的任務只交給支援該能力的路徑。工具執行沿用 Project／Workspace 範圍與 grant，結果依 attempt 冪等保存。

## 使用者操作與交付

1. 管理者建立 Project、政策與節點身分。Manager、Worker 各有可獨立照做的快速指南與啟動腳本，涵蓋先決條件、Gateway URL（含子路徑）、TLS 信任、token、能力、模型與結果端點、啟停、重啟及報到檢查。共用執行檔可依角色載入設定。首版使用設定檔和環境變數。
2. 外部使用者依 Codex、Pi、Claude Code 各自的指引載入 Skill 並連接 MCP。共同流程為報到、領一件、依任務授權執行、提交結果後停止；無任務時直接回報。轉接器持有租約並處理續租、取消、斷線與結果重送。逾期結果不得覆寫新 attempt。無法確認外部動作已停止時，不可宣告已回收。
3. 外部 AI Manager 適用於提出拆解與分工建議。租約、授權、席位與回收維持在 Gateway 和確定性 runtime。首版只交付適用性評估；未來允許 Agent 建立子任務前須定義 Project 範圍、額度、去重及稽核。
4. 內建 Pi 等框架專用 Worker 暫停開發。提供可供人與 AI 使用的 adapter 指南，以範例串起 Worker 介面、框架輸入輸出、取消、結果引用、錯誤處理與合約測試。分別說明 Pi、Hermes、dsh 可替換的位置，標示已驗證的範例及尚未驗證的框架。
5. README 提供按角色的使用入口。架構文件說明兩種模型出口、兩個 MCP 方向、憑證與狀態的持有端。更新 runtime、lab-masa 與受影響的版本化契約。

## 驗收條件

| 編號 | 操作與通過條件 |
| --- | --- |
| A1 | 在無 Whippet checkout、服務、帳號與 fixture 的環境，從 Corgi 安裝專案自己的 Playwright 相依並執行 E2E。盤點測試、runner、環境變數及啟動腳本，確認只測 Corgi；保留 Go 單元與資料庫測試，允許文件與使用範例提及來源專案。 |
| A2 | 隔離環境阻擋 Gateway 到 provider，先驗證不可達，再由本機節點報到並完成模型任務。以 provider 請求紀錄、attempt 與可取回的結果證明實際路由。另於 lab-masa 以本電腦啟動節點，從 /corgi 完成同一流程，留存去識別證據。 |
| A3 | Gateway 可連 provider 的既有配置仍能完成任務。兩條受管路徑都測取消、額度不足與重送；直連失敗可診斷，輸出及紀錄不含憑證。 |
| A4 | 使用外部 Worker Skill 與 MCP 領一件並完成；另驗無件、越權、取消、斷線與過期提交。Codex、Pi、Claude Code 分別記錄載入與接單結果；缺少環境者標為待驗。 |
| A5 | 依各角色指南從空白設定啟動、確認節點在線、停止與重啟。兩個角色使用不同憑證，可獨立重啟；從外部無須對節點建立入站連線。 |
| A6 | 依 adapter 指南完成一個最小自訂 Worker，測成功與取消。從 README 可找到使用、架構、部署、框架維護狀態及 Manager 評估。 |
