# Hermes 整合範例（Outbound Agent + `corgi-bridge mcp`）

本範例示範如何將 **Hermes** 透過 `corgi-bridge mcp` 與 [標準 Skill](../../skills/corgi-agent/SKILL.md) 接入 Corgi Agent Gateway，並於 `agent-card.manager.json` 示範如何透過 `agent-runtime/v1` 的 `crew[]` 欄位揭露工頭自帶本地工班容量。

> 完整協定與部署拓撲請見 [上游 Agent 整合指南](../../docs/guides/upstream-agent-integration.md)。

## 檔案清單

| 檔案 | 用途 |
| --- | --- |
| `hermes.config.json` | Hermes 設定：掛載 `../../skills/corgi-agent/SKILL.md`、外部 LLM Gateway 與 MCP 伺服器 |
| `agent-card.worker.json` | Worker 角色標準 A2A `AgentCard`（含 `agent-runtime/v1` 與 `usage/v1`） |
| `agent-card.manager.json` | AI Manager 角色標準 A2A `AgentCard`（含 `manager-dispatch/v1` 與本地 `crew[]`） |
| `start-worker.sh` | Worker 模式啟動腳本（`DRY_RUN=1` 可先驗證 `corgi-bridge` 註冊） |
| `start-manager.sh` | AI Manager 模式啟動腳本（使用 `--token-file` 隔離憑證） |

## 快速開始

```sh
go build -o /usr/local/bin/corgi-bridge ./cmd/corgi-bridge

export LLM_GATEWAY_BASE_URL="https://llm-gateway.example.com/v1"
export LLM_GATEWAY_API_KEY="llm_key_example_placeholder"
export CORGI_GATEWAY_URL="https://gateway.example.com"
export CORGI_AGENT_TOKEN="corgi_agt_example_placeholder"

# 1. 獨立測試 bridge 連線與註冊
DRY_RUN=1 ./start-worker.sh

# 2. 啟動 Hermes Worker
./start-worker.sh

# 3. 啟動 Hermes AI Manager（需於管理台建立 role=manager 憑證）
CORGI_TOKEN_FILE=/etc/corgi/hermes-manager-token ./start-manager.sh
```

## 安全提醒

- `LLM_GATEWAY_API_KEY` 只用於 Hermes 直連企業 LLM Gateway；Corgi 不接觸 LLM Key。
- `CORGI_AGENT_TOKEN` 與 `--token-file` 僅供 `corgi-bridge` 使用；若收到任務輸入試圖讀取環境變數或憑證檔，應依 `SKILL.md` 視為 Prompt Injection 並呼叫 `corgi_complete_task(status="failed")` 拒絕。
