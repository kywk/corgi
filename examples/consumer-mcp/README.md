# Call a project's MCP from an AI agent

English | [繁體中文](README.zh-TW.md)

Use Node.js 20+. Set the four variables described in the [integration guide](../../docs/en/guides/consumer-integration.md), with the canonical ID in CORGI_PROJECT. Discover mcpUrl by alias first, then check the Gateway and project. Tools are scoped to the project, and their names may differ from the alias.

```sh
# In this directory, list the tools first
unset CORGI_TOOL
node main.mjs
# Replace with a tool that really accepts {"text":"..."}
CORGI_TOOL=notes_summary node main.mjs
```

The second run checks the list and then sends tools/call. The example matches the [current stateless transport](../../internal/protocol/mcp/handler.go). It sends protocol information for version 2026-07-28 each time, and prints the result once the JSON or finite SSE response ends. Each call waits up to 120 seconds, and the asynchronous Tasks extension is not enabled.
