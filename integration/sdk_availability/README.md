# AT-41 真實 Gateway 與三語 SDK

在儲存庫根目錄注入隔離 PostgreSQL 的 `GATEWAY_TEST_DATABASE_URL` 後執行下列指令。沿用 [整合測試](../README.md) 的 Flyway 範本與測試庫權限，另需 Go 專案工具鏈、JDK 17 以上、Maven、Node.js 20 以上及 npm。

```sh
./integration/sdk_availability/run.sh
```

入口從本次簽出的三套 SDK 原始碼建置，暫存目錄於離開時移除。使用 `at41` 建置標籤，避免一般 Go 測試依賴 Java 或 Node.js。未指定隔離庫或缺少工具時直接失敗。Key 由管理端核發，透過標準輸入交給本機子行程。SDK 只連線至測試用回環 HTTP 監聽器，名片與直接協定檢查走測試 Gateway 的 HTTPS 入口。

- `TestWorkbenchAvailability` 先驗證直接 HTTP、跨範圍拒絕與稽核。各語言再於獨立資料庫重用相同的雙 Gateway、發布與 Worker 測試工具。
- `TestSDKAvailability/{go,java,node}` 以 A 的 Slug 和 B 的正式 ID 獨立握手。背景週期設為 200 毫秒。切換前鎖住快照讀取，確認舊狀態仍可用，對照真實送件路徑、HTTP 狀態、Gateway 原因、SDK 錯誤與解鎖前的快取狀態。解鎖後等待狀態收斂，檢查本機錯誤類別及零業務請求。
- AT-22、24 各跑兩輪 A/X 停用、A 暫停及恢復、X 恢復，並用 A/Y 與 B/X 對照。另以名片核對過的 HTTP 網址與 JSON-RPC 直接送件。`TestAT24InvokeWithoutDiscover` 補驗 MCP、已知網址及遠端派送零次。
- AT-23 驗證 G 自身開關、只剩 Y、無合格成員時 A 仍啟用，以及恢復 Y 後的實際選員。AT-25 先移除 A 授權，再撤銷共用 Key，確認已受理的 B 任務可完成。另一把 Key 仍可用，封存 A 後仍能呼叫 B。
- 每次遠端拒絕後核對資料庫任務與執行嘗試總數。成功送件按回傳任務 ID 領件，核對專案與實際 Agent 後完成。執行次數指測試 Worker 實際領件並完成的次數，未呼叫外部模型。SDK 統計不含另行直送的協定探測。

## AT-41 驗收紀錄

基準 `5ff1d56` 的 Go 通過。Java 與 Node.js 各有 5 次 403 把原因解析成數字字串，快照解鎖前仍顯示可用。原有工作台案例也曾在恢復後領件收到 204。保留原因碼、立即失效與領件斷言。

以同一基準暫存組裝 Java `6b741d3`、Node.js `bac3d1c` 和 `1df0924` 的 `integration/project_status_test.go`，執行上述入口，退出碼 0。三語、工作台與 AT-24 協定案例全數通過，無略過。單獨簽出未含修復的基準重跑仍會重現 SDK 問題。

| SDK | 握手 | 快照 A / B | 業務 HTTP | Gateway 拒絕 | 本機拒絕 | 任務 / 執行 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Go | 4 | 25 / 24 | 29 | 8 | 18 | 21 / 21 |
| Java | 4 | 23 / 23 | 29 | 8 | 18 | 21 / 21 |
| Node.js | 4 | 28 / 31 | 29 | 8 | 18 | 21 / 21 |

快照次數隨排程變動。每語切換 13 次，另各執行一次撤權、撤銷和封存。兩輪結束時累計 16 次 SDK 送件、4 次遠端拒絕、10 次本機拒絕及 12 次執行。全程 8 次舊快取拒絕包含 5 次 403、2 次 404 和 1 次 401，均未增加任務或執行次數。每語另有 HTTP 與 JSON-RPC 各 2 次直接拒絕。
