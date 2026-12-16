# 宿主遇到消費端流量限制

月報後端使用 Go 標準函式庫，從已核准的名片取得完整 HTTP+JSON URL，保留反向代理前綴和 Project ID 或 Slug。下例使用 Slug `reports`，重試不可切換到另一個專案的同名別名。服務 Bearer 只放在後端。宿主驗證登入與報表權限後，替每次業務操作產生並保存唯一的 messageId，同一操作重試沿用原值。

~~~go
client := &http.Client{
    Timeout: 30 * time.Second,
    CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}
ctx, cancel := context.WithTimeout(ctx, time.Minute)
defer cancel()
resp, err := ratelimit.Submit(ctx, client, "https://gateway.example.invalid/corgi/v1/projects/reports/agents/summary/http", token, messageID, "monthly")
if err != nil {
    return err
}
defer resp.Body.Close()
~~~

先為服務憑證所屬 Access Client、Project 與 summary 發布目標[指定唯一有效預設配給](../consumer-registration/README.md#標準協定與-worker)。403 或 409 時交由宿主檢查權限與配給版本，不重試或改派。

Submit 以 A2A 1.0 等待模式呼叫 POST message:send。收到 HTTP 429 且 Retry-After 為有效的整數秒時，等待後原樣重送一次。取消或整體期限會中止等待。第二次仍限流或無法判讀等待時間時，呼叫端直接取得 429。

HTTP 200 後檢查 task.status.state。只有 TASK_STATE_COMPLETED 才能依月報契約驗證 task.artifacts[].parts[].data.summary。其他狀態的查詢、補件與取消見[教室後端](../stem-demo/site/server.py)。

從儲存庫根目錄執行 `go test -count=1 ./examples/consumer-rate-limit`，以固定 429 樣本驗證退避時間與兩次請求內容。
