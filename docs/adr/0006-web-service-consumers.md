# 以普通 HTTP 客戶端支援互動產品後端

客服與 Whippet 類產品由自己的 Web 後端處理登入、畫面事件與業務授權，要求導入 Agent 框架會增加抽換成本。Web 後端優先採 A2A 的 HTTP+JSON 綁定，AI Agent 也可使用 JSON-RPC 委派或透過 MCP 使用工具，兩條路徑共用發布目標與任務核心。另建通用私有 REST 任務 API 會重複定義補件、取消與串流，產品專用操作留在各自後端，詳見[選型與驗收情境](../requirements/agent-gateway/downstream.md)。
