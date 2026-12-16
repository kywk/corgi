# Node.js 子專案範例

使用 Node.js 20 以上與 npm。從服務端環境安全注入 `CORGI_API_KEY`，母案需有 `discover`，來源 Access Client 需已取得該母案的建立權。請選用測試母案和未使用的外部 ID，執行後會保留子案。

```bash
export CORGI_ENDPOINT=https://gateway.example.invalid
export CORGI_PARENT=testing
export CORGI_EXTERNAL_ID=WS-001
bash examples/subproject/node/run.sh
```

在儲存庫根目錄執行，腳本會先建置 [Node SDK](../../../sdks/node/README.md)，缺少編譯器時用 npm ci 安裝套件。僅 loopback 測試允許 HTTP。程式以同一冪等鍵建立並重送「結帳流程測試」，再以外部 ID 精確查詢及讀取詳情。四次結果須為同一子案且均為 `PENDING_CONFIGURATION`。成功只輸出正式子案 ID，失敗以非零狀態結束，不記錄 Key 或回應本文。
