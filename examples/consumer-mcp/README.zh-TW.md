# AI Agent 呼叫專案 MCP

[English](README.md) | 繁體中文

使用 Node.js 20+。依[串接指南](../../docs/guides/consumer-integration.md)設定四個變數，CORGI_PROJECT 使用正式 ID。先以 alias 探索 mcpUrl，再核對 Gateway 與專案。工具以專案為範圍，名稱可能與 alias 不同。

```sh
# 在本目錄先查 tools/list
unset CORGI_TOOL
node main.mjs
# 換成實際支援 {"text":"整理筆記"} 的工具名稱
CORGI_TOOL=notes_summary node main.mjs
```

第二次會核對清單後送 tools/call。範例配合[目前的無狀態傳輸](../../internal/protocol/mcp/handler.go)，每次帶 2026-07-28 版協定資訊，等待 JSON 或有限 SSE 回應結束後印出結果。單次等待上限 120 秒，不啟用非同步 Tasks 擴充。
