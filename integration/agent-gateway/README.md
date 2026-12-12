# Agent Gateway B1、B2 驗收

從專案根目錄執行 `./integration/agent-gateway/run.sh AT-03` 可單驗 EG02。
`./integration/agent-gateway/run.sh B1` 涵蓋 AT-03～07。AT-04～07 需設定指向隔離測試庫且具 CREATEDB 權限的 `GATEWAY_TEST_DATABASE_URL`，分別檢查資料約束、身分、遠端探索與覆核、發布契約。缺少必驗案例或略過即失敗。

執行前需備妥本機 Go 工具鏈及模組快取。入口使用 `GOPROXY=off` 與唯讀模組模式，
預設使用暫存建置快取，可指定暫存目錄的 `GOCACHE` 重用。標準輸出包含時間、HEAD、
工具鏈、SDK 版本、建置及各案例結果。工作樹有未提交變更時，HEAD 僅代表基底。

| 項目 | 版本與驗證內容 | 未涵蓋 |
| --- | --- | --- |
| Go | 模組下限 1.26.0，工具鏈與 `integration/Dockerfile` 使用 1.27.5。建置 `cmd/gateway`、`examples/embedded` | CI、實際容器、接資料庫啟停與授權一致性 |
| A2A Go v2.9.0 | 1.0，HTTP+JSON 與 JSON-RPC 各自經同別名路由送出 SendMessage，檢查角色與文字 | 名片探索、跨綁定去重、任務、串流 |
| MCP Go v1.9.1 | 2026-07-28，Streamable HTTP 協商版本、tools/list、tools/call 與結構化回應 | Tasks 擴充、通知、OAuth |

兩端都使用官方 SDK。測試以行程內 HTTP RoundTripper 將請求交給 ServeMux，
不開 TCP 連接埠，不需資料庫或憑證。MCP 伺服器須設定 `Stateless: true`，
否則這版 SDK 會協商到舊版，測試會失敗。兩種宿主沿用同一 Go 模組與 Gateway 核心，
本批未掛載測試處理器至產品，也未新增對外能力。網路、反向代理及跨範圍拒絕另驗。

完整條件見[驗收規格](../../docs/requirements/agent-gateway/acceptance.md)。

執行 `./integration/agent-gateway/run.sh B2` 需要同一組隔離資料庫設定。AT-08／09 共用送件交易案例，AT-10 驗事件排序與重試，AT-11／12 以本機目錄與 AWS SDK 連線至測試用 TLS 物件伺服器，AT-13 驗遠端改派與對帳。這些檢查不代表實際 S3、企業 IdP 或外部上游驗收。
