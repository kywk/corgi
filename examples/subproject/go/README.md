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

在 `sdks/go` 執行 `env -u GOROOT go test -race ../../examples/subproject/go/*.go` 可用模擬 HTTP 伺服器驗證 SP3、SP4 與 SP5。

## SP5 單一連線驗收（AC17）

沿用上方四個消費端環境變數，指定尚未使用的 `CORGI_EXTERNAL_ID`，以 `CORGI_SP5_LIVE=1 bash examples/subproject/go/run.sh` 啟動。請使用可封存及撤權的隔離測試資料。管理操作由 PM 在另一程序執行，範例只使用母案 Key。控制端收到每行 stdout 後，完成下一列操作，再向 stdin 寫入該列指令與換行。

| 操作與驗證 | stdin | stdout |
| --- | --- | --- |
| 建立一案，確認待配置 | 無 | `SP5_CREATED <childId>` |
| A 只啟用 writer。範例開啟子案，驗證部分可用、reviewer 本地拒送，送出 writer | `ENABLED` | `SP5_A1 <taskId>` |
| A 移轉至 B 且 B 已接受。確認配給清空、writer 拒送 | `MOVED` | `SP5_PENDING` |
| B 重配並啟用 writer。原連線送出第二件 | `RECONFIGURED` | `SP5_B2 <taskId>` |
| 封存子案。確認 writer 拒送，A1、B2 歷史皆回 200 且 ID 各自相符 | `ARCHIVED` | `SP5_ARCHIVED` |
| 撤銷子案讀權，保留有效母案 Key。確認兩件歷史皆回 404，釋放子案參照 | `REVOKED` | `SP5_OK` |

SP5 需跨移轉查歷史，SP7 的需求名路徑遇移轉會回 409。範例共用同一 HTTP 用戶端，直接讀取 `GET /v1/projects/{childId}/agents/writer/http/tasks/{taskId}`，不另做握手。指令錯誤、提前結束輸入或驗證失敗時以非零狀態結束，stderr 只顯示固定錯誤訊息。實際執行次數與稽核關聯由控制端依輸出的 ID 核對。

## SP7 獨立程序讀回與取消

沿用 `CORGI_ENDPOINT`、`CORGI_API_KEY`、`CORGI_PARENT`、`CORGI_EXTERNAL_ID`，關閉 SP2–5 模式。先由另一程序在同一子案以 writer 建立兩筆任務，再於儲存庫根目錄執行以下指令。原主體需有 discover、read 與 cancel 權限。

```sh
CORGI_SP7_TASK_ID="$completed_id" CORGI_SP7_CANCEL_ID="$queued_id" bash examples/subproject/go/run.sh
```

第一筆須為 completed，output.summary 為 `fixture result` 且有有效執行回條。新程序開啟既有子案，按需求名與任務 ID 查詢，向 Gateway 查核回條成功才會取消第二筆。第二筆請選用可立即取消的 queued 測試任務。收到 canceled 後只輸出 `SP7_OK`。任何檢查失敗皆以非零狀態結束。
