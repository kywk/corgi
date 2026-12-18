# 外部 Worker MCP 快速指南

以 Codex、Pi 或 Claude Code 的模型讀取並完成一件 Corgi 任務。每個工作階段由客戶端啟動一個本機 `worker-mcp`，由轉接器主動連 Gateway。準備 Go 1.26 以上、macOS 或 Linux、支援 `external` 節點路由的 Gateway，以及能依 attempt 冪等存放結果的領域端點。參見 [Worker MCP v1](../../contracts/worker-mcp-v1.md) 與 [節點設定 v1](../../contracts/agent-nodes-v1.md#節點設定-v1)。

常駐部署請從[常駐模式](#常駐模式serveattach預設)開始。下列接線步驟供互動式單件模式使用。

## 部署轉接器

1. 在 Gateway 建立 Workspace、Project、能力與資源池政策，核發獨立 `worker/self_managed/external` 節點身分。以下範例假設 `notes` Workspace 的 `notes-project` 開放 `notes.summarize`、`notes.read` 與 `default` 資源池。核發與本機設定的 project_id 都要填入建立時回傳的正式 ID。

   ```json
   {"id":"notes-agent","name":"Notes agent","kind":"worker","mode":"self_managed","model_route":"external","pool_id":"default","capacity":1,"projects":[{"workspace_id":"notes","project_id":"prj_00000000-0000-4000-8000-000000000001"}]}
   ```

   使用 `POST /v1/admin/nodes` 建立身分。先確認 MCP Manager Provider 在線、已授權給 Workspace，且 Worker 群組宣告對應的 Provider 與模型。依[上游指南](agent-publication.md)分配並發布 external 路由的受管 Agent。參見 [Gateway 配置與報到](../../contracts/agent-nodes-v1.md#gateway-配置與報到)。

2. 從 repo 根目錄用 `go build -o /absolute/path/to/worker-mcp ./cmd/worker-mcp` 建置。複製 [node.json](../../examples/worker-mcp/node.json)，填入核發的 node ID、Project、能力、Gateway 根 URL 及領域端點。Gateway 若部署在 `/corgi`，URL 保留該路徑。私有 CA 部署可加 `gateway_ca_file` 指向 PEM。領域端點使用系統 TLS 信任根。HTTP 僅供 loopback fixture 使用。
3. 為同一節點及 Gateway 建立專用 `state_dir`，例如用 `mkdir -m 700 /absolute/path/to/worker-state`。把 `GATEWAY_NODE_TOKEN` 與 `token_env` 指定的憑證存放於部署者控制、權限為 `0600` 的 `node.env`，使用 shell 環境變數指定格式。接線範例透過 [launch.sh](../../examples/worker-mcp/launch.sh) 將這些變數載入 MCP 子程序，客戶端設定只放檔案路徑。限制 Agent 的本機工具及檔案權限，讓 Skill 透過 MCP 執行工作。

   ```sh
   GATEWAY_NODE_TOKEN='填入核發的節點 token'
   NOTES_CALLBACK_TOKEN='填入領域 callback token'
   ```

4. 工具 callback 接收 `grant` 與 `arguments`，驗證呼叫方並消費 grant 後才執行。以同步成功回應的 JSON 作為工具結果。結果 callback 接收原 `project_id`、`workspace_id`、`user_id`、`task_id`、`attempt_id` 與 `output`。相同 attempt 與內容回原 `result_ref`，內容不同回 HTTP 409。參照僅供 callback 流程使用。收到 `output_required` 或要求 Gateway 驗證時，依租約直接提交候選成果。參見 [Callback 格式](../../runtime/README.md#獨立節點)。

   若工具已由領域 MCP 提供，將該工具移出 `tool_urls`，改用 Project 的 `mcp` 綁定。先覆核並登錄工具定義摘要，填入相同的 `binding_sha256`。將 Workspace API Key 和領域 MCP token 各自注入指定的環境變數。`function_name` 採 runtime 的格式，以下用 `read_note` 對映到領域 server 的 `notes.read`。參見 [受管工具 MCP 契約](../../contracts/mcp.md#部署設定)。

   ```json
   {
     "endpoint": "https://notes.example.internal/mcp",
     "project_key_env": "NOTES_GATEWAY_API_KEY",
     "token_env": "NOTES_MCP_TOKEN",
     "tools": {"notes.read": {"name": "notes.read", "function_name": "read_note", "binding_sha256": "<核准的 64 位小寫十六進位摘要>"}}
   }
   ```

## 安裝 Skill 與接線

從 repo 根目錄複製下表中的 [corgi-worker Skill 目錄](../../plugins/worker/skills/corgi-worker/) 到客戶端查找路徑。合併對應 MCP 範例，將每個 `/absolute/path` 換成上述部署路徑，沿用客戶端自己的 provider 和模型設定。一次啟動一個使用同一節點憑證與狀態目錄的客戶端。

| 客戶端 | Skill 安裝 | MCP 設定與啟動 |
| --- | --- | --- |
| Codex | `.agents/skills/corgi-worker/SKILL.md`，可用 `$corgi-worker` 呼叫 | 合併 [codex.toml](../../examples/worker-mcp/codex.toml) 到 `~/.codex/config.toml`。啟動 `codex`，用 `/mcp` 確認 `corgi-worker` 工具。 [MCP 文件](https://developers.openai.com/codex/mcp/) · [Skills 文件](https://developers.openai.com/codex/skills/) |
| Pi | `.pi/skills/corgi-worker/SKILL.md`，或啟動時 `pi --skill /absolute/path/to/corgi/plugins/worker/skills/corgi-worker` | 使用具備 `pi mcp` 的版本。將 [pi.mcp.json](../../examples/worker-mcp/pi.mcp.json) 合併到可信任工作區的 `.pi/mcp.json`。以 `pi mcp list` 檢查連線，啟動 Pi 後用 `/skill:corgi-worker` 呼叫。 [MCP 文件](https://docs.pi.dev/latest/mcp) · [Skills 文件](https://docs.pi.dev/latest/skills) |
| Claude Code | `.claude/skills/corgi-worker/SKILL.md`，可用 `/corgi-worker` 呼叫 | 將 [claude.mcp.json](../../examples/worker-mcp/claude.mcp.json) 合併到 `.mcp.json`。啟動 `claude`，核准可信任工作區的伺服器後，以 `/mcp` 檢查。 [MCP 文件](https://code.claude.com/docs/en/mcp) · [Skills 文件](https://code.claude.com/docs/en/skills) |

在新工作階段要求「用 corgi-worker 處理一件 Corgi 任務」。觀察 `check_in` 回 `ready`，然後 `claim` 回 `empty` 或 `assigned`。有件時核對 `attempt_id` 和終態，由[送件後端](consumer-integration.md)以原主體讀取 A2A 任務，核對發布契約要求的 Artifact 與領域端寫入紀錄。下一件開新工作階段。

## 常駐模式（serve／attach，預設）

由 `worker-mcp serve -config node.json` 常駐持有節點 session，空閒名額領到件才啟動宿主；宿主的 stdio MCP 設定改為 `worker-mcp attach`（Claude Code 外掛已預設如此），不持有任何憑證。設定範例見 [node.serve.example.json](../../plugins/worker/skills/corgi-worker/assets/node.serve.example.json)，launchd／systemd 範本在 `plugins/worker/templates/`。安裝前須向使用者說明運作方式、資源占用、權限與停止方式並取得同意（見 Skill）。

| 項目 | 行為 |
| --- | --- |
| 群組與名額 | `worker_pools` 每組有 `pool_id`、`capacity` 與 `host`。程式以「群組 × 名額」為單位，每個名額有自己的 journal（`state_dir/slots/<pool>-<slot>/`）與工作目錄（`working_dir/<pool>-<slot>`）。Worker 模式只接受一組一個名額；Manager 模式（`kind: manager`）在同一結構上宣告多組多名額，設定見 `corgi-manager-mode` Skill。 |
| 宿主指令 | `command` 為 argv 陣列，不經 shell。子程序在獨立程序群組，只繼承 `env_allowlist` 與 `CORGI_WORKER_ATTACH`；allowlist 不得列入節點 token 或任何 callback 憑證名稱。 |
| attach socket | `state_dir/attach/<attempt_id>.sock`，`0600`，一個 socket 只服務一個 attempt，子程序結束後刪除。路徑超過 unix socket 上限時改用 attempt 的雜湊。 |
| journal | 每件 attempt 結束後從 `session.json` 移到 `slots/<pool>-<slot>/attempts/<attempt_id>.json`（保留最近 100 件）；結果未明的工具呼叫另存 `<attempt_id>.tool_outcome_unknown.json`。 |
| 取消 | `status` 回 `cancelling`，等 `stop_grace_seconds`，仍未結束則對整個程序群組送 SIGTERM，再 SIGKILL；確認群組已消失才以 `cancelled`、`reclaimed: true` 回覆。 |
| 逾時 | 超過 `max_runtime_seconds` 同取消流程，但提交 `failed`（宿主送的 `finish(cancelled)` 也會被記為 `failed`）。 |
| 宿主未 finish 就結束 | 確認群組已消失後提交 `failed`；有結果未明的工具呼叫時保留收據，不再重做。 |
| 重啟 | 依 `child.json` 找出舊程序群組並終止，再用 journal 對帳舊租約，不重做舊工作；無法確認群組已停止時席位保持占用並重試。啟動時刪除所有舊 socket。 |
| session_superseded | 另一個程序接手節點時，停止領件、終止宿主並結束程序（stderr 輸出 `session_superseded`，結束碼 1）。單件 stdio 模式同樣結束程序。 |

`/claim` 的群組參數依模式而定：Worker 模式不傳 `worker_pool`／`worker_slot`（使用節點預設群組）；Manager 模式替每個空名額帶入成對的 `worker_pool`、`worker_slot`。

## 取消、斷線與重啟

- `cancelling` 或 `stale_lease` 時停止任務，確認 Agent 已停止後才送 `finish(cancelled)`。轉接器會取消本機 HTTP 請求，領域後端須負責停止遠端程序並確認清理完成。
- `gateway_unavailable` 或 `result_store_unavailable` 時暫停工作，恢復後重送原請求。遇到 `tool_outcome_unknown`，保留原呼叫收據，避免再次執行該動作。
- 結束客戶端會停止轉接器與續租。重啟沿用原設定及 `state_dir`。若前一工作階段可能仍有動作，`check_in` 會回 `reclaim_pending`。保留狀態目錄，請部署者核對 Gateway 與領域端的 task、attempt 和工具紀錄，確認前一 Agent 及領域程序均已停止後，才可以原節點身分及原 lease version 依 HTTP 契約完成取消回收。 [節點與租約](../../contracts/http-v1.md#節點與租約)
- 若初次無法啟動，`invalid_configuration` 請核對路徑、TLS、型態與憑證來源，`state_unavailable` 請核對目錄權限、節點設定及另一個尚未退出的程序。報到回 `invalid_state` 請核對 Gateway 是否支援外部路由及核發的節點身分。

## A4 驗證

執行 `go test ./cmd/worker-mcp`，以模擬 Gateway、結果端點及領域工具檢查 stdio 工具與租約流程。有實機憑證時，分別記錄客戶端版本、Skill 載入、MCP 工具探索、領取與提交結果，以及以下重跑結果。證據使用 task ID、attempt ID 與結果碼。

| 案例 | 查核 |
| --- | --- |
| 成功與重送 | 同一 `call_id` 與正規化參數只執行一次，重送相同完成請求維持同一筆結果。 |
| 無件與越權 | 無合格任務、只排有受管模型任務或其他 Workspace 時回 `empty`。跨範圍參數與未授權工具回契約錯誤。 |
| 取消與過期 | `status` 回 `cancelling`；晚到的成功提交回 `stale_lease`；確認清理後才回收。 |
| 斷線及恢復 | 重送原 claim、工具及 finish；確認 Gateway 仍只建立一個 attempt；領域動作結果不明時席位維持占用。 |
