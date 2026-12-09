# 外部 Worker 接線

常駐部署使用 [serve 節點範本](../../plugins/worker/skills/corgi-worker/assets/node.serve.example.json)。由 `worker-mcp serve -config node.json` 持有節點憑證並啟動宿主。宿主的 MCP 指令使用同一個執行檔加上 `attach`，透過常駐服務提供的 `CORGI_WORKER_ATTACH` 領取該席位的任務。Worker 模式為一組一個名額。[部署步驟](../../docs/guides/outbound-sessions-deploy.md)

本目錄的 Codex、Claude Code、Pi 設定與 `launch.sh` 示範互動式單件處理。每個工作階段處理一件，使用專用節點身分與狀態目錄。節點配置及本機 `node.json` 的 `projects` 都要列出完整的 `workspace_id` 和 `project_id`。Agent 任務的宿主須宣告 v2 分層載入能力，並由部署設定核准該節點在此 Project 的能力。此範例可驗證 `external` 的 Worker MCP 接線，完整的 Project Key 派工待 Gateway 支援此路由。安裝 Worker Skill 後，依指南設定。 [Worker Skill](../../plugins/worker/skills/corgi-worker/) · [單件接線指南](../../docs/guides/worker-mcp.md)

從儲存庫根目錄執行，驗證啟動腳本語法，以及轉接器的設定、session、資源載入與附接流程。

```sh
sh -n examples/worker-mcp/launch.sh
go test -count=1 ./cmd/worker-mcp -run 'Test(Config|Session|Attach|Serve|Resource)'
```
