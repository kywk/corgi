# Freehand 整合範例（`corgi-bridge mcp` 與 `a2a-proxy` 雙模式）

[English](README.md) | 繁體中文

本範例展示 **Freehand** 接入 Corgi Agent Gateway 的兩種標準方式：

1. **MCP + Skill 模式（`corgi-bridge mcp`）**：載入 [標準 Skill](../../skills/corgi-agent/SKILL.md)，適合直接由 Freehand 的工具擔任 **Worker Agent** 或 **AI Manager（工頭）**。
2. **原生 A2A 反向代理模式（`corgi-bridge a2a-proxy`）**：若 Freehand 已在內網／本機暴露標準 A2A v1.0 HTTP Server，可透過 `a2a-proxy` 將 Gateway 反向通道請求與 SSE 轉發至 `--target-url`，無須開放對外防火牆入站埠。

> 完整架構、Extension 契約與安全邊界請見 [上游 Agent 整合指南](../../docs/guides/upstream-agent-integration.md)。

## 檔案清單

| 檔案 | 用途 |
| --- | --- |
| `freehand.mcp.json`、`freehand.mcp.manager.json` | Freehand MCP 設定：掛載 `../../skills/corgi-agent/SKILL.md` 與 `corgi-bridge mcp` |
| `agent-card.worker.json` | Worker 角色標準 A2A `AgentCard`（含 `agent-runtime/v1` 與 `usage/v1`） |
| `agent-card.manager.json` | AI Manager 角色標準 A2A `AgentCard`（額外宣告 `manager-dispatch/v1`） |
| `start-worker.sh` | MCP Worker 模式啟動腳本（支援 `DRY_RUN=1` 單獨測試橋接器） |
| `start-manager.sh` | MCP AI Manager 模式啟動腳本（使用 `--token-file` 隔離憑證） |
| `start-a2a-proxy.sh` | `a2a-proxy` 反向代理啟動腳本，轉發至本機 `--target-url` A2A v1.0 端點 |

## 快速開始

### 1. 設定環境變數

```sh
go build -o /usr/local/bin/corgi-bridge ./cmd/corgi-bridge

export LLM_GATEWAY_BASE_URL="https://llm-gateway.example.com/v1"
export LLM_GATEWAY_API_KEY="llm_key_example_placeholder"
export CORGI_GATEWAY_URL="https://gateway.example.com"
export CORGI_AGENT_TOKEN="corgi_agt_example_placeholder"
```

### 2. 模式 A：透過 `corgi-bridge mcp` 啟動

```sh
# 單獨驗證 bridge 註冊
DRY_RUN=1 ./start-worker.sh

# 啟動 Freehand Worker（四個 MCP 工具）
./start-worker.sh

# 啟動 Freehand AI Manager（六個 MCP 工具：含 corgi_list_workers / corgi_delegate_task）
CORGI_TOKEN_FILE=/etc/corgi/freehand-manager-token ./start-manager.sh
```

### 3. 模式 B：透過 `corgi-bridge a2a-proxy` 代理本機 A2A Server

若內網已有執行於 `http://127.0.0.1:8090` 的 A2A v1.0 Server：

```sh
LOCAL_A2A_URL="http://127.0.0.1:8090" ./start-a2a-proxy.sh
```

`corgi-bridge` 會自動與 Corgi Gateway 建立 WebSocket（必要時自動降級為 HTTP Long-Poll）連線，並在收到任務時轉發至 `LOCAL_A2A_URL`（優先使用 `SendStreamingMessage` 即時回傳 SSE）。

## MCP 單次執行

每次啟動只開一個角色、一個槽位。除接單外，每次工具呼叫都要帶領件時的 `attemptId`。Worker 可接單、回報進度、要求補件及完成任務。Manager 另可查詢與委派，兩者都必須帶執行中父任務的 `parentTaskId`。Worker 直接呼叫管理工具會被拒絕。

宿主須在完成、要求補件、取消或崩潰後回收程序與對話。補件另起程序，只恢復已核對身分、範圍及任務的狀態。單槽位無法隔離對話，未驗證隔離前禁止重用程序。
