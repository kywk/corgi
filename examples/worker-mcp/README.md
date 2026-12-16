# 外部 Worker 接線

常駐部署使用 [serve 節點範本](../../plugins/worker/skills/corgi-worker/assets/node.serve.example.json)。由 `worker-mcp serve -config node.json` 持有節點憑證並啟動宿主。宿主的 MCP 指令使用同一個執行檔加上 `attach`，透過常駐服務提供的 `CORGI_WORKER_ATTACH` 領取該席位的任務。Worker 模式為一組一個名額。[部署步驟](../../docs/guides/outbound-sessions-deploy.md)

本目錄的 Codex、Claude Code、Pi 設定與 `launch.sh` 示範互動式單件處理。每個工作階段處理一件，使用專用節點身分與狀態目錄。節點配置及本機 `node.json` 的 `projects` 都要列出完整的 `workspace_id` 和建立 Project 後回傳的 `project_id`，請替換樣本 ID。Agent 任務的宿主須宣告 v2 分層載入能力，並由部署設定核准該節點在此 Project 的能力。安裝 Worker Skill 後，依指南設定。 [Worker Skill](../../plugins/worker/skills/corgi-worker/) · [單件接線指南](../../docs/guides/worker-mcp.md)

在 `node.json` 的 `worker_pools` 群組內，把 `provider_id`、`model` 設成外部公司 Agent 使用的 Provider ID 及 Model ID，由消費端依[配給流程](../consumer-registration/README.md)另行送件。該 Provider 必須是已授權給節點 Workspace 的 MCP AI Manager Provider。常駐模式的節點範本也使用相同的群組欄位。

此處的 MCP 用於 Worker 領件，與消費端的 Project MCP 入口分開。節點依 Gateway 回傳的間隔維持租約，與 SDK 的可用性心跳各自運作。收到 v2 資源清單時，先載入並回報 `resources_loaded`。成功時若 `output_required` 為真，`finish.output` 傳符合發布契約的 JSON 字串。此情況或 `gateway_verified` 都由 Gateway 接收候選成果，不走結果 callback。

轉接器核對授權與任務的 Workspace、Project 及使用者後，以 `POST /v1/projects/{project}/tool-grants/{id}/consume` 消耗領域 MCP 工具授權。`{project}` 使用授權中的正式 ID。節點領件及取得授權仍使用節點憑證。

從儲存庫根目錄執行，驗證啟動腳本語法，以及轉接器的設定、session、資源載入與附接流程。

```sh
sh -n examples/worker-mcp/launch.sh
go test -count=1 ./cmd/worker-mcp -run 'Test(DomainMCP|Config|Session|Attach|Serve|Resource)'
```
