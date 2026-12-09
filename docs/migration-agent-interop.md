# 升級至支援 A2A 與 MCP 的版本

這份歷史指南說明首次導入 A2A 與 MCP 的版本。升級至公司 Agent 目錄版本時，請依[宿主切換指南](company-agent-cutover.md)調整送件與 A2A 設定。若 Go 宿主使用位置參數建立 `gateway.Config`，本版新增 `A2A` 欄位會造成編譯失敗。請在升級前改用具名欄位，此修改也適用舊版。

```go
// 舊版位置式寫法
cfg := gateway.Config{dsn, token, key, origin, identity, heartbeat, ttl}

// 改為具名欄位，值沿用宿主原設定
cfg := gateway.Config{
    DatabaseURL: dsn, BootstrapToken: token, EncryptionKey: key,
    AdminOrigin: origin, Identity: identity,
    HeartbeatInterval: heartbeat, LeaseTTL: ttl,
}
```

兩段程式碼為替換前後的寫法。原本就使用具名欄位的宿主可直接重新建置。

## 部署與回復

1. 保留原資料庫與加密金鑰。新版 Gateway 啟動時執行遷移 005，為任務新增可空白的 A2A context 欄位，以及僅涵蓋 A2A 任務的索引。既有任務沿用原資料，毋須回填。
2. 先升級 Gateway 並檢查 `GET /healthz`。使用既有帳號提交與查詢一筆 v1 任務，再視需要開啟新介面。多實例部署應先完成 Gateway 升級，再發布 Agent Card。
3. 啟用 A2A 的宿主請掛載卡片和 JSON-RPC 兩條路徑。使用 MCP 的節點請設定各 Project 的工具綁定及憑證。[A2A 設定](../contracts/a2a.md) · [MCP 設定](../contracts/mcp.md)
4. 若需撤回新功能，先停止接受新的 A2A 任務，讓執行中的任務完成或確認取消回收，再移除 A2A 設定。MCP 工具切回原有領域 adapter 前，應先確認該工具的原端點與憑證仍有效。已套用的資料表欄位與索引可保留。
