# Java 子專案範例

需要 JDK 17 以上、Maven，以及具有母案 `discover` 的 Workspace API Key。請管理員先為來源 Access Client 開放母案建立權。由宿主環境注入 `CORGI_API_KEY`，從專案根目錄執行以下命令。測試時可用 localhost、127.0.0.1 或 [::1] 的 HTTP 端點。

```bash
export CORGI_ENDPOINT=https://gateway.example.invalid
export CORGI_PARENT=testing
export CORGI_EXTERNAL_ID=WS-001
bash examples/subproject/java/run.sh
```

範例會實際建立「結帳流程測試」，以同一冪等鍵重送，再用外部 ID 精確查詢及正式 ID 讀取詳情。四次結果須為同一子案且狀態為 `PENDING_CONFIGURATION`，成功只輸出子案 ID。請使用未占用的外部 ID 或同名待配置案。每次啟動會產生新的冪等鍵，既有同名可見案會沿用。程式不記錄 Key、不送件，也不刪除子案。

更多用法見 [Java SDK](../../../sdks/java/README.md)。
