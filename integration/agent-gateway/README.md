# Agent Gateway B1～B6 檢查入口

從儲存庫根目錄執行。每個批次只執行表列子集，成功退出僅表示該子集完成。完整放行條件依[驗收矩陣](../../docs/requirements/agent-gateway/acceptance.md)，環境案例須另行核對。

```sh
unset GOROOT
export GOPROXY=off GOCACHE="$(mktemp -d "${TMPDIR:-/tmp}/corgi-go.XXXXXXXX")"
./integration/agent-gateway/run.sh AT-03
```

先準備 Go 1.27.5（模組下限 1.26.0）和模組快取。Go 測試使用唯讀模組模式，缺少指定案例、略過或失敗即中止。輸出含 UTC 時間、基底 commit、目標與 Go 版本。未指定 GOCACHE 時腳本使用一次性目錄。

將最後一個參數換成下表批次或列出的單項編號。B1～B5 需設定具 CREATEDB 權限的隔離 PostgreSQL 連線 `GATEWAY_TEST_DATABASE_URL`，由 [testdb](../../internal/testdb/testdb.go) 使用 Flyway 範本。單跑 AT-03、AT-15、AT-16、AT-21 及 B6 參考服務不需資料庫。

| 批次 | 可單跑的檢查與內容 | 需另外驗證 |
| --- | --- | --- |
| B1 | AT-03 建置獨立與內嵌宿主，行程內檢查 A2A Go v2.9.0 的 HTTP+JSON、JSON-RPC 及 MCP Go v1.9.1 的無狀態 Streamable HTTP。AT-04～07 檢查 schema、身分、探索與發布 | 實際啟停、企業 IdP 與上游信任設定 |
| B2 | AT-08／09 共用送件交易，AT-10 事件排序與重試，AT-11／12 共用本機與測試 TLS 物件服務，AT-13 改派與對帳 | 真實 S3、多實例清除與故障注入 |
| B3 | AT-14 A2A 互動及推播，AT-15 合成遠端傳輸，AT-16 MCP Tools 與 Tasks，AT-17 上游工具與核准綁定 | AT-18 跨範圍拒絕矩陣、AT-27 純 HTTP 與跨綁定重送、反向代理 SSE |
| B4 | AT-19 Connector 協議與資料庫，AT-20 固定費用與對帳，AT-21 OTLP 故障與路由指標 | 封鎖直連的隔離網段、並行限額與實際告警 |
| B5 | 批次含發布及工作清單投影。AT-28 執行客服宿主單元測試與合成服務、委派雙身分旅程 | AT-22、23 的 Chromium／WebKit 桌機與手機操作、外部產品 |
| B6 | 呼叫 `interop/run.sh reference`，對獨立 Python 服務執行 Go、Python、TypeScript 用戶端，涵蓋 AT-24、29 的參考端 | 真實 Corgi 對照、AT-25 上游替換、AT-26 空庫與打包核銷 |

B6 需可監聽回送位址，建議 Python 3.13、Node 22.23.2。依[互通操作](interop/README.md)準備 echo 發布、三個網址及三個不同的權杖，再執行 `./integration/agent-gateway/run.sh clients`。比對同一份程式及輸入摘要。受管、Go、Python 上游的切換、成員與拒絕不相容版本的斷言由管理端另驗，腳本不代為建立或修改發布。

工作台單元測試使用 `npm --prefix ui/admin test`。全域回歸與打包範圍見[整合導覽](../README.md)及[契約清冊](../../docs/requirements/agent-gateway/inventory.md)。
