# 消費端事件收端

範例在 `POST /events` 驗證原始 HTTP body 的 HMAC、時間戳和事件 ID，再把事件 ID 的 SHA-256 寫成持久化紀錄。同一事件重試或重送時回 204，程式重啟後會沿用紀錄目錄。

將管理台建立訂閱或輪替時顯示的簽章金鑰存入受保護的檔案，並設定檔案路徑及持久化目錄。

```sh
go run ./examples/event-receiver/cmd/receiver \
  -key-file "$CORGI_RECEIVER_KEY_FILE" \
  -state-dir "$CORGI_RECEIVER_STATE_DIR"
go test ./examples/event-receiver/...
```

正式接收時由 HTTPS 入口轉送到收端。隔離測試可在 Gateway 啟用 `GATEWAY_EVENT_ALLOW_HTTP_LOOPBACK=true`，並將訂閱 URL 設為 `http://127.0.0.1:8090/events`。輪替時可加上 `-previous-key-file` 並重新啟動收端。Gateway 會在 24 小時內並行簽章。

串接實際業務時，請在同一個持久化交易中記錄事件 ID 並完成業務寫入，提交成功後才回 2xx。[消費端事件 v1](../../contracts/consumer-events-v1.md)
