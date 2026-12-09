# 宿主遇到 Key 流量限制

宿主提交任務時保留同一份 JSON 和 `idempotency_key`。收到 HTTP 429 `rate_limited` 後，依 `Retry-After` 的整數秒等待，再以原請求重送一次。宿主的逾時或取消會中止等待，第二次仍收到 429 時將結果交回呼叫端。

宿主使用自己的 Project Key 與已驗證的使用者呼叫 `GET /v1/targets`，選出已發布的 Agent 或 Group。`Submit` 接受宿主已設定的 HTTP client 及 `POST /v1/tasks` 請求。用 `bytes.NewReader` 建立請求可讓 Go 重新讀取相同的 body。由呼叫端關閉最後取得的回應。

```go
taskJSON := []byte(`{"target":{"type":"agent","id":"summary"},"input":{"report":"monthly"},"idempotency_key":"monthly-example"}`)
request, err := http.NewRequest(http.MethodPost, gatewayURL+"/v1/tasks", bytes.NewReader(taskJSON))
if err != nil {
    return nil, err
}
request.Header.Set("Content-Type", "application/json")
request.Header.Set("Authorization", "Bearer "+projectKey)
request.Header.Set("X-Gateway-User-ID", userID)
return ratelimit.Submit(ctx, hostClient, request)
```

以凍結的 429 樣本驗證退避和原任務重送。

```sh
go test -count=1 ./examples/consumer-rate-limit
```
