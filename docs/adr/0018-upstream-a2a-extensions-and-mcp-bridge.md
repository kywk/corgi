# 上游 Agent 統一採標準 A2A v1.0、上游 A2A Extensions 與 MCP／Skill Bridge

Corgi 將上游執行目標統一為 **Upstream Agent**（區分 `direct` 直連與 `outbound` 外連兩種連線模式），全面採用標準 A2A v1.0 進行任務調度與串流，並以三個上游 A2A Extensions（`agent-runtime/v1`、`manager-dispatch/v1`、`usage/v1`）承載角色、Skill、外部模型配置、即時工班槽位與工頭派工能力。針對位於內網且原生僅支援 MCP／Skill 的開源 Agent 框架，提供單一輕量 `corgi-bridge` 與標準 `SKILL.md` 作為外連橋接器。

## Considered Options

- **維持私有節點協定（`/register`、`/claim`、`/finish`、`corgi.session.v1`、`/tool-grants`、`/v1/connectors/*`）**：導致受管節點與遠端 Agent 形成兩套完全不同的調度引擎，且外部開源框架需大幅客製才能接入。
- **完全放棄私有傳輸殼，要求所有外部 Agent 暴露可連入 HTTPS 端點**：不符合企業地端／內網部署現況（開發機或內網工班常位於防火牆後），因此保留極薄的 Token 驗證反向連線（WebSocket + HTTP Long-Poll 降級），僅承載標準 A2A 負載。

## Consequences

- 刪除 `cmd/corgi-node`、`cmd/connector` 與舊 `runtime/` 私有 Session 實作，收斂為單一 `cmd/corgi-bridge`（支援 `mcp` 與 `a2a-proxy` 模式）與 `skills/corgi-agent/SKILL.md`，並提供 OpenCode、Pi、Hermes、Freehand 整合範例。
- `AI Manager`（工頭）可透過 `manager-dispatch/v1` 查詢即時可用工班（Skill、Model Profile、可用槽位）並以標準 A2A 委派子任務，同時相容「Gateway 仲介型工班」與「Manager 自帶工班」，並為未來 AI Workflow 編輯與 Human-in-the-Loop（`input-required`）預留一致底座。
- `Direct Agent` 補齊上游驗證（Bearer／API Key Header／OAuth2 + 版本化靜態加密輪替）、部署層級 SSRF 內網 Allowlist 與即時 A2A SSE 串流轉發。
