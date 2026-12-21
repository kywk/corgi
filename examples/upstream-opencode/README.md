# OpenCode 整合範例（Outbound Agent + `corgi-bridge mcp`）

本範例示範如何讓 **OpenCode** 在不修改框架原始碼的情況下，透過 `corgi-bridge mcp` 與 [標準 Skill](../../skills/corgi-agent/SKILL.md) 接入 Corgi Agent Gateway，擔任 **Worker Agent** 或 **AI Manager（工頭）**。

> 完整架構、Extension 契約與安全邊界請見 [上游 Agent 整合指南](../../docs/guides/upstream-agent-integration.md)。

## 架構與憑證邊界

- **LLM 推論直連**：OpenCode 透過 `opencode.json` 中的 `LLM_GATEWAY_BASE_URL` 與 `LLM_GATEWAY_API_KEY` 直連企業既有 LLM Gateway，Corgi 不代理 LLM 流量。
- **Corgi 通道隔離**：`CORGI_AGENT_TOKEN`（或 `--token-file`）僅由 `corgi-bridge` 子行程讀取並放進 Gateway WebSocket／Long-Poll `Authorization` 標頭，不寫入標準輸出或 MCP 工具回傳值。

## 檔案清單

| 檔案 | 用途 |
| --- | --- |
| `opencode.json` | OpenCode 設定：載入 `../../skills/corgi-agent/SKILL.md`、外部 LLM Gateway 與 `corgi-bridge mcp` |
| `agent-card.worker.json` | Worker 角色標準 A2A `AgentCard`（含 `agent-runtime/v1` 與 `usage/v1`） |
| `agent-card.manager.json` | AI Manager 角色標準 A2A `AgentCard`（額外宣告 `manager-dispatch/v1`） |
| `start-worker.sh` | 啟動 Worker 模式範例腳本（支援 `DRY_RUN=1` 單獨測試 `corgi-bridge`） |
| `start-manager.sh` | 啟動 AI Manager 模式範例腳本（使用 `--token-file` 隔離憑證） |

## 快速開始

### 1. 準備二進位與環境變數

```sh
go build -o /usr/local/bin/corgi-bridge ./cmd/corgi-bridge

export LLM_GATEWAY_BASE_URL="https://llm-gateway.example.com/v1"
export LLM_GATEWAY_API_KEY="llm_key_example_placeholder"
export CORGI_GATEWAY_URL="https://gateway.example.com"
export CORGI_AGENT_TOKEN="corgi_agt_example_placeholder"
```

### 2. 以 Worker 模式啟動

```sh
# 先驗證 bridge 連線與 AgentCard 註冊（Ctrl+C 結束）
DRY_RUN=1 ./start-worker.sh

# 正式啟動 OpenCode Worker 迴圈
./start-worker.sh
```

`corgi-bridge` 會將 `corgi_wait_task`、`corgi_report_progress`、`corgi_request_input`、`corgi_complete_task` 四個 MCP Tool 暴露給 OpenCode。

### 3. 切換為 AI Manager（工頭）模式

1. 在 Corgi 管理台建立 `role=manager` 的 Outbound Agent 並核發 Token，存成唯讀檔 `/etc/corgi/manager-token`（`chmod 600`）。
2. 在 `opencode.json` 將 `mcp.corgi-worker.enabled` 改為 `false`，並將 `mcp.corgi-manager.enabled` 改為 `true`。
3. 執行 `./start-manager.sh`：除了基礎四個工具外，OpenCode 還會取得 `corgi_list_workers` 與 `corgi_delegate_task`，可依 `requiredSkills` 與 `preferredModel` 委派子任務給同專案已核准在線的 Worker。
