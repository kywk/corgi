# Pi 整合範例（Outbound Agent + `corgi-bridge mcp`）

本範例展示如何以 **Pi** 作為輕量型 **Worker Agent** 或 **AI Manager（工頭）**，載入 [標準 Skill](../../skills/corgi-agent/SKILL.md) 並透過 `corgi-bridge mcp` 連接 Corgi Agent Gateway。

> 完整協定與部署拓撲請見 [上游 Agent 整合指南](../../docs/guides/upstream-agent-integration.md)。

## 設計重點

- **推理與控制分離**：`pi-agent.toml` 指定企業 LLM Gateway（`LLM_GATEWAY_BASE_URL`、`LLM_GATEWAY_API_KEY`）；Corgi 僅負責 A2A 任務派發、配額與 `Execution Receipt`。
- **憑證隔離**：Worker 示範透過 `CORGI_AGENT_TOKEN` 環境變數注入，Manager 示範透過 `--token-file` 讀取唯讀檔案，兩者皆只由 `corgi-bridge` 持有。

## 檔案清單

| 檔案 | 用途 |
| --- | --- |
| `pi-agent.toml` | Pi Agent 設定：掛載 `../../skills/corgi-agent/SKILL.md` 與外部 LLM Gateway |
| `mcp-config.json` | 定義 `corgi-worker` 與 `corgi-manager` 兩組 `corgi-bridge mcp` 伺服器 |
| `agent-card.worker.json` | Worker 角色標準 A2A `AgentCard` |
| `agent-card.manager.json` | AI Manager 角色標準 A2A `AgentCard`（含 `manager-dispatch/v1`） |
| `start-worker.sh` | Worker 模式啟動腳本（`DRY_RUN=1` 可獨立測試 `corgi-bridge`） |
| `start-manager.sh` | AI Manager 模式啟動腳本 |

## 快速開始

```sh
go build -o /usr/local/bin/corgi-bridge ./cmd/corgi-bridge

export LLM_GATEWAY_BASE_URL="https://llm-gateway.example.com/v1"
export LLM_GATEWAY_API_KEY="llm_key_example_placeholder"
export CORGI_GATEWAY_URL="https://gateway.example.com"
export CORGI_AGENT_TOKEN="corgi_agt_example_placeholder"

# 1. 驗證 bridge 連線與註冊
DRY_RUN=1 ./start-worker.sh

# 2. 啟動 Pi Worker（四個 MCP 工具：wait / progress / request_input / complete）
./start-worker.sh

# 3. 啟動 Pi AI Manager（六個 MCP 工具：額外啟用 corgi_list_workers / corgi_delegate_task）
CORGI_TOKEN_FILE=/etc/corgi/pi-manager-token ./start-manager.sh
```
