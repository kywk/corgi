# 以標準協議降低上下游對 Corgi 的依賴

公司需要能替換上游供應商，也能在保留既有業務流程的前提下替換 Corgi。完成 Workspace 與 Project 註冊授權後，下游以 A2A 委派任務，也可透過 MCP 使用工具，每個已發布的 Agent 或 Group 都可作為獨立目標。上游依能力優先採用既有協議，遠端 Agent 優先使用 A2A，工具優先使用 MCP，純模型推論採供應端支援的通用模型 API。

## 影響

- 各入口共用授權、任務生命週期、排程、計費與稽核。Group 的成員選擇與備援由 Gateway 負責。
- 以官方規格為契約依據，優先評估現成 SDK。允許重整與標準重複的消費端 HTTP API，保留企業治理能力，暫緩新增下游 OpenAI 相容 API。
- 本決策描述目標架構。現行 [A2A 契約](../../contracts/a2a.md) 仍限單一 Agent，Worker MCP（後由 [corgi-bridge](0018-upstream-a2a-extensions-and-mcp-bridge.md) 取代） 用於執行端領件。
