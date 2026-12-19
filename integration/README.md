# Corgi v2 整合驗證

在儲存庫根目錄執行。需要 Go 1.27.5（含 race detector 與 C 編譯器）、JDK 17 以上、Maven、Node.js 22.12 以上與 npm。首次執行需能下載相依套件，並允許測試在本機回送位址開啟連線。

```sh
bash integration/run.sh
```

設定 `GATEWAY_TEST_DATABASE_URL` 後，`go test -race ./cmd/corgi-gateway -run TestV1Isolation` 會用隔離 PostgreSQL 驗證子案建立、同一把 Key 探索與 A2A 送件、母案節點領取與完成、收據驗證及跨案拒絕。

腳本遇到失敗會立即停止。可依最後一個階段單獨重跑。

| 階段 | 根目錄指令 | 驗證範圍 |
| --- | --- | --- |
| 對外契約 | `go test -race ./contracts/...` | OpenAPI 3.1 版本、元件引用、控制面與探索路由的 operationId 和成功狀態碼。另以實際處理器驗證 A2A 1.0 名片的兩種傳輸與未公開目標拒絕，以及 MCP Streamable HTTP 協商與工具探索。 |
| Go 服務 | `go test -race ./internal/... ./cmd/... ./runtime/...` | Gateway、協定、命令與執行環境 |
| Go SDK | `(cd sdks/go && go test -race ./...)` | 獨立 Go 模組 |
| Java SDK | `(cd sdks/java && mvn -B test)` | Maven 測試 |
| Node.js SDK | `(cd sdks/node && npm test)` | Node 內建測試 |
| UI | `(cd ui && npm ci --no-audit --no-fund && npm run build)` | 依鎖定檔重裝相依套件，建置共用元件、管理台與 starter |

v2 仍使用 [openapi-v1.json](../contracts/openapi-v1.json)。測試比對 [控制面路由](../internal/controlplane/contract.json)，未執行完整 OpenAPI 元規格驗證。

## 另行執行的環境驗證

未設定 `GATEWAY_TEST_DATABASE_URL` 時，需要 PostgreSQL 的測試會略過。若要在隔離環境驗證資料庫與服務啟停，準備 Docker 和 Flyway 後執行 `bash integration/gateway-v1.sh`。腳本建立暫時的 PostgreSQL 與 Redis，從空庫執行 Flyway migrate、validate，再以範本執行 Go 測試並檢查四種 Gateway 模式。

[跨語言互通](agent-gateway/interop/README.md)與[監控規則](monitoring/README.md)可獨立驗證。`testdata/` 保留範例與 UI 腳本仍引用的合成資料。
