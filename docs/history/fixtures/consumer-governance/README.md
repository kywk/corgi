# 消費端治理契約 fixture

> 歷史參考，不是現行契約。見[說明](../../README.md)。

以下均為合成資料，可在治理路由啟用前離線驗證。HTTP 與事件的正式定義見 [HTTP v1](../../http-v1.md#消費端身分與錯誤)及[消費端事件 v1](../../../../contracts/consumer-events-v1.md)。

| 檔案 | 內容 |
| --- | --- |
| `http.json` | 新管理操作、權限及成功狀態，HTTP 錯誤與作用域案例、Key 及申請單狀態、Project 狀態、通報結果、成本欄位與治理預設值 |
| `events.json` | 事件目錄各類型的完整信封，及雙簽章驗證向量 |
| `key-format.json` | 正式與測試環境的前綴、輸入位元組與預期檢查碼 |
| `metrics.prom` | GA17 限流次數與暫停 Key 數的指標、類型及標籤 |

`events.json` 的驗證向量取 `verification.event_id` 對應的事件，依 fixture 的欄位順序壓成不含縮排或換行的 JSON。以標籤的 UTF-8 SHA-256 雜湊作為測試用簽章金鑰。實際投遞以收到的原始 HTTP body 驗證。

執行 `go test ./contracts/...` 可驗證 fixture 與 OpenAPI 的對應。端點 fixture 可作為 Gateway 實作的回歸資料。
