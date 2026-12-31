# Web 後端採三語薄層 SDK

[Go](../../sdks/go/README.zh-TW.md)、[Java](../../sdks/java/README.zh-TW.md)與[Node.js](../../sdks/node/README.zh-TW.md)共用[控制面契約](../../contracts/openapi-v1.json)，提供目錄探索、子專案操作、標準 A2A HTTP+JSON 呼叫與離線回條驗證。管理工作階段與消費端 Bearer 憑證分離。

呼叫端管理憑證、快取、重試與任務追蹤。需要其他協定功能時，依 Card 或探索結果使用標準 A2A／MCP 用戶端。詳見[串接指南](../guides/consumer-integration.md)。
