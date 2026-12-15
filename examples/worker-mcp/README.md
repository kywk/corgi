# 外部 Worker 接線

常駐部署使用 [serve 節點範本](../../plugins/worker/skills/corgi-worker/assets/node.serve.example.json)。由 `worker-mcp serve -config node.json` 持有節點憑證並啟動宿主。宿主的 MCP 指令使用同一個執行檔加上 `attach`，透過常駐服務提供的 `CORGI_WORKER_ATTACH` 領取該席位的任務。Worker 模式為一組一個名額。[部署步驟](../../docs/guides/outbound-sessions-deploy.md)

本目錄的 Codex、Claude Code、Pi 設定與 `launch.sh` 示範互動式單件處理。每個工作階段處理一件，使用專用節點身分與狀態目錄。節點配置及本機 `node.json` 的 `projects` 都要列出完整的 `workspace_id` 和建立 Project 後回傳的 `project_id`，請替換樣本 ID。Agent 任務的宿主須宣告 v2 分層載入能力，並由部署設定核准該節點在此 Project 的能力。安裝 Worker Skill 後，依指南設定。 [Worker Skill](../../plugins/worker/skills/corgi-worker/) · [單件接線指南](../../docs/guides/worker-mcp.md)

在 `node.json` 的 `worker_pools` 群組內，把 `provider_id`、`model` 設成外部公司 Agent 使用的 Provider ID 及 Model ID，再以具該專案授權的 Workspace API Key 送件。該 Provider 必須是已授權給節點 Workspace 的 MCP AI Manager Provider。常駐模式的節點範本也使用相同的群組欄位。

轉接器核對授權與任務的 Workspace、Project 及使用者後，以 `POST /v1/projects/{project}/tool-grants/{id}/consume` 消耗領域 MCP 工具授權。`{project}` 使用授權中的正式 ID。節點領件及取得授權仍使用節點憑證。

從儲存庫根目錄執行，驗證啟動腳本語法，以及轉接器的設定、session、資源載入與附接流程。

```sh
sh -n examples/worker-mcp/launch.sh
go test -count=1 ./cmd/worker-mcp -run 'Test(DomainMCP|Config|Session|Attach|Serve|Resource)'
```
