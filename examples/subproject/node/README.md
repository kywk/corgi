# Node.js 子專案範例

使用 Node.js 20 以上與 npm。從服務端環境安全注入 `CORGI_API_KEY`，母案需有 `discover`，來源 Access Client 需已取得該母案的建立權。請選用測試母案和未使用的外部 ID，執行後會保留子案。

```bash
export CORGI_ENDPOINT=https://gateway.example.invalid
export CORGI_PARENT=testing
export CORGI_EXTERNAL_ID=WS-001
bash examples/subproject/node/run.sh
```

在儲存庫根目錄執行，腳本會先建置 [Node SDK](../../../sdks/node/README.md)，缺少編譯器時用 npm ci 安裝套件。僅 loopback 測試允許 HTTP。程式以同一冪等鍵建立並重送「結帳流程測試」，再以外部 ID 精確查詢及讀取詳情。四次結果須為同一子案且均為 `PENDING_CONFIGURATION`。成功只輸出正式子案 ID，失敗以非零狀態結束，不記錄 Key 或回應本文。

## 雙案送件

額外設定 `CORGI_SP2_LIVE=1`。同一把 Key 還需有 `invoke`，母案已核准 writer、reviewer，外部 ID 最長 126 字元並保留另一個未使用的 `-B` 尾碼 ID。兩案都會保留，成功時各建立一筆任務。管理員另用管理會話操作，範例程序只使用消費端 Key。

1. 看到 `SP2_CREATED <A正式ID> <B正式ID>` 後，管理員在兩案各自配給並啟用可接受 `{"note_id":"welcome"}` 的 writer，保留 reviewer 未配給。確認 writer 可用後，在標準輸入送一行 `ENABLED`。
2. 程式開啟兩案，確認詳情為 `PARTIALLY_AVAILABLE`、reviewer 收到 `agent_not_configured`，各送一次 writer。看到 `SP2_SENT <A任務ID> <B任務ID>` 表示已受理。此時兩案持續心跳，可在 Gateway 觀察正式子案 ID 的 availability 請求。
3. 輸入 `CLOSE`，看到 `SP2_CLOSED` 後確認兩案都停止心跳。最後輸入 `EXIT` 以關閉母案連線並結束。
