# Go 子專案範例

從儲存庫根目錄執行 `bash examples/subproject/go/run.sh`。由測試環境注入 `CORGI_ENDPOINT`、`CORGI_API_KEY`、`CORGI_PARENT` 和 `CORGI_EXTERNAL_ID`。憑證只在程序環境提供。端點使用 HTTPS，或限 loopback 的測試用 HTTP。

- 預設建立一個新案，重送、精確查詢與讀取詳情後印出正式 ID。
- `CORGI_SP2_LIVE=1` 建立兩案，依[整合流程](../README.md)等候啟用、送件與關閉指令。
- `CORGI_SP3_LIVE=1` 使用已建立的兩案，自動完成授權、配給與封存。此流程會永久封存第一案，請使用隔離測試資料。全程不呼叫 Open、不啟動背景心跳。

## SP3 測試資料

母案設為 `CORGI_PARENT=testing`。兩個子案的外部 ID 分別為 `CORGI_EXTERNAL_ID` 與其加上 `-B`，都須待配置且修訂為 1。`missing` 須不可見。另提供下列環境變數。

| 變數 | 用途 |
| --- | --- |
| `CORGI_ADMIN_ENDPOINT`、`CORGI_ADMIN_TOKEN`、`CORGI_WORKSPACE` | 獨立管理端的 Gateway 根網址、Bearer 權杖與工作區 |
| `CORGI_PUBLICATION_A`、`CORGI_REVISION_A` | 第一案 writer 的發布 ID 與正整數修訂 |
| `CORGI_PUBLICATION_B`、`CORGI_REVISION_B` | 第二案 writer 的發布 ID 與正整數修訂 |

程式批查兩案、隱藏及重複項，對第一案的衍生授權開放更名與封存。消費端更名為 Reviewed 後，管理端以兩案各自修訂 2 與 1 預覽並啟用 writer。消費端再以修訂 3 封存第一案，批查確認第二案未封存。成功只輸出 `SP3_OK <第一案正式ID> <第二案正式ID>`。任何斷言失敗都以非零狀態結束。

在 `sdks/go` 執行 `env -u GOROOT go test ../../examples/subproject/go/*.go` 可用模擬 HTTP 伺服器檢查 SP3 流程。

## SP4 跨工作區往返

設定 `CORGI_SP4_LIVE=1` 後執行同一個腳本。沿用四個消費端環境變數，指定 A 工作區已部分啟用 writer 的子案。管理端由外部控制，範例全程只開啟一次，使用同一母案 Key。每次收到輸出後再依序執行下一列操作，指令以換行結束。

| 外部操作 | stdin | stdout |
| --- | --- | --- |
| 啟動並送出第一件 | 無 | `SP4_A1 <childId> <taskId>` |
| A 申請移轉，B 尚未決定 | `PENDING` | `SP4_PENDING` |
| B 接受，驗證待配置及拒送 | `B2` | `SP4_B2` |
| B 重配並啟用 writer | `ENABLE` | `SP4_SENT <taskId>` |
| 移回 A，再次驗證待配置及拒送 | `A3` | `SP4_A3` |
| A 重新配給並啟用 writer | `ENABLE` | `SP4_RETURN <taskId>` |
| 釋放參照並結束 | `CLOSE` | `SP4_CLOSED` |

在 `sdks/go` 執行 `env -u GOROOT go test -race ../../examples/subproject/go/*.go` 可用模擬 HTTP 伺服器驗證 SP3、SP4。
