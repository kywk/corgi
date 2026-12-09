---
name: corgi-manager-mode
description: 設定並啟動 Corgi Manager 模式（工頭）：一個常駐服務依群組、模型與數量替每個空名額領件並啟動宿主。要讓一台機器同時處理多件 Corgi 任務、或依模型分群時使用。不是推論供應服務（那是 corgi-manager）。
---

# Manager 模式（工頭）

Manager 模式讓一個節點宣告多個 Worker 群組（模型與數量），由常駐服務 `worker-mcp serve` 持有**一個**節點 session，替每個空名額各自領件（帶 `worker_pool`、`worker_slot`），領到後才啟動該群組的宿主，處理完回收名額。宿主不持有任何憑證，仍使用 `corgi-worker` Skill 處理單件任務（單一名額的 Worker 模式也由 `corgi-worker` 負責）。

這**不是**推論供應服務。推論供應服務（`corgi-manager`，`manager.py`）把模型清冊提供給 Gateway 轉送推論；兩者的憑證、設定與路徑（`/v1/nodes/…` 對 `/v1/model-providers/…`）互不相通。

## 設定流程

依序詢問，未回答的欄位保持待定，不自行猜測：

1. 收集 Gateway 網址、節點 ID（管理者已用 `kind: "manager"`、`model_route: "external"` 核發）、節點容量（1–64）、能力、`state_dir` 和結果回呼端點。依節點授權，在 `projects` 填入一筆含 `workspace_id` 與 `project_id` 的設定。節點 token 只由部署者放進環境變數 `GATEWAY_NODE_TOKEN`。
2. 群組（最多 16 個）：每組的 `pool_id`、模型識別碼 `model`、數量 `capacity`、宿主類型。**各群組數量加總不得超過節點容量。** 公司 Agent 若設定 `external_models`，只會派給宣告相符模型的群組；群組未宣告 `model` 代表不限模型。
3. 宿主指令：每組一個 argv 陣列（不經 shell），例如 `claude -p --model sonnet …`、`codex exec …`。任務內容不會改變指令。另設 `working_dir`（每個名額實際使用 `working_dir/<pool_id>-<slot>`，彼此獨立）、`env_allowlist`（只傳入列出的變數，不得含節點或回呼憑證）、`max_runtime_seconds`、`stop_grace_seconds`。
4. 回述整份設定，取得使用者明確同意後才寫檔：從 `manager-mode.serve.example.json` 複製後填入。

## 安裝常駐服務前必須取得同意

向使用者說明並確認後才載入 launchd／systemd（範本見 `plugins/worker/templates/`）：

- 運作：服務開機後持續連 Gateway（WebSocket，被擋時改長輪詢）。空閒時只有心跳；有任務才為該名額啟動一個宿主，結束即回收。同時最多執行「各群組數量加總」件，其餘在 Gateway 排隊。
- 資源：空閒是一個小型 Go 程序。同時執行時資源 ≈ 名額數 × 單一宿主與模型的用量；請依機器能力設定數量與 `max_runtime_seconds`。
- 權限：服務以安裝者身分執行並持有節點 token；宿主只繼承 `env_allowlist`。宿主的本機權限由宿主自己的設定決定，請限制其工具與目錄。attach socket 為 `state_dir/attach/<attempt>.sock`（權限 0600、目錄 0700）。
- 停止與重啟：停止時進行中的任務被取消回收。重啟或服務被強制結束後，會先終止舊宿主的程序群組、對帳舊租約（不重跑舊工作），全部完成才重新領件。

## 驗證

1. `GATEWAY_NODE_TOKEN=… worker-mcp serve -config /絕對路徑/node.json`；管理台節點應顯示 `connected`，群組與數量與設定一致。
2. 送出一件不限模型的任務：管理台該 attempt 應顯示 `worker_pool`、`worker_slot`、`worker_model`，宿主工作目錄為 `working_dir/<pool_id>-<slot>`。
3. 送出超過總名額的任務：超出的在 Gateway 排隊，有名額空出後被領走；只接受某模型的任務只出現在宣告該模型的群組。
4. 記錄通過、失敗或尚待驗證項目。不要把 token、Authorization 標頭或推論正文貼進回報。

## 常見狀況

| 現象 | 處理 |
| --- | --- |
| 啟動回 `invalid_configuration` | 群組數量加總超過節點容量、`pool_id` 重複、或宿主指令為空；Worker 模式只能一組一名額。 |
| 領件回 `capacity_exhausted` | Gateway 仍計有該名額或群組的 attempt；服務會等下一則通知後再領，不需處理。 |
| `session_superseded` | 另一個程序以同一節點身分連線，本服務停止；確認同一節點只部署一個常駐服務。 |
