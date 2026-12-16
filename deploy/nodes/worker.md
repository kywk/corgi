# Worker 快速指南

這份指南啟動一個 `worker / managed / node_direct` 節點。Worker 在本機或 DMZ 獨立領件，由 Gateway 放行及計量，從節點連至核准的模型端點。準備 Gateway、Go 1.26 以上或同版 `corgi-node` 執行檔、Bash、供應商憑證，以及可儲存結果的 Project 後端。節點主動連出。

## 核發身分與設定模型

1. 由平台管理者透過 `POST /v1/admin/workspaces` 建立 Workspace `notes`，再用 `POST /v1/admin/workspaces/notes/projects` 建立 slug 為 `notes-project` 的 Project。以下 Project ID 請替換成建立時回傳的正式 ID。在 Project 的 `limits` 與 `policy` 開放 `notes.summarize` 能力、`assistant` 模型及 `local` 資源池，設定正值併發量與模型請求額度。更新時可用 `PUT /v1/admin/workspaces/notes/projects/prj_019b4a2e-7c12-7000-8000-123456789abc/policy`。[Project 管理契約](../../contracts/http-v1.md#管理登入與設定)
2. 建立 Provider `notes-provider` 並授權給 Workspace `notes`（`PUT /v1/admin/workspaces/notes/provider-grants/notes-provider`），再呼叫 `PUT /v1/admin/providers/notes-provider/models/assistant`，送 `{"enabled":true,"routes":["node_direct"]}`。這個模型的端點、名稱與憑證配置在節點。[Provider 契約](../../contracts/workbench-providers-v1.md)
3. 呼叫 `POST /v1/admin/nodes` 建立新的直連身分，安全保存回傳的 `token`。若同時部署 Manager，使用另一組 node ID 與 token。[節點管理契約](../../contracts/agent-nodes-v1.md#gateway-配置與報到)

```json
{"id":"notes-local-worker","name":"Notes local worker","kind":"worker","mode":"managed","model_route":"node_direct","pool_id":"local","capacity":1,"projects":[{"workspace_id":"notes","project_id":"prj_019b4a2e-7c12-7000-8000-123456789abc"}]}
```

## 啟動與確認報到

在原始碼目錄建置執行檔，並從樣板建立設定。可把執行檔獨立複製到節點主機。

```bash
mkdir -p "$HOME/.local/bin" "$HOME/.config/corgi"
go build -o "$HOME/.local/bin/corgi-node" ./cmd/node
cp deploy/nodes/worker.example.json "$HOME/.config/corgi/worker.json"
```

將 `gateway_url` 改為 Gateway 部署根網址，如 `https://gateway.example.internal/corgi`。保留 `/corgi` 之類的子路徑，執行檔會附上 `/v1/nodes/...`。遠端使用 HTTPS。Gateway 私有 CA 可裝入系統信任根，或在設定檔指定 `gateway_ca_file` 的 PEM 絕對路徑。供應商使用節點的系統 TLS 信任根。

將 `node_id`、`capacity` 設為核發值，並設定支援的 `capabilities`。在 `projects[0].models.assistant` 填完整的 HTTPS Chat Completions `endpoint`、供應商模型 `model` 及 `credential_env`。節點報到前會讀取該環境變數，端點、模型或憑證缺漏時該模型不會列入 `ready_models`。各 Project 的 `result_url` 指向領域後端。後端依 `attempt_id` 冪等寫入並回 `result_ref`，僅供 callback 流程追蹤。發布任務若帶 `output_required`，節點直接提交符合契約的 JSON 內容，不走結果 callback。`token_env` 指定結果與工具 callback 的 Bearer 環境變數。若後端允許未驗證的 callback，可省略 `token_env`。需要工具時再設定 [callback 或 MCP](../../runtime/README.md#獨立節點)。

在 Worker 專用的 Bash 工作階段載入憑證並前景啟動。

```bash
read -rs -p 'Worker node token: ' GATEWAY_NODE_TOKEN
printf '\n'
read -rs -p 'Provider token: ' NOTES_PROVIDER_TOKEN
printf '\n'
read -rs -p 'Result token: ' NOTES_RESULT_TOKEN
printf '\n'
export GATEWAY_NODE_TOKEN NOTES_PROVIDER_TOKEN NOTES_RESULT_TOKEN
CORGI_NODE_BIN="$HOME/.local/bin/corgi-node" \
  ./deploy/nodes/start-worker.sh "$HOME/.config/corgi/worker.json"
```

日誌出現 `node registered` 後，以平台管理憑證查詢部署根網址下的 `GET /v1/admin/nodes`。確認 `notes-local-worker` 的 `kind` 是 `worker`、`model_route` 是 `node_direct`、狀態是 `online` 或 `busy`，且 `last_heartbeat_at` 持續更新。`ready_models` 需含 `{"workspace_id":"notes","project_id":"prj_019b4a2e-7c12-7000-8000-123456789abc","model_ids":["assistant"]}`。依[上游發布指南](../../docs/guides/agent-publication.md)設定相同能力、路由與模型，確認 Workspace 的 Provider 授權、Project 分配及雙人覆核發布。先[核准並啟用配給](../../docs/guides/consumer-registration.md)，再由[消費端](../../docs/guides/consumer-integration.md)使用發布名片與 Bearer 送出合成任務，核對 A2A 終態與契約要求的 Artifact。管理端用 `attempt_id` 和 `request_id` 對照模型呼叫及稽核。

## 停止與重啟

前景按 `Ctrl+C`，或對該程序送 `SIGTERM`。程序停止領件，取消進行中的模型呼叫，並先處理未確認的收據再回報回收。完成會記錄 `node stopped`。確認程序退出後，以同一設定與 Worker token 重跑啟動指令。若程序遭中止，重啟會處理舊租約，Gateway 將尚未結算的放行計為 `unknown`。若另一角色同時在跑，可查該角色的 `last_heartbeat_at` 確認仍在更新。

若任務留在佇列，先核對 `ready_models`、Project 模型政策和資源池。直連故障可用日誌中的 `node_id`、`attempt_id`、`request_id` 及 `code` 對照稽核。原模型請求結果未知時，節點會以原識別碼對帳。
