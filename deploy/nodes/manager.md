# Manager 快速指南

這份指南啟動一個 `manager / managed / gateway` 節點。Manager 自行領件並在同一程序執行內建 Chat Worker，模型請求由 Gateway 發送。準備 Gateway、Go 1.26 以上或同版 `corgi-node` 執行檔、Bash，以及可儲存結果的 Project 後端。節點主動連出，可從本機或 DMZ 執行。

## Gateway 無法連到模型時

在可連 provider 的本機或 DMZ 部署 Manager。依 [Worker 直連配置](worker.md) 建立只允許 `node_direct` 的 Project 模型；核發節點及本機設定皆使用 `kind: "manager"`、`model_route: "node_direct"`。可從 [直連樣板](worker.example.json) 複製為 manager.json，改用自己的 Manager ID、能力及 Project，並注入其專屬節點 token 與 provider 憑證。以 `start-manager.sh manager.json` 啟動。兩個角色同時部署時各用自己的設定檔、ID 與憑證。後續章節示範由 Gateway 呼叫模型的配置。

## 核發身分與設定模型

1. 由平台管理者透過 `POST /v1/admin/workspaces` 建立 Workspace `notes`，再用 `POST /v1/admin/workspaces/notes/projects` 建立 slug 為 `notes-project` 的 Project。以下 Project ID 請替換成建立時回傳的正式 ID。在 Project 的 `limits` 與 `policy` 開放 `notes.summarize` 能力、`assistant-gateway` 模型及 `local` 資源池，設定正值併發量與模型請求額度。更新時可用 `PUT /v1/admin/workspaces/notes/projects/prj_019b4a2e-7c12-7000-8000-123456789abc/policy`。[Project 管理契約](../../contracts/http-v1.md#管理登入與設定)
2. 建立 Provider `notes-provider`（OpenAI 相容端點與憑證設定見 [Provider 契約](../../contracts/workbench-providers-v1.md)），同步模型清冊，將模型 `assistant-gateway` 設為 `enabled: true`、`routes: ["gateway"]`，並授權給 Workspace `notes`（`PUT /v1/admin/workspaces/notes/provider-grants/notes-provider`）。確認 Gateway 可連至該端點。
3. 呼叫 `POST /v1/admin/nodes`，安全保存回傳的 `token`。若同時部署獨立 Worker，使用另一組 node ID 與 token。[管理 API](../../contracts/http-v1.md#管理登入與設定)

```json
{"id":"notes-manager","name":"Notes manager","kind":"manager","mode":"managed","model_route":"gateway","pool_id":"local","capacity":1,"projects":[{"workspace_id":"notes","project_id":"prj_019b4a2e-7c12-7000-8000-123456789abc"}]}
```

## 啟動與確認報到

在原始碼目錄建置執行檔，並從樣板建立設定。可把執行檔獨立複製到節點主機。

```bash
mkdir -p "$HOME/.local/bin" "$HOME/.config/corgi"
go build -o "$HOME/.local/bin/corgi-node" ./cmd/node
cp deploy/nodes/manager.example.json "$HOME/.config/corgi/manager.json"
```

將 `gateway_url` 改為 Gateway 部署根網址，如 `https://gateway.example.internal/corgi`。保留 `/corgi` 之類的子路徑，執行檔會附上 `/v1/nodes/...`。遠端使用 HTTPS。私有 CA 可將 PEM 裝入系統信任根，或在設定檔指定 `gateway_ca_file` 的絕對路徑。

將 `node_id`、`capacity` 設為核發值。`capabilities` 設為節點實際支援的能力，`ready_model_ids` 填可使用的 Gateway 模型。各 Project 的 `result_url` 指向領域後端。後端依 `attempt_id` 冪等寫入並回 `result_ref`，僅供 callback 流程追蹤。發布任務若帶 `output_required`，節點直接提交符合契約的 JSON 內容，不走結果 callback。`token_env` 指定結果與工具 callback 的 Bearer 環境變數。若後端允許未驗證的 callback，可省略 `token_env`。需要工具時再設定 [callback 或 MCP](../../runtime/README.md#獨立節點)。

在 Manager 專用的 Bash 工作階段載入憑證並前景啟動。

```bash
read -rs -p 'Manager node token: ' GATEWAY_NODE_TOKEN
printf '\n'
read -rs -p 'Result token: ' NOTES_RESULT_TOKEN
printf '\n'
export GATEWAY_NODE_TOKEN NOTES_RESULT_TOKEN
CORGI_NODE_BIN="$HOME/.local/bin/corgi-node" \
  ./deploy/nodes/start-manager.sh "$HOME/.config/corgi/manager.json"
```

日誌出現 `node registered` 後，以平台管理憑證查詢部署根網址下的 `GET /v1/admin/nodes`。確認 `notes-manager` 的 `kind` 是 `manager`、`model_route` 是 `gateway`、狀態是 `online` 或 `busy`，且 `last_heartbeat_at` 持續更新。依[上游發布指南](../../docs/guides/agent-publication.md)設定相同能力、路由與模型，確認 Workspace 的 Provider 授權、Project 分配及雙人覆核發布。先[核准並啟用配給](../../docs/guides/consumer-registration.md)，再由[消費端](../../docs/guides/consumer-integration.md)使用發布名片與 Bearer 送出合成任務，核對 A2A 終態與契約要求的 Artifact。管理端用 `attempt_id` 和 `request_id` 對照模型呼叫及稽核。

## 停止與重啟

前景按 `Ctrl+C`，或對該程序送 `SIGTERM`。程序停止領件，取消執行中工作並對帳，完成會記錄 `node stopped`。確認程序退出後，以同一設定與 Manager token 重跑啟動指令。若先前中斷，重新報到會先處理舊租約再領新件。若另一角色同時在跑，可查該角色的 `last_heartbeat_at` 確認仍在更新。[節點與租約契約](../../contracts/agent-nodes-v1.md)
