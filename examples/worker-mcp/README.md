# 外部 Worker 接線

常駐部署使用 [serve 節點範本](../../plugins/worker/skills/corgi-worker/assets/node.serve.example.json)。由 `worker-mcp serve -config node.json` 持有節點憑證並啟動宿主。宿主的 MCP 指令使用同一個執行檔加上 `attach`，透過常駐服務提供的 `CORGI_WORKER_ATTACH` 領取該席位的任務。Worker 模式為一組一個名額。[部署步驟](../../docs/guides/outbound-sessions-deploy.md)

本目錄的 Codex、Claude Code、Pi 設定與 `launch.sh` 供互動式單件處理及相容性驗證使用。每個工作階段處理一件，節點身分與狀態目錄專用。安裝 [Worker Skill](../../plugins/worker/skills/corgi-worker/) 後，依[單件接線指南](../../docs/guides/worker-mcp.md)設定。
